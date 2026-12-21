package main

import (
	"context"
	"fmt"
	"net/url"
	"path/filepath"
	"runtime"
	"time"

	"cuntrubo/internal/engine"
	"cuntrubo/internal/updater"
)

// cmdUpdate 检查并自动更新 CLI 自身。
//   cuntrubo-cli update --check   仅检查是否有新版本
//   cuntrubo-cli update           下载、校验并替换当前可执行文件
//   cuntrubo-cli update --force   即使版本相同也重新下载替换
func cmdUpdate(store *engine.Store, args []string) {
	checkOnly := false
	force := false
	for _, a := range args {
		switch a {
		case "--check", "-c", "check":
			checkOnly = true
		case "--force", "-f", "force":
			force = true
		default:
			fatal(fmt.Errorf("update 未知参数: %s（支持 --check / --force）", a))
		}
	}

	fmt.Printf("当前版本: %s\n", cliVersion)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	m, err := updater.FetchManifest(ctx)
	cancel()
	if err != nil {
		fatal(err)
	}
	info := updater.Compare(cliVersion, m)
	fmt.Printf("最新版本: %s\n", info.LatestVersion)

	if !info.HasUpdate && !force {
		fmt.Println("已是最新版本")
		return
	}
	asset, err := updater.AssetForCLI(m)
	if err != nil {
		fatal(err)
	}
	if checkOnly {
		if info.HasUpdate {
			fmt.Printf("发现新版本 v%s\n", info.LatestVersion)
			fmt.Printf("下载地址: %s\n", asset.URL)
			fmt.Printf("发布页: %s\n", info.ReleaseURL)
			fmt.Println("运行 `cuntrubo-cli update` 自动更新")
		} else {
			fmt.Println("已是最新版本（--force 可强制重新安装）")
		}
		return
	}
	if !info.HasUpdate && force {
		fmt.Println("当前已是最新版本，强制重新安装")
	}

	name := assetFileName(asset.URL, info.LatestVersion)
	dlCtx, dlCancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer dlCancel()
	lastPct := -2
	path, err := updater.Download(dlCtx, asset.URL, asset.SHA256, updater.UpdateDir(), name, func(done, total int64) {
		if total > 0 {
			pct := int(done * 100 / total)
			if pct != lastPct {
				lastPct = pct
				fmt.Printf("\r下载中: %3d%% (%s / %s)", pct, humanBytes(done), humanBytes(total))
			}
			return
		}
		fmt.Printf("\r下载中: %s", humanBytes(done))
	})
	fmt.Println()
	if err != nil {
		fatal(err)
	}
	fmt.Println("SHA256 校验通过")

	err = updater.ApplySelf(updater.InstallOptions{
		NewExe:  path,
		DataDir: store.Dir(),
		Version: info.LatestVersion,
		SHA256:  asset.SHA256,
		NoStart: true,
	})
	if err != nil {
		fatal(err)
	}
	if runtime.GOOS == "windows" {
		fmt.Printf("已启动更新助手，退出后替换为 v%s；更新完成后请重新运行 cuntrubo-cli\n", info.LatestVersion)
	} else {
		fmt.Printf("已更新到 v%s，请重新运行 cuntrubo-cli 生效\n", info.LatestVersion)
		fmt.Println("提示：若 daemon 正在运行，请先执行 `cuntrubo-cli stop`，更新后再重新启动")
	}
}

func assetFileName(rawURL, version string) string {
	if u, err := url.Parse(rawURL); err == nil {
		if base := filepath.Base(u.Path); base != "" && base != "." && base != "/" {
			return base
		}
	}
	name := fmt.Sprintf("cuntrubo-cli-%s-%s-%s", version, runtime.GOOS, runtime.GOARCH)
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return name
}
