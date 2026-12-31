package main

import (
	"log"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/linux"
	"github.com/wailsapp/wails/v2/pkg/options/mac"
	"github.com/wailsapp/wails/v2/pkg/options/windows"

	"github.com/Benzyl-titanium/open-scantool/frontend"
)

// Version is injected at build time via -ldflags "-X main.Version=..."
var Version = "1.0.1"

func main() {
	app := NewApp()

	err := wails.Run(&options.App{
		Title:     "OpenScanTool - 跨平台网络广播终端配置与升级工具",
		Width:     1320,
		Height:    840,
		MinWidth:  1024,
		MinHeight: 680,
		AssetServer: &assetserver.Options{
			Assets: frontend.Assets,
		},
		BackgroundColour: &options.RGBA{R: 15, G: 23, B: 42, A: 1},
		OnStartup:        app.startup,
		OnShutdown:       app.shutdown,
		Bind: []any{
			app,
		},
		Linux: &linux.Options{
			ProgramName: "open-scantool",
		},
		Windows: &windows.Options{
			WebviewIsTransparent: false,
			WindowIsTranslucent:  false,
			Theme:                windows.SystemDefault,
		},
		Mac: &mac.Options{
			TitleBar: mac.TitleBarDefault(),
			About: &mac.AboutInfo{
				Title:   "OpenScanTool",
				Message: "开源跨平台网络广播终端扫描、跨网段配置与固件升级工具 (" + Version + ")",
			},
		},
	})
	if err != nil {
		log.Fatal(err)
	}
}
