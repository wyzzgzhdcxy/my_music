// 共用 WebView2 用户数据目录（UDF）的配置。
//
// 约定：自研的一整套 Wails 程序全部指向同一个用户数据目录：
//
//	%APPDATA%\MySuiteSharedWebView
//
// 同一份 UDF 且都不独占访问（wails3 默认 ExclusiveUserDataFolderAccess = false）
// 时，各程序会共用同一个浏览器进程：省一份 Chromium 的内存，登录态
// （cookie / localStorage）也能互通。
//
// 注意：共用 UDF 的前提是各程序的 WebView2 环境选项一致，否则 WebView2 会
// 直接拒绝创建 controller，表现为窗口起不来。
package main

import (
	"fmt"
	"os"
	"path/filepath"
)

// SharedUserDataFolderName 是共用 WebView2 用户数据目录的末级目录名。
// 所有自研 Wails 程序必须使用同一个名字，才能真正共用浏览器进程。
const SharedUserDataFolderName = "MySuiteSharedWebView"

// SharedUserDataPath 返回 %APPDATA%\MySuiteSharedWebView。
//
// 路径放在 %APPDATA%（漫游）而不是 %LOCALAPPDATA%（本地）：漫游目录会跟着
// 用户账号走。APPDATA 没设时退回到 os.UserConfigDir()，再不行用临时目录兜底，
// 避免退化成相对路径（会被 WebView2 当成程序所在目录）。
func SharedUserDataPath() string {
	base := os.Getenv("APPDATA")
	if base == "" {
		if dir, err := os.UserConfigDir(); err == nil {
			base = dir
		}
	}
	if base == "" {
		base = os.TempDir()
	}
	return filepath.Join(base, SharedUserDataFolderName)
}

// EnsureSharedUserDataDir 建好共用 UDF 目录并确认可写，返回最终路径。
func EnsureSharedUserDataDir() (string, error) {
	dir := SharedUserDataPath()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return dir, fmt.Errorf("创建 WebView2 用户数据目录失败: %w", err)
	}
	probe := filepath.Join(dir, ".write-probe")
	if err := os.WriteFile(probe, []byte("ok"), 0o644); err != nil {
		return dir, fmt.Errorf("WebView2 用户数据目录不可写: %w", err)
	}
	_ = os.Remove(probe)
	return dir, nil
}
