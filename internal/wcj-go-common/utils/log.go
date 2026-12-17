package utils

import (
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
)

// logsDir 日志根目录：所有 wails_v3 项目的日志统一落在 D:\logs。
func logsDir() string { return `D:\logs` }

// 单个日志文件上限，超过后滚动为 <name>.log.1，避免长期运行无限增长。
const maxLogSize = 5 << 20 // 5MB

// hasConsole 判断 GUI 构建下是否真的有可写控制台。
// os.Stdout.Fd() != 0 在无控制台的 Windows GUI 进程里并不可靠。
func hasConsole() bool {
	fi, err := os.Stdout.Stat()
	return err == nil && (fi.Mode()&os.ModeCharDevice) != 0
}

// InitLog 初始化日志 all -true 包含文件和控制台  false-仅仅控制台
// 日志写入 D:\logs\<exe>.log。
func InitLog(all bool) {
	// 1. 打开日志文件（如果不存在则创建，追加写入）
	logFn := strings.TrimSuffix(filepath.Base(os.Args[0]), ".exe")
	dir := logsDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		log.Fatalf("无法创建日志目录 %s: %v", dir, err)
	}
	logPath := filepath.Join(dir, logFn+".log")
	if fi, err := os.Stat(logPath); err == nil && fi.Size() > maxLogSize {
		_ = os.Remove(logPath + ".1")
		if err := os.Rename(logPath, logPath+".1"); err != nil {
			log.Printf("日志滚动失败: %v", err)
		}
	}
	file, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		log.Fatalf("无法打开日志文件: %v", err) // 如果连日志文件都打不开，程序无法运行
	}
	// 2. 创建一个 MultiWriter：同时输出到 os.Stdout（控制台）和 file（日志文件）
	// 注意：打包后的 GUI 程序没有控制台，此时只用文件
	if all && hasConsole() {
		multiWriter := io.MultiWriter(os.Stdout, file)
		log.SetOutput(multiWriter)
	} else {
		log.SetOutput(file)
	}
}
