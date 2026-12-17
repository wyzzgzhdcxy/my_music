package whttp

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// OnActivate 是单例激活回调，由调用方通过 SetOnActivate 注册。
// HTTP handler 运行在独立 goroutine，注册也可能来自其它 goroutine，因此需要加锁。
var (
	activateMu sync.RWMutex
	onActivate func()
)

func SetOnActivate(fn func()) {
	activateMu.Lock()
	onActivate = fn
	activateMu.Unlock()
}

func getOnActivate() func() {
	activateMu.RLock()
	fn := onActivate
	activateMu.RUnlock()
	return fn
}

// OnQuit 是退出请求回调。关闭按钮走本地 HTTP /quit 而不是 Wails binding，
// 避免 WebView2→Go 的同步 IPC 与「销毁 WebView2」在同一条调用链上互等。
var (
	quitMu sync.RWMutex
	onQuit func()
)

func SetOnQuit(fn func()) {
	quitMu.Lock()
	onQuit = fn
	quitMu.Unlock()
}

func getOnQuit() func() {
	quitMu.RLock()
	fn := onQuit
	quitMu.RUnlock()
	return fn
}

var allowedExts = map[string]bool{
	".jpg": true, ".jpeg": true, ".png": true, ".gif": true, ".bmp": true,
	".webp": true, ".svg": true, ".ico": true, ".tiff": true, ".tif": true,
	".heic": true, ".heif": true, ".psd": true, ".raw": true, ".dng": true,
	".cr2": true, ".nef": true, ".arw": true, ".jp2": true, ".j2k": true,
	".icns": true, ".wbmp": true, ".jxr": true, ".hdp": true, ".wdp": true,
	".mp3": true, ".wav": true, ".flac": true, ".ogg": true, ".aac": true,
	".m4a": true, ".wma": true, ".ape": true, ".opus": true, ".alac": true,
	".ac3": true, ".dts": true, ".aiff": true, ".aif": true, ".mid": true,
	".midi": true, ".oga": true, ".spx": true, ".amr": true, ".mmf": true,
	".mp4": true, ".avi": true, ".mkv": true, ".mov": true, ".webm": true,
	".flv": true, ".wmv": true, ".m4v": true, ".3gp": true, ".mpeg": true,
	".mpg": true, ".mpv": true, ".ts": true, ".m2ts": true, ".mts": true,
	".vob": true, ".ogv": true, ".rm": true, ".rmvb": true, ".qt": true,
	".swf": true, ".f4v": true, ".smil": true,
}

var allowedImageExts = map[string]bool{
	".jpg": true, ".jpeg": true, ".png": true, ".webp": true, ".gif": true, ".bmp": true,
}

var audioExts = map[string]bool{
	".mp3": true, ".wav": true, ".flac": true, ".ogg": true, ".aac": true,
	".m4a": true, ".wma": true, ".ape": true, ".opus": true, ".alac": true,
	".aiff": true, ".aif": true, ".mid": true, ".midi": true, ".oga": true,
	".spx": true, ".amr": true, ".mmf": true,
}

// Server 持有一个可关闭的文件服务器。退出时必须调用 Shutdown，
// 否则 WebView2 里正在播放的 <audio>/<video> 会保持长连接，
// 销毁窗口时 WebView2 会一直等这些请求结束，表现为「点关闭卡死」。
type Server struct {
	srv    *http.Server
	ln     net.Listener
	cancel context.CancelFunc
}

var (
	serverMu     sync.Mutex
	server       *Server
	serverToken  string
	allowedRoots struct {
		sync.RWMutex
		items []string
	}
)

// Token 返回本次服务实例的路径令牌；Start 之前为空。
func Token() string {
	serverMu.Lock()
	defer serverMu.Unlock()
	return serverToken
}

// SetAllowedRoots 设置允许 /file、/audio 读取的根目录（绝对路径），
// 之外的任意路径一律 403。会整体替换旧值。
func SetAllowedRoots(roots ...string) {
	cleaned := make([]string, 0, len(roots))
	for _, r := range roots {
		if r == "" {
			continue
		}
		abs, err := filepath.Abs(r)
		if err != nil {
			continue
		}
		cleaned = append(cleaned, filepath.Clean(abs))
	}
	allowedRoots.Lock()
	allowedRoots.items = cleaned
	allowedRoots.Unlock()
}

func isAllowedPath(p string) bool {
	abs, err := filepath.Abs(p)
	if err != nil {
		return false
	}
	abs = filepath.Clean(abs)
	allowedRoots.RLock()
	defer allowedRoots.RUnlock()
	for _, root := range allowedRoots.items {
		// Windows 路径大小写不敏感，统一用 EqualFold；同时要求目录边界，
		// 避免 /data/music-evil 被 /data/music 前缀命中。
		if strings.EqualFold(abs, root) {
			return true
		}
		prefix := root + string(filepath.Separator)
		if len(abs) > len(prefix) && strings.EqualFold(abs[:len(prefix)], prefix) {
			return true
		}
	}
	return false
}

// Start 在本机 port 上启动文件服务（":0" 表示由系统分配空闲端口）。
// 返回实际监听地址与一个随机的路径令牌：所有请求必须形如 /<token>/file，
// 令牌由 GetWhttpAddr() 随地址一起下发给前端，避免本机任意进程/网页
// 直接读取文件或调用 /quit、/activate。
func Start(port string) (addr string, token string, err error) {
	ln, err := net.Listen("tcp", "127.0.0.1"+port)
	if err != nil {
		return "", "", fmt.Errorf("端口 %s 被占用: %v", port, err)
	}

	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		_ = ln.Close()
		return "", "", fmt.Errorf("生成访问令牌失败: %w", err)
	}
	token = hex.EncodeToString(buf)

	ctx, cancel := context.WithCancel(context.Background())

	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		dispatch(w, r, token)
	})

	srv := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       30 * time.Second,
		// BaseContext 让所有请求共享一个可取消的 context：Shutdown 时 cancel
		// 会立刻中止正在 io.Copy 的大文件传输，而不必等客户端断开。
		BaseContext: func(net.Listener) context.Context { return ctx },
	}

	s := &Server{srv: srv, ln: ln, cancel: cancel}
	serverMu.Lock()
	server = s
	serverToken = token
	serverMu.Unlock()

	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("[whttp] 服务异常退出: %v", err)
		}
	}()

	return ln.Addr().String(), token, nil
}

// dispatch 统一校验路径令牌，再按剩余路径分发。
func dispatch(w http.ResponseWriter, r *http.Request, token string) {
	if r.Method == http.MethodOptions {
		corsHeaders(w)
		w.WriteHeader(http.StatusNoContent)
		return
	}
	rest := strings.TrimPrefix(r.URL.Path, "/")
	parts := strings.SplitN(rest, "/", 2)
	if token == "" || len(parts) == 0 || parts[0] != token {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}
	endpoint := "/"
	if len(parts) == 2 {
		endpoint = "/" + parts[1]
	}
	switch endpoint {
	case "/file":
		fileHandler(w, r)
	case "/audio":
		audioHandler(w, r)
	case "/activate":
		activateHandler(w, r)
	case "/quit":
		quitHandler(w, r)
	default:
		_, _ = w.Write([]byte("文件服务器\n用法:\n  /file?path=文件完整路径   (通用文件，支持图片/音频/视频)\n  /audio?path=音频路径     (音频流，支持拖动/进度)\n"))
	}
}

func corsHeaders(w http.ResponseWriter) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Access-Control-Allow-Methods", "GET, HEAD, OPTIONS")
	w.Header().Set("Access-Control-Allow-Headers", "Range, range")
	w.Header().Set("Access-Control-Expose-Headers", "Content-Length, Content-Range, Content-Type, ETag")
}

// Shutdown 立刻终止所有连接并关闭监听端口。该方法必须非阻塞可重入，
// 因为它会在 Wails 主线程执行 cleanup 时被调用。
func Shutdown() {
	serverMu.Lock()
	s := server
	server = nil
	serverToken = ""
	serverMu.Unlock()
	SetAllowedRoots() // 清空白名单，避免残留引用
	if s == nil {
		return
	}
	s.cancel()
	// Close 会强行断开所有活跃连接（含正在传输的音频流）。
	// 先 Close 再 Shutdown，避免等待优雅退出拖住主线程。
	_ = s.srv.Close()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	_ = s.srv.Shutdown(shutdownCtx)
	_ = s.ln.Close()
	SetOnActivate(nil)
	SetOnQuit(nil)
}

// ctxReader 让长文件传输能感知服务器关闭。
type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c ctxReader) Read(p []byte) (int, error) {
	select {
	case <-c.ctx.Done():
		return 0, c.ctx.Err()
	default:
	}
	return c.r.Read(p)
}

func fileHandler(w http.ResponseWriter, r *http.Request) {
	filePath := r.URL.Query().Get("path")
	if filePath == "" {
		http.Error(w, "请提供 path 参数\n例: /file?path=E:/images/photo.jpg", http.StatusBadRequest)
		return
	}

	cleanPath, ok := cleanRequestedPath(filePath)
	if !ok {
		http.Error(w, "非法路径或不在允许的目录内", http.StatusForbidden)
		return
	}

	info, err := os.Stat(cleanPath)
	if err != nil {
		if os.IsNotExist(err) {
			http.Error(w, "文件不存在: "+cleanPath, http.StatusNotFound)
		} else {
			http.Error(w, "无法访问: "+err.Error(), http.StatusInternalServerError)
		}
		return
	}

	if info.IsDir() {
		http.Error(w, "暂不支持目录访问", http.StatusForbidden)
		return
	}

	ext := strings.ToLower(filepath.Ext(cleanPath))
	if !allowedExts[ext] {
		http.Error(w, "不支持的文件类型，仅允许图片、音频、视频文件", http.StatusForbidden)
		return
	}

	contentType := mime.TypeByExtension(ext)
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	w.Header().Set("Content-Type", contentType)
	corsHeaders(w)

	// 图片走标准 ServeFile（内部已处理 Range/缓存/HEAD）。
	if allowedImageExts[ext] {
		http.ServeFile(w, r, cleanPath)
		return
	}

	// 音视频走带 context 的传输，退出时能立刻中止。
	serveMedia(w, r, cleanPath, contentType, info.Size(), info.ModTime().UnixNano(), false)
}

func activateHandler(w http.ResponseWriter, r *http.Request) {
	if fn := getOnActivate(); fn != nil {
		fn()
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("OK"))
}

// quitHandler 只做一件事：把响应立刻发回去，然后在独立 goroutine 里触发退出。
// 绝不能在这里同步执行清理（Shutdown 会关掉自身所在的 server），也不能
// 让前端等待任何 Wails 侧的返回。
func quitHandler(w http.ResponseWriter, r *http.Request) {
	corsHeaders(w)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("OK"))
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
	if fn := getOnQuit(); fn != nil {
		// 响应已 Flush，直接起 goroutine 触发退出，不再人为加延时。
		// 不能在 handler 里同步调用：退出流程会 Shutdown 掉自身所在的 server。
		go fn()
	}
}

func audioContentType(ext string) string {
	switch ext {
	case ".wav":
		return "audio/wav"
	case ".flac":
		return "audio/flac"
	case ".m4a":
		return "audio/mp4"
	case ".ogg":
		return "audio/ogg"
	case ".aac":
		return "audio/aac"
	case ".mp3":
		return "audio/mpeg"
	}
	return "audio/mpeg"
}

func audioHandler(w http.ResponseWriter, r *http.Request) {
	filePath := r.URL.Query().Get("path")
	if filePath == "" {
		http.Error(w, "请提供 path 参数\n例: /audio?path=E:/music/song.mp3", http.StatusBadRequest)
		return
	}

	cleanPath, ok := cleanRequestedPath(filePath)
	if !ok {
		http.Error(w, "非法路径或不在允许的目录内", http.StatusForbidden)
		return
	}

	info, err := os.Stat(cleanPath)
	if err != nil {
		if os.IsNotExist(err) {
			http.Error(w, "文件不存在: "+cleanPath, http.StatusNotFound)
		} else {
			http.Error(w, "无法访问: "+err.Error(), http.StatusInternalServerError)
		}
		return
	}

	if info.IsDir() {
		http.Error(w, "暂不支持目录访问", http.StatusForbidden)
		return
	}

	ext := strings.ToLower(filepath.Ext(cleanPath))
	if !audioExts[ext] {
		http.Error(w, "不支持的音频格式", http.StatusForbidden)
		return
	}

	serveMedia(w, r, cleanPath, audioContentType(ext), info.Size(), info.ModTime().UnixNano(), true)
}

// cleanRequestedPath 统一做路径归一化、越权检查与根目录白名单检查。
func cleanRequestedPath(raw string) (string, bool) {
	raw = strings.ReplaceAll(raw, "\\", "/")
	cleanPath := filepath.Clean(raw)
	// 逐段检查，避免 "foo..bar" 之类正常文件名被误判为越权。
	for _, part := range strings.Split(filepath.ToSlash(cleanPath), "/") {
		if part == ".." {
			return "", false
		}
	}
	if !isAllowedPath(cleanPath) {
		return "", false
	}
	return cleanPath, true
}

// parseByteRange 解析单段 Range 头，支持 "start-end"、"start-" 与后缀 "-N"。
// 返回 (start, end, ok)；ok=false 表示请求不满足，应回 416。
func parseByteRange(header string, fileSize int64) (int64, int64, bool) {
	rangePart := strings.TrimPrefix(strings.TrimSpace(header), "bytes=")
	if i := strings.Index(rangePart, ","); i >= 0 {
		// 多段 Range 浏览器不会用于媒体播放，只取第一段。
		rangePart = rangePart[:i]
	}
	parts := strings.Split(rangePart, "-")
	if len(parts) != 2 || fileSize <= 0 {
		return 0, 0, false
	}

	var start, end int64
	var err error
	if parts[0] == "" {
		// 后缀范围：bytes=-500 表示最后 500 字节
		suffix, e := strconv.ParseInt(parts[1], 10, 64)
		if e != nil || suffix <= 0 {
			return 0, 0, false
		}
		if suffix > fileSize {
			suffix = fileSize
		}
		start, end = fileSize-suffix, fileSize-1
		return start, end, true
	}

	start, err = strconv.ParseInt(parts[0], 10, 64)
	if err != nil || start < 0 || start >= fileSize {
		return 0, 0, false
	}
	end = fileSize - 1
	if parts[1] != "" {
		end, err = strconv.ParseInt(parts[1], 10, 64)
		if err != nil || end < start {
			return 0, 0, false
		}
		if end >= fileSize {
			end = fileSize - 1
		}
	}
	return start, end, true
}

func writeRangeNotSatisfiable(w http.ResponseWriter, fileSize int64) {
	w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", fileSize))
	http.Error(w, "Range 不满足", http.StatusRequestedRangeNotSatisfiable)
}

// serveMedia 支持 Range 的可中断媒体传输，供 /file 与 /audio 共用。
func serveMedia(w http.ResponseWriter, r *http.Request, path, contentType string, fileSize, modTime int64, etagEnabled bool) {
	file, err := os.Open(path)
	if err != nil {
		http.Error(w, "无法打开文件: "+err.Error(), http.StatusInternalServerError)
		return
	}
	defer file.Close()

	if etagEnabled {
		etag := fmt.Sprintf(`"%x"`, modTime)
		w.Header().Set("ETag", etag)
		w.Header().Set("Cache-Control", "private, max-age=3600")
		if cachedETag := r.Header.Get("If-None-Match"); cachedETag == etag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
	}

	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Accept-Ranges", "bytes")
	corsHeaders(w)

	reader := ctxReader{ctx: r.Context(), r: file}

	rangeHeader := r.Header.Get("Range")
	if rangeHeader == "" {
		w.Header().Set("Content-Length", strconv.FormatInt(fileSize, 10))
		if r.Method == http.MethodHead {
			return
		}
		_, _ = io.Copy(w, reader)
		return
	}

	start, end, ok := parseByteRange(rangeHeader, fileSize)
	if !ok {
		writeRangeNotSatisfiable(w, fileSize)
		return
	}
	if _, err := file.Seek(start, io.SeekStart); err != nil {
		http.Error(w, "无法定位文件", http.StatusInternalServerError)
		return
	}

	contentLength := end - start + 1
	w.Header().Set("Content-Length", strconv.FormatInt(contentLength, 10))
	w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, fileSize))
	w.WriteHeader(http.StatusPartialContent)
	if r.Method == http.MethodHead {
		return
	}
	_, _ = io.CopyN(w, reader, contentLength)
}
