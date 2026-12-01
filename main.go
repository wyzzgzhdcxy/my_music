package main

import (
	"embed"
	"log"
	"net"
	"net/http"
	"time"

	myUtil "github.com/wyzzgzhdcxy/wcj-go-common/utils"
	"github.com/wailsapp/wails/v3/pkg/application"
)

//go:embed all:frontend/dist
var assets embed.FS

//go:embed build/windows/icon.ico
var appIcon []byte

func main() {
	startTime := time.Now()
	myUtil.InitLog(true)
	log.Printf("[启动] ========== 程序开始启动 ========== 时间: %s", startTime.Format("15:04:05.000"))

	// 单例检查：尝试连接 HTTP 服务器端口，端口被占用说明已有实例在运行
	conn, err := net.DialTimeout("tcp", "localhost:19891", 500*time.Millisecond)
	if err == nil {
		conn.Close()
		log.Printf("[启动] 检测到已有实例在运行，将老窗口置顶")
		notifyAndExit()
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
		println("Error:", err.Error())
	}
}

// notifyAndExit 通知已有实例并退出
func notifyAndExit() {
	// 通过 HTTP 请求发送激活信号
	resp, err := http.Get("http://localhost:19891/activate")
	if err != nil {
		log.Printf("[启动] 连接已有实例失败: %v", err)
		return
	}
	resp.Body.Close()
	log.Printf("[启动] 已发送激活信号给已有实例，退出")
}
