package main

import (
	"embed"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	myUtil "my_music/internal/wcj-go-common/utils"
)

//go:embed all:frontend/dist
var assets embed.FS

//go:embed build/windows/icon.ico
var appIcon []byte

// 单例锁文件同时充当"当前实例地址簿"：内容为 "<host:port>|<token>"。
// 不用固定端口探测来判断是否已有实例——第三方程序占用端口会造成误判。
func instanceLockPath() string {
	return filepath.Join(getDataDir(), "instance.lock")
}

// writeInstanceInfo 由第一实例在服务启动后写入，供第二实例激活窗口。
func writeInstanceInfo(addr, token string) {
	if err := os.WriteFile(instanceLockPath(), []byte(addr+"|"+token), 0o644); err != nil {
		log.Printf("[启动] 写入实例信息失败: %v", err)
	}
}

func readInstanceInfo() (string, string) {
	data, err := os.ReadFile(instanceLockPath())
	if err != nil {
		return "", ""
	}
	parts := strings.SplitN(strings.TrimSpace(string(data)), "|", 2)
	if len(parts) != 2 {
		return "", ""
	}
	return parts[0], parts[1]
}

// tryActivate 用带令牌的 HTTP 请求激活已有实例，超时很短，不拖慢启动。
func tryActivate(addr, token string) bool {
	if addr == "" || token == "" {
		return false
	}
	client := &http.Client{Timeout: 800 * time.Millisecond}
	resp, err := client.Get("http://" + addr + "/" + token + "/activate")
	if err != nil {
		log.Printf("[启动] 连接已有实例失败: %v", err)
		return false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false
	}
	log.Printf("[启动] 已发送激活信号给已有实例，退出")
	return true
}

// acquireSingleInstance 返回 true 表示本进程应作为第一实例继续启动。
// 锁文件残留（上次 os.Exit 没删）靠"激活请求失败"识别为陈旧并清理。
func acquireSingleInstance() bool {
	path := instanceLockPath()
	for attempt := 0; attempt < 12; attempt++ {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if err == nil {
			_, _ = f.WriteString("pending")
			_ = f.Close()
			return true
		}
		if !os.IsExist(err) {
			log.Printf("[启动] 无法创建单例锁，按单实例继续: %v", err)
			return true
		}
		addr, token := readInstanceInfo()
		if addr == "" {
			// 另一实例刚拿到锁、还没写完地址，稍等再判。
			time.Sleep(200 * time.Millisecond)
			continue
		}
		if tryActivate(addr, token) {
			return false
		}
		// 端口已不可达 = 上次退出留下的陈旧锁，删掉重新竞争。
		_ = os.Remove(path)
	}
	log.Printf("[启动] 单例锁竞争超时，按单实例继续启动")
	return true
}

func main() {
	startTime := time.Now()
	myUtil.InitLog(true)
	log.Printf("[启动] ========== 程序开始启动 ========== 时间: %s", startTime.Format("15:04:05.000"))

	if !acquireSingleInstance() {
		return
	}

	// Create an instance of the app structure
	a := NewApp()

	log.Printf("[启动] Wails 应用创建完成 耗时: %s", time.Since(startTime))

	// 共用 WebView2 用户数据目录（UDF）：和自研的其它 Wails 程序指向同一个
	// 目录，各程序共用同一个浏览器进程，登录态也能互通。
	udfPath, udfErr := EnsureSharedUserDataDir()
	if udfErr != nil {
		log.Printf("[ERROR] %v", udfErr)
	}

	wailsApp := application.New(application.Options{
		Name: "我的音乐盒",
		Icon: appIcon,
		Assets: application.AssetOptions{
			Handler: application.AssetFileServerFS(assets),
		},
		Services: []application.Service{
			application.NewService(a),
		},
		Windows: application.WindowsOptions{
			// 共用 UDF：%APPDATA%\MySuiteSharedWebView
			WebviewUserDataPath: udfPath,
		},
		Mac: application.MacOptions{
			ApplicationShouldTerminateAfterLastWindowClosed: true,
		},
	})

	wailsApp.Window.NewWithOptions(application.WebviewWindowOptions{
		Name:             "main",
		Title:            "我的音乐盒",
		Width:            924,
		Height:           568,
		Frameless:        true,
		BackgroundColour: application.NewRGB(10, 15, 30),
		URL:              "/",
	})

	if err := wailsApp.Run(); err != nil {
		log.Printf("[ERROR] Wails Run 返回错误: %v", err)
	}
	log.Printf("[退出] 主循环已结束，总运行时长: %s", time.Since(startTime))
}
