package main

import (
	"embed"
	"log"
	"os"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
)

//go:embed all:frontend/dist
var assets embed.FS

// setEnvIfEmpty выставляет переменную окружения, только если она не задана
// пользователем — так мы не затираем его собственные настройки WebKitGTK.
func setEnvIfEmpty(key, val string) {
	if os.Getenv(key) == "" {
		os.Setenv(key, val)
	}
}

func main() {
	// Анти-мерцание WebKitGTK на Linux (не перезаписывает значения пользователя)
	setEnvIfEmpty("WEBKIT_DISABLE_COMPOSITING_MODE", "1")
	setEnvIfEmpty("WEBKIT_DISABLE_DMABUF_RENDERER", "1")

	app := NewApp()

	err := wails.Run(&options.App{
		Title:     "EchoScript",
		Width:     1280,
		Height:    800,
		MinWidth:  1000,
		MinHeight: 640,
		AssetServer: &assetserver.Options{
			Assets: assets,
		},
		BackgroundColour: &options.RGBA{R: 10, G: 14, B: 20, A: 1},
		OnStartup:        app.startup,
		OnShutdown:       app.shutdown,
		SingleInstanceLock: &options.SingleInstanceLock{
			UniqueId: "echoscript-single-instance-lock",
		},
		Bind: []interface{}{
			app,
		},
	})

	if err != nil {
		log.Fatal(err)
	}
}
