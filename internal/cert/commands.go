package cert

import (
	"fmt"
	"strings"

	"vshell/internal/models"
)

// acmeSh is the absolute acme.sh path resolved via the login user's $HOME.
// Non-interactive shells have no acme.sh alias, and the install dir differs
// between root and regular users, so never hardcode /root.
const acmeSh = `"$HOME"/.acme.sh/acme.sh`

// shQuote wraps s in single quotes using the POSIX '\'' escape so arbitrary
// user input (domains, paths, reload commands) is never interpreted by the
// remote shell.
func shQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// joinRemotePath joins a directory and a file name; an absolute file name
// wins so users may enter full paths in the filename fields.
func joinRemotePath(dir, file string) string {
	if file == "" {
		return dir
	}
	if strings.HasPrefix(file, "/") || dir == "" {
		return file
	}
	return strings.TrimSuffix(dir, "/") + "/" + file
}

// BuildDetectScript gathers environment facts in one round trip. It prints
// machine-readable "vshell:key=value" lines parsed by ParseDetectOutput.
func BuildDetectScript() string {
	return `echo "vshell:home=$HOME"
command -v curl >/dev/null 2>&1 && echo "vshell:curl=present" || echo "vshell:curl=missing"
[ -x "$HOME/.acme.sh/acme.sh" ] && echo "vshell:acmesh=installed" || echo "vshell:acmesh=missing"
crontab -l 2>/dev/null | grep -q acme.sh && echo "vshell:cron=present" || echo "vshell:cron=missing"`
}

// BuildInstallCmd installs acme.sh from a downloaded copy of the script,
// with sources in failover order, gitee mirror first: mainland-China servers
// (vShell's main audience) get a fast, reliable download there, and the
// official get.acme.sh bootstrap only runs when the mirror fails. The two
// sources need DIFFERENT invocations: the gitee file is the acme.sh tool
// itself, installed locally with `--install -m <email>` (no network needed
// — the bootstrap's `email=` form and `--install-online` would either treat
// the email as a command or re-download from GitHub, which is blocked on
// these servers); the official bootstrap is a wrapper that downloads and
// installs by itself, invoked with its own `email=` convention. The download
// goes to a temp file and is validated (non-empty, shebang present) before
// running: a `curl | sh` pipe exits 0 on failures because sh reads an empty
// stream, faking a successful install.
func BuildInstallCmd(email string) string {
	return fmt.Sprintf(`d=$(mktemp -d) || exit 1; src=''; `+
		`for spec in 'gitee|https://gitee.com/neilpang/acme.sh/raw/master/acme.sh' 'official|https://get.acme.sh'; do `+
		`src=${spec%%|*}; u=${spec#*|}; `+
		`if command -v curl >/dev/null 2>&1; then curl -fsSL --connect-timeout 10 "$u" -o "$d/acme.sh" 2>/dev/null; `+
		`elif command -v wget >/dev/null 2>&1; then wget -qO "$d/acme.sh" "$u" 2>/dev/null; `+
		`else echo "vshell:install-error=neither curl nor wget found on server" >&2; rm -rf "$d"; exit 127; fi; `+
		`if [ -s "$d/acme.sh" ] && grep -q '^#!' "$d/acme.sh" 2>/dev/null; then break; fi; `+
		`src=''; done; `+
		`if [ -z "$src" ]; then echo "vshell:install-error=download failed from all sources (server network blocked?)" >&2; rm -rf "$d"; exit 1; fi; `+
		`cd "$d" || exit 1; `+
		`if [ "$src" = gitee ]; then sh "$d/acme.sh" --install -m %s; rc=$?; rm -rf "$d"; exit $rc; fi; `+
		`sh "$d/acme.sh" 'email=%s'; rc=$?; rm -rf "$d"; exit $rc`, shQuote(email), shQuote(email))
}

// BuildSetDefaultCACmd switches the default CA to Let's Encrypt (acme.sh
// defaults to ZeroSSL nowadays).
func BuildSetDefaultCACmd() string {
	return acmeSh + " --set-default-ca --server letsencrypt"
}

// BuildIssueCmd provisions the DNS provider hook if missing, then sources
// the temporary credential file (removing it right away) and runs the
// issuance. The single-file install (BuildInstallCmd) ships no dnsapi/
// directory, so the hook for the selected provider is fetched on first use
// — gitee first (reachable from mainland-China servers), raw.githubusercontent
// as fallback — and validated before use; a failed download aborts loudly
// instead of silently falling back to manual TXT mode. Credentials live only
// in shell environment variables for the duration of the command and never
// appear on the command line. acme.sh persists them to account.conf on first
// DNS API use (there is no --save flag), so later cron renewals work
// unattended. The trailing rc=$?/rm/exit chain guarantees cleanup and
// exit-code fidelity even when sourcing or chmod fails. An empty envFile
// skips the credential part entirely (relying on credentials already stored
// in account.conf). With force the command carries --force: manual runs must
// re-apply even when a cert is not yet due — and, critically, --issue
// (unlike --renew) re-applies the given --dns plugin, overwriting the
// provider recorded in the domain conf at first-issue time.
func BuildIssueCmd(envFile string, t *models.CertTask, plugin string, force bool) string {
	args := buildIssueArgs(t, plugin, force)
	provision := ""
	// Hook names come from our own provider registry; refuse anything that
	// could break out of the URL/path interpolation below.
	if plugin != "" && isSafeHookName(plugin) {
		provision = fmt.Sprintf(`h="$HOME/.acme.sh/dnsapi/%s.sh"; `+
			`if [ ! -s "$h" ]; then mkdir -p "$HOME/.acme.sh/dnsapi" || exit 1; t="$h.tmp"; ok=0; `+
			`for u in 'https://gitee.com/neilpang/acme.sh/raw/master/dnsapi/%[1]s.sh' 'https://raw.githubusercontent.com/acmesh-official/acme.sh/master/dnsapi/%[1]s.sh'; do `+
			`if command -v curl >/dev/null 2>&1; then curl -fsSL --connect-timeout 10 "$u" -o "$t" 2>/dev/null; `+
			`elif command -v wget >/dev/null 2>&1; then wget -qO "$t" "$u" 2>/dev/null; fi; `+
			`if [ -s "$t" ] && grep -q '^#!' "$t" 2>/dev/null; then mv "$t" "$h"; chmod +x "$h" 2>/dev/null; ok=1; break; fi; `+
			`done; rm -f "$t"; `+
			`if [ "$ok" != 1 ]; then echo "vshell:hook-error=could not download dnsapi/%[1]s.sh from gitee/github" >&2; exit 1; fi; fi; `,
			plugin)
	}
	if envFile == "" {
		return provision + acmeSh + " " + args
	}
	return provision + fmt.Sprintf("f=%s; chmod 600 \"$f\" && . \"$f\" && rm -f \"$f\" && %s %s; "+
		"rc=$?; rm -f \"$f\" 2>/dev/null; exit $rc", shQuote(envFile), acmeSh, args)
}

// isSafeHookName reports whether s is a plain acme.sh DNS hook name (the
// provider registry only issues dns_<provider> names; this guards the
// interpolation into URLs and remote paths).
func isSafeHookName(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_') {
			return false
		}
	}
	return true
}

func buildIssueArgs(t *models.CertTask, plugin string, force bool) string {
	var b strings.Builder
	b.WriteString("--issue")
	fmt.Fprintf(&b, " --dns %s", shQuote(plugin))
	fmt.Fprintf(&b, " -d %s", shQuote(t.PrimaryDomain))
	for _, d := range t.SANDomains {
		fmt.Fprintf(&b, " -d %s", shQuote(d))
	}
	fmt.Fprintf(&b, " --keylength %s", shQuote(t.KeyLength))
	fmt.Fprintf(&b, " --dnssleep %d", t.DNSSleep)
	b.WriteString(" --server letsencrypt --log")
	if force {
		b.WriteString(" --force")
	}
	if t.TestMode {
		b.WriteString(" --test")
	}
	return b.String()
}

// BuildInstallCertCmd copies key/fullchain into the target directory and
// registers the reload command; acme.sh re-runs it automatically on every
// renewal. ECC certs need --ecc to select the <domain>_ecc directory.
func BuildInstallCertCmd(t *models.CertTask) string {
	var b strings.Builder
	fmt.Fprintf(&b, "mkdir -p %s && ", shQuote(t.CertDir))
	b.WriteString(acmeSh)
	b.WriteString(" --install-cert")
	fmt.Fprintf(&b, " -d %s", shQuote(t.PrimaryDomain))
	if isECC(t.KeyLength) {
		b.WriteString(" --ecc")
	}
	fmt.Fprintf(&b, " --key-file %s", shQuote(joinRemotePath(t.CertDir, t.KeyFile)))
	fmt.Fprintf(&b, " --fullchain-file %s", shQuote(joinRemotePath(t.CertDir, t.FullchainFile)))
	if t.ReloadCmd != "" {
		fmt.Fprintf(&b, " --reloadcmd %s", shQuote(t.ReloadCmd))
	}
	return b.String()
}

// BuildRenewCmd was removed: `acme.sh --renew` replays the DNS plugin saved
// in the domain conf at first-issue time (Le_Webroot), so changing the
// provider in vShell never took effect on already-registered domains.
// Renewals now go through BuildIssueCmd with force=true, which re-applies
// the task's current plugin and credentials and rewrites the conf.

// BuildRemoveCmd drops a domain from acme.sh's renewal list. Certificate
// files on disk (both ~/.acme.sh and installed copies) are kept.
func BuildRemoveCmd(domain string, ecc bool) string {
	cmd := acmeSh + " --remove -d " + shQuote(domain)
	if ecc {
		cmd += " --ecc"
	}
	return cmd
}

// BuildListCmd lists all certs managed by acme.sh on the server.
func BuildListCmd() string {
	return acmeSh + " --list"
}

// BuildCertExpiryCmd reads the real notAfter date from the stored fullchain
// file (prefers the layout matching the ecc flag, falls back to the other).
// acme.sh's renewal dates (Le_NextRenewTime) are NOT the expiry: ARI moves
// the renewal point to ~1/3 of the cert lifetime, so the UI must show the
// actual expiry separately.
func BuildCertExpiryCmd(domain string, ecc bool) string {
	suffix := ""
	if ecc {
		suffix = "_ecc"
	}
	return fmt.Sprintf(`d="$HOME"/.acme.sh/%s%s; [ -f "$d/fullchain.cer" ] || d="${d%%%%_ecc}"; `, shQuote(domain), suffix) +
		`openssl x509 -noout -enddate -in "$d/fullchain.cer" 2>/dev/null || echo "vshell:expiry=none"`
}

// BuildInfoCmd prints the domain.conf key=value pairs for one cert.
func BuildInfoCmd(domain string, ecc bool) string {
	cmd := acmeSh + " --info -d " + shQuote(domain)
	if ecc {
		cmd += " --ecc"
	}
	return cmd
}

// BuildListDomainsCmd enumerates acme.sh cert directories as a fallback for
// --list format drift: "<domain>_ecc" dirs are ECC certs, plain ones RSA.
func BuildListDomainsCmd() string {
	return `ls -1d "$HOME"/.acme.sh/*/ 2>/dev/null || true`
}

// BuildEnsureCronCmd adds the daily acme.sh cron entry only when missing.
// The installer normally registers it already; this is a safety net.
func BuildEnsureCronCmd() string {
	return `(crontab -l 2>/dev/null | grep -q acme.sh) || ` +
		`(crontab -l 2>/dev/null; echo '0 0 * * * "$HOME/.acme.sh"/acme.sh --cron --home "$HOME/.acme.sh" > /dev/null') | crontab -`
}

// BuildTailLogCmd reads the tail of the persistent acme.sh log (written
// because issue/renew commands run with --log).
func BuildTailLogCmd() string {
	return `tail -n 200 "$HOME/.acme.sh/acme.sh.log" 2>/dev/null || echo "vshell:log=none"`
}

// BuildTruncateLogCmd clears the persistent acme.sh log so each vShell
// operation starts from a fresh log (the file accumulates across runs,
// which makes the log view show mostly stale history). Truncating (not
// deleting) keeps the file in place for acme.sh to append to. On a fresh
// server neither the file nor ~/.acme.sh exists yet, so missing files are
// not an error.
func BuildTruncateLogCmd() string {
	return `[ -f "$HOME/.acme.sh/acme.sh.log" ] && : > "$HOME/.acme.sh/acme.sh.log"; exit 0`
}

func isECC(keyLength string) bool {
	return strings.HasPrefix(keyLength, "ec-")
}
