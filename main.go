package main

import (
	"embed"
	"os"
	"path/filepath"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/windows"

	"superter/internal/paths"
	"superter/internal/updater"
)

//go:embed all:frontend/dist
var assets embed.FS

func main() {
	handled, code, cleanupHelper := updater.HandleCLI(os.Args[1:])
	if handled {
		os.Exit(code)
	}
	if cleanupHelper != "" {
		if exe, err := os.Executable(); err == nil {
			go updater.CleanupUpdater(cleanupHelper, filepath.Dir(exe))
		}
	}

	app := NewApp()
	err := wails.Run(&options.App{
		Title:            "superTer",
		Width:            1200,
		Height:           750,
		MinWidth:         800,
		MinHeight:        500,
		WindowStartState: options.Maximised,
		AssetServer:      &assetserver.Options{Assets: assets},
		BackgroundColour: &options.RGBA{R: 12, G: 12, B: 12, A: 1},
		OnStartup:        app.startup,
		OnBeforeClose:    app.beforeClose,
		Bind:             []interface{}{app},
		SingleInstanceLock: &options.SingleInstanceLock{
			UniqueId: "superter-d7b54f1a-9e2b-4c0a-8a33-6b4e9c7a1f02",
			OnSecondInstanceLaunch: func(_ options.SecondInstanceData) {
				app.onSecondInstance()
			},
		},
		DragAndDrop: &options.DragAndDrop{
			EnableFileDrop: true,
		},
		Windows: &windows.Options{
			WebviewUserDataPath: filepath.Join(paths.DataDir(), "webview"),
			WindowClassName:     windowClassName,
		},
	})
	if err != nil {
		os.Stderr.WriteString("Error: " + err.Error() + "\n")
	}
}
