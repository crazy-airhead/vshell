package main

import (
	"embed"
	"log"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"vshell/internal/app"
	"vshell/internal/applock"
)

//go:embed all:frontend/dist
var assets embed.FS

//go:embed internal/app/icons/save.png
var saveIcon []byte

//go:embed internal/app/icons/close.png
var closeIcon []byte

func main() {
	// Single-instance guard: a second instance would share the SQLite store
	// and fork the in-memory SSH state, which reads as "two identical vShell
	// windows" to the user and wedges debugging (ISSUE-0044).
	release, err := applock.Acquire()
	if err != nil {
		if applock.ErrAlreadyRunning(err) {
			applock.AlertAlreadyRunning()
		}
		log.Fatal(err)
	}
	defer release()

	svc := app.New()

	wailsApp := application.New(application.Options{
		Name:        "vShell",
		Description: "SSH Client Management Tool",
		Services: []application.Service{
			application.NewService(svc),
		},
		Assets: application.AssetOptions{
			Handler: application.AssetFileServerFS(assets),
		},
		Mac: application.MacOptions{
			ApplicationShouldTerminateAfterLastWindowClosed: true,
		},
	})

	svc.SetApp(wailsApp)

	// Set application menu: vShell (with Settings) + File + Edit + Window
	menu := application.NewMenu()

	appMenu := menu.AddSubmenu("vShell")
	appMenu.AddRole(application.About)
	appMenu.AddSeparator()
	appMenu.Add("Settings...").
		SetAccelerator("CmdOrCtrl+,").
		OnClick(func(ctx *application.Context) {
			wailsApp.Event.Emit("menu:settings", nil)
		})
	appMenu.AddSeparator()
	appMenu.AddRole(application.ServicesMenu)
	appMenu.AddSeparator()
	appMenu.AddRole(application.Hide)
	appMenu.AddRole(application.HideOthers)
	appMenu.AddRole(application.UnHide)
	appMenu.AddSeparator()
	appMenu.AddRole(application.Quit)

	fileMenu := menu.AddSubmenu("File")
	fileMenu.Add("Save").
		SetBitmap(saveIcon).
		SetAccelerator("CmdOrCtrl+S").
		OnClick(func(ctx *application.Context) {
			wailsApp.Event.Emit("menu:save", nil)
		})
	fileMenu.AddSeparator()
	fileMenu.Add("Close").
		SetBitmap(closeIcon).
		SetAccelerator("CmdOrCtrl+W").
		OnClick(func(ctx *application.Context) {
			wailsApp.Event.Emit("menu:close-tab", nil)
		})

	editMenu := menu.AddSubmenu("Edit")
	editMenu.AddRole(application.Undo)
	editMenu.AddRole(application.Redo)
	editMenu.AddSeparator()
	editMenu.AddRole(application.Cut)
	editMenu.AddRole(application.Copy)
	editMenu.AddRole(application.Paste)
	editMenu.AddRole(application.SelectAll)

	menu.AddRole(application.WindowMenu)
	wailsApp.Menu.Set(menu)

	win := wailsApp.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:          "vShell",
		EnableFileDrop: true,
		Mac: application.MacWindow{
			// 对齐 GMark：HiddenInset 会装透明 NSToolbar，系统自动把红绿灯
			// 在工具栏条内垂直居中（与 40px 自绘工具栏视觉对齐，见设计语言 §3.5）；
			// 48 为顶部原生拖拽热区高度
			InvisibleTitleBarHeight: 48,
			TitleBar:                application.MacTitleBarHiddenInset,
		},
		BackgroundColour: application.NewRGB(43, 45, 48),
		Width:            1280,
		Height:           800,
		MinWidth:         960,
		MinHeight:        600,
		URL:              "/",
	})

	win.OnWindowEvent(events.Common.WindowFilesDropped, func(event *application.WindowEvent) {
		files := event.Context().DroppedFiles()
		details := event.Context().DropTargetDetails()
		if len(files) == 0 || details == nil {
			return
		}
		wailsApp.Event.Emit("native:file-drop", map[string]any{
			"files":    files,
			"targetId": details.ElementID,
		})
	})

	if err := wailsApp.Run(); err != nil {
		log.Fatal(err)
	}
}
