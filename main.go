package main

import (
	"context"
	"embed"
	"log"
	"os"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"

	"cuntrubo/internal/updater"
)

//go:embed all:frontend/dist
var assets embed.FS

func main() {
	// 自更新助手模式：以 --apply-update 启动的第二进程，不获取单实例锁、不创建窗口，
	// 等待旧进程退出后完成 exe 替换、重启与看门狗回滚。
	if updater.IsApplyHelper(os.Args[1:]) {
		os.Exit(updater.RunApplyHelper(os.Args[1:]))
	}

	app, err := NewApp()
	if err != nil {
		log.Fatalf("初始化失败: %v", err)
	}

	// 静默启动：--silent 参数（开机自启场景）或设置里的 silent_start。
	// 启动时隐藏主窗口，仅显示托盘图标；点击托盘图标可唤起主窗口。
	app.silent = hasArg("--silent") || app.store.Settings().SilentStart
	// --start-proxy：供升级脚本在替换 exe 后恢复升级前的代理运行状态。
	app.startProxy = hasArg("--start-proxy")

	err = wails.Run(&options.App{
		StartHidden: app.silent,
		SingleInstanceLock: &options.SingleInstanceLock{
			UniqueId: "cuntrubo",
			// 已在运行（可能静默在托盘）时再次启动：唤起主窗口而不是开新实例。
			// --quit：升级脚本用来请求正在运行的实例优雅退出（清理系统代理 / Git 代理）。
			// 以 --silent 触发的二次启动（如开机自启）不打扰用户，保持窗口隐藏。
			OnSecondInstanceLaunch: func(data options.SecondInstanceData) {
				if hasArgIn(data.Args, "--quit") {
					go app.Quit()
					return
				}
				if hasArgIn(data.Args, "--silent") {
					return
				}
				go app.showWindow()
			},
		},
		Title:     "cuntrubo",
		Width:     960,
		Height:    680,
		MinWidth:  900,
		MinHeight: 540,
		AssetServer: &assetserver.Options{
			Assets: assets,
		},
		BackgroundColour:  &options.RGBA{R: 244, G: 246, B: 250, A: 1},
		OnStartup:         app.startup,
		OnShutdown:        app.shutdown,
		HideWindowOnClose: true, // 关闭窗口时隐藏到托盘继续运行，从托盘菜单「退出」真正退出
		OnBeforeClose: func(ctx context.Context) (prevent bool) {
			// 真正退出前清理系统代理 / Git 代理 / 托盘图标，避免残留指向已退出程序
			app.cleanup()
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
