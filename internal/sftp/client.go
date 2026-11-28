package sftp

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"

	"vshell/internal/crypto"
	"vshell/internal/models"
)

type Direction string

const (
	DirUpload   Direction = "upload"
	DirDownload Direction = "download"
)

type TransferProgress struct {
	ID          string    `json:"id"`
	FileName    string    `json:"file_name"`
	TotalBytes  int64     `json:"total_bytes"`
	Transferred int64     `json:"transferred"`
	Percent     float64   `json:"percent"`
	SpeedKBps   float64   `json:"speed_kbps"`
	Done        bool      `json:"done"`
	Error       string    `json:"error,omitempty"`
	Direction   Direction `json:"direction"`
}

type Client struct {
	// sshClient is the transport this SFTP client was opened on. The manager
	// compares it against the ssh.Manager's current instance to detect a
	// replaced (reconnected) transport — see GetOrCreateClient (ISSUE-0046).
	sshClient  *ssh.Client
	sftpClient *sftp.Client
	crypto     *crypto.CryptoService
	onEvent    func(string, any)
	mu         sync.Mutex
}

func NewClient(sshClient *ssh.Client, cryptoSvc *crypto.CryptoService, onEvent func(string, any)) (*Client, error) {
	sc, err := sftp.NewClient(sshClient)
	if err != nil {
		return nil, fmt.Errorf("sftp client: %w", err)
	}

	return &Client{
		sshClient:  sshClient,
		sftpClient: sc,
		crypto:     cryptoSvc,
		onEvent:    onEvent,
	}, nil
}

func (c *Client) Close() error {
	return c.sftpClient.Close()
}

func (c *Client) Upload(ctx context.Context, transferID, localPath, remotePath string) error {
	stat, err := os.Stat(localPath)
	if err != nil {
		return fmt.Errorf("stat %s: %w", localPath, err)
	}
	if stat.IsDir() {
		return c.uploadDir(ctx, transferID, localPath, remotePath)
	}
	return c.uploadFile(ctx, transferID, localPath, remotePath)
}

// localTotalSize walks a local directory and returns the total file size.
func localTotalSize(dir string) (int64, error) {
	var total int64
	err := filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if !info.IsDir() {
			total += info.Size()
		}
		return nil
	})
	return total, err
}

// remoteTotalSize walks a remote directory and returns the total file size.
func (c *Client) remoteTotalSize(dir string) (int64, error) {
	var total int64
	entries, err := c.sftpClient.ReadDir(dir)
	if err != nil {
		return 0, err
	}
	for _, e := range entries {
		path := dir + "/" + e.Name()
		if e.IsDir() {
			s, err := c.remoteTotalSize(path)
			if err != nil {
				return 0, err
			}
			total += s
		} else {
			total += e.Size()
		}
	}
	return total, nil
}

func (c *Client) uploadDir(ctx context.Context, transferID, localDir, remoteDir string) error {
	totalSize, err := localTotalSize(localDir)
	if err != nil {
		return fmt.Errorf("scan local dir: %w", err)
	}
	dirName := filepath.Base(localDir)
	start := time.Now()
	dp := &dirProgress{onEvent: c.onEvent, total: totalSize, startTime: start, id: transferID, fileName: dirName, direction: DirUpload, ctx: ctx}
	err = c.uploadDirRecursive(ctx, localDir, remoteDir, dp)
	emitDone(dp, err)
	return err
}

type dirProgress struct {
	onEvent     func(string, any)
	total       int64
	transferred int64
	startTime   time.Time
	id          string
	fileName    string
	direction   Direction
	ctx         context.Context
}

func (d *dirProgress) add(n int64, currentFile string) {
	d.transferred += n
	elapsed := time.Since(d.startTime).Seconds()
	if elapsed < 0.1 {
		elapsed = 0.1
	}
	pct := float64(d.transferred) / float64(d.total) * 100
	if pct > 100 {
		pct = 100
	}
	d.onEvent("sftp:progress", TransferProgress{
		ID:          d.id,
		FileName:    currentFile,
		TotalBytes:  d.total,
		Transferred: d.transferred,
		Percent:     pct,
		SpeedKBps:   float64(d.transferred) / 1024 / elapsed,
		Done:        false,
		Direction:   d.direction,
	})
}

func emitDone(dp *dirProgress, err error) {
	pct := float64(100)
	errStr := ""
	if err != nil {
		errStr = err.Error()
	}
	dp.onEvent("sftp:progress", TransferProgress{
		ID:          dp.id,
		FileName:    dp.fileName,
		TotalBytes:  dp.total,
		Transferred: dp.transferred,
		Percent:     pct,
		SpeedKBps:   float64(dp.transferred) / 1024 / time.Since(dp.startTime).Seconds(),
		Done:        true,
		Error:       errStr,
		Direction:   dp.direction,
	})
}

func (c *Client) uploadDirRecursive(ctx context.Context, localDir, remoteDir string, dp *dirProgress) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := c.sftpClient.MkdirAll(remoteDir); err != nil {
		return fmt.Errorf("mkdir remote %s: %w", remoteDir, err)
	}
	entries, err := os.ReadDir(localDir)
	if err != nil {
		return fmt.Errorf("read local dir %s: %w", localDir, err)
	}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		localPath := filepath.Join(localDir, entry.Name())
		remotePath := remoteDir + "/" + entry.Name()
		if entry.IsDir() {
			if err := c.uploadDirRecursive(ctx, localPath, remotePath, dp); err != nil {
				return err
			}
		} else {
			if err := c.uploadSingleFile(ctx, localPath, remotePath, dp); err != nil {
				return err
			}
		}
	}
	return nil
}

func (c *Client) uploadSingleFile(ctx context.Context, localPath, remotePath string, dp *dirProgress) error {
	f, err := os.Open(localPath)
	if err != nil {
		return fmt.Errorf("open local file: %w", err)
	}
	defer f.Close()

	remoteFile, err := c.sftpClient.Create(remotePath)
	if err != nil {
		return fmt.Errorf("create remote file: %w", err)
	}
	defer remoteFile.Close()

	buf := make([]byte, 32*1024)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, readErr := f.Read(buf)
		if n > 0 {
			if _, writeErr := remoteFile.Write(buf[:n]); writeErr != nil {
				return writeErr
			}
			dp.add(int64(n), filepath.Base(localPath))
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return readErr
		}
	}
	return nil
}

func (c *Client) Download(ctx context.Context, transferID, remotePath, localPath string) error {
	stat, err := c.sftpClient.Stat(remotePath)
	if err != nil {
		return fmt.Errorf("stat %s: %w", remotePath, err)
	}
	if stat.IsDir() {
		return c.downloadDir(ctx, transferID, remotePath, localPath)
	}
	return c.downloadFile(ctx, transferID, remotePath, localPath)
}

func (c *Client) downloadDir(ctx context.Context, transferID, remoteDir, localDir string) error {
	totalSize, err := c.remoteTotalSize(remoteDir)
	if err != nil {
		return fmt.Errorf("scan remote dir: %w", err)
	}
	dirName := filepath.Base(remoteDir)
	start := time.Now()
	dp := &dirProgress{onEvent: c.onEvent, total: totalSize, startTime: start, id: transferID, fileName: dirName, direction: DirDownload, ctx: ctx}
	err = c.downloadDirRecursive(ctx, remoteDir, localDir, dp)
	emitDone(dp, err)
	return err
}

func (c *Client) downloadDirRecursive(ctx context.Context, remoteDir, localDir string, dp *dirProgress) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.MkdirAll(localDir, 0755); err != nil {
		return fmt.Errorf("mkdir local %s: %w", localDir, err)
	}
	entries, err := c.sftpClient.ReadDir(remoteDir)
	if err != nil {
		return fmt.Errorf("read remote dir %s: %w", remoteDir, err)
	}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		remotePath := remoteDir + "/" + entry.Name()
		localPath := filepath.Join(localDir, entry.Name())
		if entry.IsDir() {
			if err := c.downloadDirRecursive(ctx, remotePath, localPath, dp); err != nil {
				return err
			}
		} else {
			if err := c.downloadSingleFile(ctx, remotePath, localPath, dp); err != nil {
				return err
			}
		}
	}
	return nil
}

func (c *Client) downloadSingleFile(ctx context.Context, remotePath, localPath string, dp *dirProgress) error {
	remoteFile, err := c.sftpClient.Open(remotePath)
	if err != nil {
		return fmt.Errorf("open remote file: %w", err)
	}
	defer remoteFile.Close()

	if err := os.MkdirAll(filepath.Dir(localPath), 0755); err != nil {
		return fmt.Errorf("create local dir: %w", err)
	}

	localFile, err := os.Create(localPath)
	if err != nil {
		return fmt.Errorf("create local file: %w", err)
	}
	defer localFile.Close()

	buf := make([]byte, 32*1024)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, readErr := remoteFile.Read(buf)
		if n > 0 {
			if _, writeErr := localFile.Write(buf[:n]); writeErr != nil {
				return writeErr
			}
			dp.add(int64(n), filepath.Base(remotePath))
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return readErr
		}
	}
	return nil
}

func (c *Client) uploadFile(ctx context.Context, transferID, localPath, remotePath string) error {
	f, err := os.Open(localPath)
	if err != nil {
		return fmt.Errorf("open local file: %w", err)
	}
	defer f.Close()

	stat, err := f.Stat()
	if err != nil {
		return fmt.Errorf("stat local file: %w", err)
	}

	remoteFile, err := c.sftpClient.Create(remotePath)
	if err != nil {
		return fmt.Errorf("create remote file: %w", err)
	}
	defer remoteFile.Close()

	start := time.Now()
	pr := &progressReader{
		reader:    f,
		total:     stat.Size(),
		id:        transferID,
		fileName:  filepath.Base(localPath),
		direction: DirUpload,
		onEvent:   c.onEvent,
		startTime: start,
		ctx:       ctx,
	}

	_, err = io.Copy(remoteFile, pr)

	c.onEvent("sftp:progress", TransferProgress{
		ID:          transferID,
		FileName:    filepath.Base(localPath),
		TotalBytes:  stat.Size(),
		Transferred: pr.read,
		Percent:     100,
		Done:        true,
		Error: func() string {
			if err != nil {
				return err.Error()
			}
			return ""
		}(),
		Direction: DirUpload,
	})

	return err
}

func (c *Client) downloadFile(ctx context.Context, transferID, remotePath, localPath string) error {
	remoteFile, err := c.sftpClient.Open(remotePath)
	if err != nil {
		return fmt.Errorf("open remote file: %w", err)
	}
	defer remoteFile.Close()

	stat, err := remoteFile.Stat()
	if err != nil {
		return fmt.Errorf("stat remote file: %w", err)
	}

	if err := os.MkdirAll(filepath.Dir(localPath), 0755); err != nil {
		return fmt.Errorf("create local dir: %w", err)
	}

	localFile, err := os.Create(localPath)
	if err != nil {
		return fmt.Errorf("create local file: %w", err)
	}
	defer localFile.Close()

	start := time.Now()
	pw := &progressWriter{
		writer:    localFile,
		total:     stat.Size(),
		id:        transferID,
		fileName:  filepath.Base(remotePath),
		direction: DirDownload,
		onEvent:   c.onEvent,
		startTime: start,
		ctx:       ctx,
	}

	_, err = io.Copy(pw, remoteFile)

	c.onEvent("sftp:progress", TransferProgress{
		ID:          transferID,
		FileName:    filepath.Base(remotePath),
		TotalBytes:  stat.Size(),
		Transferred: pw.written,
		Percent:     100,
		Done:        true,
		Error: func() string {
			if err != nil {
				return err.Error()
			}
			return ""
		}(),
		Direction: DirDownload,
	})

	return err
}

func (c *Client) ReadDir(path string) ([]FileInfo, error) {
	entries, err := c.sftpClient.ReadDir(path)
	if err != nil {
		return nil, err
	}

	result := make([]FileInfo, len(entries))
	for i, e := range entries {
		result[i] = FileInfo{
			Name:    e.Name(),
			Size:    e.Size(),
			Mode:    uint32(e.Mode()),
			ModTime: e.ModTime().Unix(),
			IsDir:   e.IsDir(),
		}
	}
	return result, nil
}

const maxEditSize = 5 * 1024 * 1024 // 5MB

func (c *Client) ReadFileContent(remotePath string) (string, error) {
	stat, err := c.sftpClient.Stat(remotePath)
	if err != nil {
		return "", fmt.Errorf("stat %s: %w", remotePath, err)
	}
	if stat.Size() > maxEditSize {
		return "", fmt.Errorf("file too large to edit (%d bytes, max %d)", stat.Size(), maxEditSize)
	}
	f, err := c.sftpClient.Open(remotePath)
	if err != nil {
		return "", fmt.Errorf("open %s: %w", remotePath, err)
	}
	defer f.Close()
	data, err := io.ReadAll(f)
	if err != nil {
		return "", fmt.Errorf("read %s: %w", remotePath, err)
	}
	return string(data), nil
}

func (c *Client) WriteFileContent(remotePath string, content string) error {
	f, err := c.sftpClient.Create(remotePath)
	if err != nil {
		return fmt.Errorf("create %s: %w", remotePath, err)
	}
	defer f.Close()
	_, err = f.Write([]byte(content))
	if err != nil {
		return fmt.Errorf("write %s: %w", remotePath, err)
	}
	return nil
}

func (c *Client) Remove(path string) error {
	stat, err := c.sftpClient.Stat(path)
	if err != nil {
		return fmt.Errorf("stat %s: %w", path, err)
	}
	if stat.IsDir() {
		return c.removeDirRecursive(path)
	}
	return c.sftpClient.Remove(path)
}

func (c *Client) removeDirRecursive(dir string) error {
	entries, err := c.sftpClient.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		path := dir + "/" + e.Name()
		if e.IsDir() {
			if err := c.removeDirRecursive(path); err != nil {
				return err
			}
		} else {
			if err := c.sftpClient.Remove(path); err != nil {
				return err
			}
		}
	}
	return c.sftpClient.RemoveDirectory(dir)
}

// Rename renames a remote file or directory. Most servers refuse to overwrite
// an existing target — the error is surfaced as-is, no silent overwrite
// (that decision belongs to ISSUE-0023).
func (c *Client) Rename(oldPath, newPath string) error {
	if err := c.sftpClient.Rename(oldPath, newPath); err != nil {
		return fmt.Errorf("rename %s: %w", oldPath, err)
	}
	return nil
}

// Mkdir creates a single remote directory (no recursion — the panel navigates
// layer by layer, so the frontend only ever asks for one level).
func (c *Client) Mkdir(path string) error {
	if err := c.sftpClient.Mkdir(path); err != nil {
		return fmt.Errorf("mkdir %s: %w", path, err)
	}
	return nil
}

// Stat returns the FileInfo of a remote path (existence / type probe, used by
// the terminal-cwd follow to validate prompt-derived candidate paths).
func (c *Client) Stat(path string) (*FileInfo, error) {
	st, err := c.sftpClient.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("stat %s: %w", path, err)
	}
	return &FileInfo{
		Name:    st.Name(),
		Size:    st.Size(),
		Mode:    uint32(st.Mode()),
		ModTime: st.ModTime().Unix(),
		IsDir:   st.IsDir(),
	}, nil
}

// Getwd returns the SFTP server process's working directory — the remote
// user's home in practice. Prompts render home as "~", but the SFTP protocol
// does no tilde expansion, so the cwd-follow needs this to resolve "~/x"
// candidates into absolute paths before Stat.
func (c *Client) Getwd() (string, error) {
	wd, err := c.sftpClient.Getwd()
	if err != nil {
		return "", fmt.Errorf("getwd: %w", err)
	}
	return wd, nil
}

type FileInfo struct {
	Name    string `json:"name"`
	Size    int64  `json:"size"`
	Mode    uint32 `json:"mode"`
	ModTime int64  `json:"mod_time"`
	IsDir   bool   `json:"is_dir"`
}

// progressReader wraps io.Reader to track transfer progress.
type progressReader struct {
	reader    io.Reader
	total     int64
	read      int64
	id        string
	fileName  string
	direction Direction
	onEvent   func(string, any)
	startTime time.Time
	ctx       context.Context
}

func (r *progressReader) Read(p []byte) (int, error) {
	select {
	case <-r.ctx.Done():
		return 0, r.ctx.Err()
	default:
	}

	n, err := r.reader.Read(p)
	r.read += int64(n)

	elapsed := time.Since(r.startTime).Seconds()
	if elapsed < 0.1 {
		elapsed = 0.1
	}
	percent := float64(r.read) / float64(r.total) * 100

	r.onEvent("sftp:progress", TransferProgress{
		ID:          r.id,
		FileName:    r.fileName,
		TotalBytes:  r.total,
		Transferred: r.read,
		Percent:     percent,
		SpeedKBps:   float64(r.read) / 1024 / elapsed,
		Done:        err == io.EOF,
		Direction:   r.direction,
	})

	return n, err
}

// progressWriter wraps io.Writer to track transfer progress.
type progressWriter struct {
	writer    io.Writer
	total     int64
	written   int64
	id        string
	fileName  string
	direction Direction
	onEvent   func(string, any)
	startTime time.Time
	ctx       context.Context
}

func (w *progressWriter) Write(p []byte) (int, error) {
	select {
	case <-w.ctx.Done():
		return 0, w.ctx.Err()
	default:
	}

	n, err := w.writer.Write(p)
	w.written += int64(n)

	elapsed := time.Since(w.startTime).Seconds()
	if elapsed < 0.1 {
		elapsed = 0.1
	}
	percent := float64(w.written) / float64(w.total) * 100

	w.onEvent("sftp:progress", TransferProgress{
		ID:          w.id,
		FileName:    w.fileName,
		TotalBytes:  w.total,
		Transferred: w.written,
		Percent:     percent,
		SpeedKBps:   float64(w.written) / 1024 / elapsed,
		Done:        false,
		Direction:   w.direction,
	})

	return n, err
}

// Pool manages concurrent file transfers.
type Pool struct {
	mu     sync.Mutex
	sem    chan struct{}
	active map[string]bool
}

func NewPool(maxConcurrent int) *Pool {
	return &Pool{
		sem:    make(chan struct{}, maxConcurrent),
		active: make(map[string]bool),
	}
}

func (p *Pool) Acquire(id string) bool {
	p.sem <- struct{}{}
	p.mu.Lock()
	p.active[id] = true
	p.mu.Unlock()
	return true
}

func (p *Pool) Release(id string) {
	p.mu.Lock()
	delete(p.active, id)
	p.mu.Unlock()
	<-p.sem
}

// BuildSFTPConfig creates SFTP client config from connection model (placeholder).
func BuildSFTPConfig(conn *models.Connection, cryptoSvc *crypto.CryptoService) (*ssh.ClientConfig, error) {
	_ = conn
	_ = cryptoSvc
	return nil, fmt.Errorf("not yet implemented: use ssh.Manager to get the existing client")
}
