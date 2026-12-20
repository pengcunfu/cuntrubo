package main

import (
	"context"
	"embed"
	"log"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
)

//go:embed all:frontend/dist
var assets embed.FS

func main() {
	app, err := NewApp()
	if err != nil {
		log.Fatalf("初始化失败: %v", err)
	}

	err = wails.Run(&options.App{
		Title:     "cuntrubo",
		Width:     1160,
		Height:    660,
		MinWidth:  900,
		MinHeight: 540,
		AssetServer: &assetserver.Options{
			Assets: assets,
		},
		BackgroundColour: &options.RGBA{R: 244, G: 246, B: 250, A: 1},
		OnStartup:        app.startup,
		OnBeforeClose: func(ctx context.Context) (prevent bool) {
			// 关闭窗口前清理系统代理，避免系统残留指向已退出程序
			if app.sysProxyOn {
				_ = app.disableSystemProxy()
			}
			return false
		},
		Bind: []interface{}{
			app,
		},
	})
	if err != nil {
		log.Fatalf("运行失败: %v", err)
	}
}
