package main

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/dhowden/tag"
	"github.com/wailsapp/wails/v3/pkg/application"
	"my_music/internal/wcj-go-common/whttp"
)

// App struct
type App struct {
	ctx         context.Context
	httpClient  *http.Client // 封面等通用下载，10s 超时
	lyricClient *http.Client // 歌词下载，4s 超时，避免 4 次串行尝试拖到 40s
	whttpAddr   string       // host:port，不含协议与令牌
	whttpToken  string       // 本地文件服务的路径令牌
	startTime   time.Time

	// lyricDB 会由退出 goroutine 置空，而 binding 调用在独立 goroutine 中读它，
	// 必须加锁，否则是数据竞争（go race 可复现）。
	lyricDBMu sync.RWMutex
	lyricDB   *sql.DB

	quitOnce     sync.Once // 前端关闭按钮只允许触发一次退出
	shutdownOnce sync.Once // 资源清理只允许执行一次
	fastExitOnce sync.Once // /quit 与 ServiceShutdown 两条退出路径共享的幂等锁
}

func (a *App) getLyricDB() *sql.DB {
	a.lyricDBMu.RLock()
	db := a.lyricDB
	a.lyricDBMu.RUnlock()
	return db
}

func (a *App) setLyricDB(db *sql.DB) {
	a.lyricDBMu.Lock()
	a.lyricDB = db
	a.lyricDBMu.Unlock()
}

// NewApp creates a new App application struct
func NewApp() *App {
	// 复用 Transport 的连接池，避免每个请求新建 TCP/TLS 连接；
	// 同时限制空闲连接数，退出时不会有大量连接残留。
	transport := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		MaxIdleConns:          20,
		MaxIdleConnsPerHost:   4,
		IdleConnTimeout:       30 * time.Second,
		TLSHandshakeTimeout:   5 * time.Second,
		ResponseHeaderTimeout: 8 * time.Second,
	}
	return &App{
		httpClient:  &http.Client{Timeout: 10 * time.Second, Transport: transport},
		lyricClient: &http.Client{Timeout: 4 * time.Second, Transport: transport},
		startTime:   time.Now(),
	}
}

// startup is called when the app starts. The context is saved
// so we can call the runtime methods
func (a *App) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	a.ctx = ctx
	elapsed := time.Since(a.startTime)
	log.Printf("[启动] Wails startup 完成 耗时: %s", elapsed)

	// 初始化歌词数据库：库文件放统一数据目录（D:\myData\lyrics.db），
	// 缓存/歌词/封面等其余数据仍在 getDataDir()。
	db, err := openLyricDB(lyricDBDir())
	if err != nil {
		log.Printf("[启动] 歌词数据库初始化失败: %v", err)
	} else {
		a.setLyricDB(db)
		log.Printf("[启动] 歌词数据库初始化完成")
	}

	// 启动 whttp 文件服务器（用于封面图片、音频等）。
	// 用 ":0" 让系统分配空闲端口，彻底避免固定 19891 被第三方占用导致
	// 单例误判 / 服务起不来；每次启动生成随机令牌随地址一起下发给前端。
	log.Printf("[whttp] 正在启动...")
	addr, token, err := whttp.Start(":0")
	if err != nil {
		log.Printf("[whttp] 启动失败: %v", err)
	} else {
		a.whttpAddr = addr
		a.whttpToken = token
		log.Printf("[whttp] 已启动 %s", addr)
		// 只允许读取应用数据目录；音乐目录在 GetMediaFiles 扫描时追加。
		whttp.SetAllowedRoots(getDataDir())
		// 把地址与令牌写入锁文件，供第二实例做单例激活。
		writeInstanceInfo(addr, token)
		// 注册单例激活回调
		whttp.SetOnActivate(a.activateWindow)
		// 关闭按钮走 /quit（普通 HTTP 请求），不经过 Wails binding 的同步 IPC。
		whttp.SetOnQuit(a.Quit)
	}

	// 打印背景图片路径用于调试
	log.Printf("[调试] 背景图片路径: %s", filepath.Join(getThemeDir(), "background.png"))
	return nil
}

// ServiceShutdown 由 Wails 在退出流程（主线程）中调用。
// 必须保持非阻塞：主线程此刻还要销毁 WebView2 窗口。
// 在这里也启用硬兜底，覆盖系统标题栏关闭 / Alt+F4 / 任务栏关闭等
// 不经过 /quit 端点的路径。
func (a *App) ServiceShutdown() error {
	// 系统标题栏 ✕ / Alt+F4 / 任务栏关闭会走这里。Wails 接下来要执行
	// destroy -> chromium.ShuttingDown -> main() 返回，既慢又可能触发
	// "exitsyscall: syscall frame is no longer valid" 崩溃。直接截断它。
	log.Printf("[退出] ServiceShutdown 开始清理资源")
	a.fastExit("系统关闭请求")
	return nil
}

// releaseResources 释放 HTTP 服务、后台任务和数据库，幂等且可在任意 goroutine 调用。
func (a *App) releaseResources() {
	a.shutdownOnce.Do(func() {
		exiting.Store(true)
		// 1. 先断掉 WebView2 正在使用的音频/封面长连接并释放端口，
		//    否则销毁窗口时 WebView2 会等待挂起请求结束，导致「卡死」。
		whttp.Shutdown()
		// 2. 停掉缩略图后台任务和可能残留的 ffmpeg 子进程。
		stopThumbnailWorker()
		// 3. 关闭歌词库（先取走引用再在锁外 Close，避免长时间持锁）。
		a.lyricDBMu.Lock()
		db := a.lyricDB
		a.lyricDB = nil
		a.lyricDBMu.Unlock()
		if db != nil {
			if err := db.Close(); err != nil {
				log.Printf("[退出] 关闭歌词库失败: %v", err)
			}
		}
		// 4. 关闭 HTTP 客户端空闲连接。
		if t, ok := a.httpClient.Transport.(*http.Transport); ok {
			t.CloseIdleConnections()
		}
		log.Printf("[退出] 资源清理完成")
	})
}

// hideMainWindow 让窗口立刻从屏幕消失。
//
// 只有进程退出时窗口才会消失的话，中间任何清理/销毁耗时用户都能看见；
// 先 SW_HIDE 再在后台收尾，点击到窗口消失基本只有一次 HTTP 往返（几毫秒）。
// Hide 经 InvokeSync 派发到 Wails 主线程，主线程此刻空闲在消息循环里，很快；
// 即便它偶尔被拖住，fastExit 的 120ms 硬兜底也会直接结束进程。
func hideMainWindow() {
	app := application.Get()
	if app == nil {
		return
	}
	if win, ok := app.Window.Get("main"); ok && win != nil {
		win.Hide()
	}
}

// fastExit 是所有关闭路径的统一出口，目标：点击即消失、无感收尾。
//
// 为什么不走 application.Get().Quit()：
//   - 它经 InvokeSync(a.impl.destroy) 把 destroy 投递到主线程，主线程再执行
//     cleanup() -> chromium.ShuttingDown()，共用 UDF 时容易与浏览器进程互等；
//   - 更致命的是 destroy 会让消息循环结束、Run() 返回、main() 返回。Wails 的
//     Windows 主线程被 runtime.LockOSThread 锁定且 WndProc 是 cgo callback，
//     Go runtime 在 main 返回后调用 runtime.exit 时会抛
//     "fatal error: exitsyscall: syscall frame is no longer valid"，
//     打印全部 goroutine 栈期间窗口僵住，正是「点关闭卡死 / 未响应」的表现。
//
// 由普通 goroutine 调用 os.Exit 不触碰主线程损坏的 syscall 帧；窗口与
// WebView2 资源由 Windows 回收，端口、句柄、连接随进程结束一并释放。
func (a *App) fastExit(reason string) {
	a.fastExitOnce.Do(func() {
		log.Printf("[退出] %s", reason)
		exiting.Store(true)

		// 1. 视觉上的「立即关闭」：先隐藏窗口，不等任何销毁链。
		go hideMainWindow()

		// 2. 硬兜底：无论清理是否卡住，120ms 内进程一定结束
		//    （远小于 Windows 判定窗口「未响应」的 5s 阈值）。
		time.AfterFunc(120*time.Millisecond, func() {
			log.Printf("[退出] 清理超时，直接结束进程")
			os.Exit(0)
		})

		// 3. 后台快速清理后立刻结束；不等 IndexedDB 写入完成，
		//    播放状态本来在播放过程中每 5 秒就会自动保存一次。
		go func() {
			a.releaseResources()
			log.Printf("[退出] 清理完成，直接结束进程")
			os.Exit(0)
		}()
	})
}

// Quit 由 /quit 端点（或前端异常兜底）调用，立即返回、不阻塞调用方。
func (a *App) Quit() {
	a.quitOnce.Do(func() {
		a.fastExit("收到退出请求")
	})
}

// activateWindow 激活并置顶窗口
func (a *App) activateWindow() {
	if exiting.Load() {
		return
	}
	app := application.Get()
	if app == nil {
		log.Printf("[单例] 应用实例为空，无法激活窗口")
		return
	}
	win, ok := app.Window.Get("main")
	if !ok || win == nil {
		log.Printf("[单例] 找不到窗口，无法激活")
		return
	}

	win.UnMinimise()
	win.Show()
	win.SetAlwaysOnTop(true)
	log.Printf("[单例] 窗口已激活并置顶")

	// 延迟取消置顶，确保用户能看到窗口
	time.AfterFunc(800*time.Millisecond, func() {
		// 退出过程中窗口可能已销毁，此时再调用窗口 API 会卡住主线程。
		if exiting.Load() {
			return
		}
		win.SetAlwaysOnTop(false)
		log.Printf("[单例] 取消置顶")
	})
}

// LogMessage logs a message with timestamp from frontend
func (a *App) LogMessage(msg string) {
	elapsed := time.Since(a.startTime)
	log.Printf("[前端] %s (启动后 %s)", msg, elapsed)
}

// GetWhttpAddr 返回带路径令牌的文件服务基址。
// 前端所有 /file、/quit 等 URL 都由它拼接，令牌自动随路径带上，
// 无需为每处请求单独传参；whttp 侧 dispatch 会统一校验。
func (a *App) GetWhttpAddr() string {
	if a.whttpAddr == "" || a.whttpToken == "" {
		return ""
	}
	return "http://" + a.whttpAddr + "/" + a.whttpToken
}

// SelectMusicFolder opens a native folder picker dialog
func (a *App) SelectMusicFolder() string {
	if application.Get() == nil {
		return ""
	}
	dirPath, err := application.Get().Dialog.OpenFileWithOptions(&application.OpenFileDialogOptions{
		Title:                "选择音乐文件夹",
		CanChooseDirectories: true,
		CanChooseFiles:       false,
	}).PromptForSingleSelection()
	if err != nil {
		log.Printf("[SelectMusicFolder] 选择取消或失败: %v", err)
		return ""
	}
	log.Printf("[SelectMusicFolder] 选择的路径: %s", dirPath)
	return dirPath
}

// MusicFile represents a music or video file
type MusicFile struct {
	Name           string `json:"name"`
	Path           string `json:"path"`
	Size           string `json:"size"`
	Quality        string `json:"quality"`
	Artist         string `json:"artist"`
	Title          string `json:"title"`
	LyricPath      string `json:"lyricPath"`
	BackgroundPath string `json:"backgroundPath"`
	CoverPath      string `json:"coverPath"`
	ThumbnailPath  string `json:"thumbnailPath"`
	IsVideo        bool   `json:"isVideo"`
}

// MediaFilesResult holds the file list and the detected mode
type MediaFilesResult struct {
	Files       []MusicFile `json:"files"`
	IsVideoMode bool        `json:"isVideoMode"`
}

// 包级复用，避免每次调用都分配 map / 多次遍历字符串。
var losslessExts = map[string]bool{".flac": true, ".ape": true, ".wav": true}
var audioExts = map[string]bool{
	".mp3": true, ".wav": true, ".flac": true,
	".m4a": true, ".ogg": true, ".aac": true,
	".wma": true, ".ape": true,
}
var videoExts = map[string]bool{
	".mp4": true, ".mkv": true, ".avi": true,
	".mov": true, ".wmv": true, ".webm": true,
}
var localImageExts = map[string]bool{
	".jpg": true, ".jpeg": true, ".png": true, ".gif": true, ".webp": true, ".bmp": true,
}

// 文件名里常见的两种转义写法：_u0026（下划线）与 \u0026（反斜杠，JSON 风格）。
var normalizeReplacer = strings.NewReplacer(
	" ", "", "　", "",
	"_u0026", "&", "_u003D", "=", "_u003C", "<", "_u003E", ">",
	"_u0027", "'", `_u0022`, `"`,
	`\u0026`, "&", `\u003D`, "=", `\u003C`, "<", `\u003E`, ">",
	`\u0027`, "'", `\u0022`, `"`,
)

// normalize removes spaces and special chars for fuzzy matching
func normalize(s string) string {
	return normalizeReplacer.Replace(s)
}

// sanitizeFileName 去掉 Windows 文件名非法字符。
// 封面/歌词文件名部分来自 tag 元数据或网络搜索结果，可能含 \ / : 等字符，
// 直接拼进路径会报 "The system cannot find the path specified"。
func sanitizeFileName(s string) string {
	cleaned := strings.Map(func(r rune) rune {
		switch r {
		case '\\', '/', ':', '*', '?', '"', '<', '>', '|':
			return -1
		}
		if r < 32 {
			return -1
		}
		return r
	}, s)
	return strings.TrimSpace(cleaned)
}

// inferQuality infers audio quality from file extension and size
// 优先按格式判断，无损格式直接返回，其他根据大小估算（存在误差）
func inferQuality(ext string, size int64) string {
	// 无损格式直接判定（扩展名可靠）
	if losslessExts[ext] {
		return "无损"
	}

	// 有损格式根据文件大小估算（存在误差，因为音质还取决于码率和时长）
	// 估算依据：假设平均歌曲时长4分钟，320kbps≈10MB，128kbps≈4MB
	sizeMB := size / (1024 * 1024)
	if sizeMB < 6 {
		return "流畅" // 可能是128kbps或更低
	}
	if sizeMB < 25 {
		return "高清" // 可能是192-320kbps
	}
	return "超清" // 可能是320kbps+或较长的高码率文件
}

// 分隔符按长度降序，避免 " - " 被 "-" 提前切开。
var nameSeparators = [...]string{" - ", " — ", " – ", " -", "- ", "—", "–", "-"}

// parseMusicName extracts artist and title from music file name
// Common format: "Artist - Title" or "Title - Artist"
func parseMusicName(fileName string) (artist string, title string) {
	// Remove extension
	name := strings.TrimSuffix(fileName, filepath.Ext(fileName))

	for _, sep := range nameSeparators {
		parts := strings.SplitN(name, sep, 2)
		if len(parts) >= 2 {
			artist = strings.TrimSpace(parts[0])
			title = strings.TrimSpace(parts[1])
			if artist != "" && title != "" {
				return artist, title
			}
		}
	}

	return "", ""
}

// buildLyricMap pre-scans lyricDir and returns a map of normalized music name -> lyric path
func buildLyricMap(lyricDir string) map[string]string {
	lyricMap := make(map[string]string)
	entries, err := os.ReadDir(lyricDir)
	if err != nil {
		return lyricMap
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(strings.ToLower(entry.Name()), ".lrc") {
			continue
		}
		lrcBase := normalize(strings.TrimSuffix(entry.Name(), ".lrc"))
		lyricMap[lrcBase] = filepath.Join(lyricDir, entry.Name())
	}
	return lyricMap
}

// buildCoverMap pre-scans coverDir and returns maps for background and cover images.
// 与 GetCover 共用 getCoverIndex 这一份带 TTL 的索引，避免两套扫描逻辑各自维护。
func buildCoverMap(coverDir string) (backgroundMap map[string]string, coverMap map[string]string) {
	backgroundMap = make(map[string]string)
	coverMap = make(map[string]string)
	// Create cover directory if not exists
	if err := os.MkdirAll(coverDir, 0o755); err != nil {
		return
	}
	for base, p := range getCoverIndex(coverDir) {
		if base == "background" {
			backgroundMap["_background_"] = p
			continue
		}
		coverMap[base] = p
	}
	return
}

// 元数据缓存：key 含 path/size/mtime，文件没变就不必重新打开并解析 tag。
// 每次全量扫描后整体替换，缓存大小始终等于当前目录文件数，不会无限增长。
type metaCacheKey struct {
	path    string
	size    int64
	modTime int64
}

type mediaMeta struct {
	artist string
	title  string
}

var (
	scanMu      sync.Mutex // 避免并发扫描重复读盘，也保护缓存整体替换
	metaCacheMu sync.RWMutex
	metaCache   = make(map[metaCacheKey]mediaMeta)
)

func cachedMeta(key metaCacheKey) (mediaMeta, bool) {
	metaCacheMu.RLock()
	m, ok := metaCache[key]
	metaCacheMu.RUnlock()
	return m, ok
}

// GetMediaFiles returns all media files and determines the playback mode
// If video files > audio files -> Video Mode, otherwise -> Music Mode
func (a *App) GetMediaFiles(musicDir string) MediaFilesResult {
	// 返回 [] 而不是 nil，JSON 里是 [] 而不是 null。
	files := make([]MusicFile, 0)
	var audioCount, videoCount int

	if musicDir == "" {
		return MediaFilesResult{Files: files, IsVideoMode: false}
	}

	scanMu.Lock()
	defer scanMu.Unlock()

	// 音乐目录由用户自选，扫描时追加进文件服务白名单；数据目录始终允许。
	whttp.SetAllowedRoots(getDataDir(), musicDir)

	// Pre-scan directories once
	lyricDir := filepath.Join(getDataDir(), "lyrics")
	lyricMap := buildLyricMap(lyricDir)
	coverDir := filepath.Join(getDataDir(), "cover")
	backgroundMap, coverMap := buildCoverMap(coverDir)

	entries, err := os.ReadDir(musicDir)
	if err != nil {
		return MediaFilesResult{Files: files, IsVideoMode: false}
	}

	files = make([]MusicFile, 0, len(entries))
	freshMeta := make(map[metaCacheKey]mediaMeta, len(entries))

	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		ext := strings.ToLower(filepath.Ext(entry.Name()))
		isVideo := videoExts[ext]
		isAudio := audioExts[ext]

		if !isAudio && !isVideo {
			continue
		}

		info, err := entry.Info()
		if err != nil {
			continue
		}
		size := info.Size()
		sizeStr := formatSize(size)
		fileName := entry.Name()
		filePath := filepath.Join(musicDir, fileName)
		fileBase := normalize(strings.TrimSuffix(fileName, filepath.Ext(fileName)))

		// Lookup from pre-built maps
		lyricPath := ""
		backgroundPath := backgroundMap["_background_"]
		coverPath := coverMap[fileBase]

		if !isVideo {
			lyricPath = lyricMap[fileBase]
		}

		// Read metadata from audio/video file；命中缓存则跳过磁盘 I/O。
		metaKey := metaCacheKey{path: filePath, size: size, modTime: info.ModTime().UnixNano()}
		cached, hit := cachedMeta(metaKey)
		var artist, title string
		if hit {
			artist, title = cached.artist, cached.title
			// 命中也必须写回 freshMeta：扫描结束会整体替换 metaCache，
			// 漏掉这一行会让缓存交替失效（每次扫描都重新读全部文件的 tag）。
			freshMeta[metaKey] = cached
		} else {
			if f, err := os.Open(filePath); err == nil {
				meta, err := tag.ReadFrom(f)
				f.Close()
				if err == nil {
					artist = strings.TrimSpace(meta.Artist())
					title = strings.TrimSpace(meta.Title())
				}
			}
			freshMeta[metaKey] = mediaMeta{artist: artist, title: title}
		}
		// Fallback to parsed filename if metadata is empty。
		// 用原始文件名（含空格）解析，normalize 后的名字会把 " - " 压成 "-"。
		if artist == "" || title == "" {
			aArtist, aTitle := parseMusicName(strings.TrimSuffix(fileName, filepath.Ext(fileName)))
			if artist == "" {
				artist = aArtist
			}
			if title == "" {
				title = aTitle
			}
		}

		// 如果没匹配到封面，用歌名(title)模糊匹配
		if coverPath == "" && title != "" {
			coverPath = coverMap[normalize(title)]
		}

		quality := ""
		if isVideo {
			videoCount++
			// Video quality could be inferred from resolution but we'll leave it empty
		} else {
			audioCount++
			quality = inferQuality(ext, size)
		}

		// Get thumbnail for video files - async version, non-blocking
		thumbnailPath := ""
		if isVideo {
			thumbnailPath = GetVideoThumbnailAsync(filePath)
		}

		files = append(files, MusicFile{
			Name:           fileName,
			Path:           filePath,
			Size:           sizeStr,
			Quality:        quality,
			Artist:         artist,
			Title:          title,
			LyricPath:      lyricPath,
			BackgroundPath: backgroundPath,
			CoverPath:      coverPath,
			ThumbnailPath:  thumbnailPath,
			IsVideo:        isVideo,
		})
	}

	metaCacheMu.Lock()
	metaCache = freshMeta
	metaCacheMu.Unlock()

	// Determine mode: Video Mode if video count > audio count
	isVideoMode := videoCount > audioCount

	return MediaFilesResult{Files: files, IsVideoMode: isVideoMode}
}

// LyricResult holds the lyric content and the path (if newly downloaded)
type LyricResult struct {
	Content   string `json:"content"`
	LyricPath string `json:"lyricPath"`
}

// GetLyric 读取歌词：本地 .lrc > 歌词库缓存 > 音频内嵌 > 在线下载。
// 本地文件优先，用户手工修改 .lrc 才能立即生效。
func (a *App) GetLyric(lyricPath string, artist string, title string, musicPath string, duration float64) LyricResult {
	log.Printf("[GetLyric] lyricPath=%s, artist=%s, title=%s, musicPath=%s, duration=%.0f", lyricPath, artist, title, musicPath, duration)

	// If lyric file exists, read and return (local LRC file)
	if lyricPath != "" {
		data, err := os.ReadFile(lyricPath)
		if err == nil {
			return LyricResult{Content: string(data), LyricPath: lyricPath}
		}
	}

	// 歌词库作为缓存兜底：新 key 用完整路径，兼容旧版的纯文件名 key。
	if db := a.getLyricDB(); db != nil && musicPath != "" {
		musicName := strings.TrimSuffix(filepath.Base(musicPath), filepath.Ext(musicPath))
		if content := getLyricFromDB(db, lyricDBKey(musicPath), musicName+".lrc"); content != "" {
			return LyricResult{Content: content}
		}
	}

	// Try embedded lyrics from audio file
	if musicPath != "" {
		if f, err := os.Open(musicPath); err == nil {
			meta, err := tag.ReadFrom(f)
			f.Close()
			if err == nil {
				lyrics := meta.Lyrics()
				// Check if embedded lyrics have timestamps (synced)
				if lyrics != "" && strings.Contains(lyrics, "[") {
					log.Printf("[GetLyric] 使用音频内嵌歌词，长度: %d 字符", len(lyrics))
					return LyricResult{Content: lyrics}
				}
			}
		}
	}

	// If no artist/title provided, try parsing from filename
	if artist == "" || title == "" {
		fileArtist, fileTitle := parseMusicName(filepath.Base(musicPath))
		if artist == "" {
			artist = fileArtist
		}
		if title == "" {
			title = fileTitle
		}
	}

	// Still no artist/title (or no file to save against), skip download
	if artist == "" || title == "" || musicPath == "" {
		log.Printf("[GetLyric] 无法获取歌手/歌名/路径，跳过下载")
		return LyricResult{}
	}

	log.Printf("[GetLyric] 下载歌词: artist=%s, title=%s", artist, title)

	// 同一首歌的并发/重复下载合并为一次，失败结果短期负缓存。
	// 单次 HTTP 超时 4s（lyricClient），再加 12s 总截止，最坏约 12s 而非 40s。
	deadline := time.Now().Add(12 * time.Second)
	try := func(fn func() string) string {
		if time.Now().After(deadline) {
			log.Printf("[GetLyric] 下载总时限已到，跳过后续尝试")
			return ""
		}
		return fn()
	}
	downloadedPath := withNetDedup("lyric:"+musicPath, func() string {
		p := try(func() string { return a.downloadLyric(musicPath, artist, title, duration) })
		if p == "" {
			log.Printf("[GetLyric] 第一次尝试失败，尝试交换: title=%s, artist=%s", title, artist)
			p = try(func() string { return a.downloadLyric(musicPath, title, artist, duration) })
		}
		if p == "" {
			log.Printf("[GetLyric] LRCIB 失败，尝试网易云: %s - %s", artist, title)
			p = try(func() string { return a.downloadLyricFromNetEase(musicPath, artist, title) })
			if p == "" {
				log.Printf("[GetLyric] 网易云第一次尝试失败，尝试交换: %s - %s", title, artist)
				p = try(func() string { return a.downloadLyricFromNetEase(musicPath, title, artist) })
			}
		}
		return p
	})

	if downloadedPath == "" {
		return LyricResult{}
	}

	// Read and return the downloaded lyric
	data, err := os.ReadFile(downloadedPath)
	if err != nil {
		return LyricResult{}
	}
	log.Printf("[GetLyric] 下载歌词成功: %s", downloadedPath)
	return LyricResult{Content: string(data), LyricPath: downloadedPath}
}

// LRCIB API response
type LrcLibResponse struct {
	ID         int     `json:"id"`
	TrackName  string  `json:"trackName"`
	ArtistName string  `json:"artistName"`
	AlbumName  string  `json:"albumName"`
	Duration   float64 `json:"duration"`
	Lyrics     string  `json:"syncedLyrics"`
}

// fetchLyricFromLRCIB downloads synced lyrics from LRCIB by artist and title
func fetchLyricFromLRCIB(client *http.Client, artist, title string, duration float64) string {
	reqURL := fmt.Sprintf("https://lrclib.net/api/get?artist_name=%s&track_name=%s&duration=%.0f",
		url.QueryEscape(artist),
		url.QueryEscape(title),
		duration)

	log.Printf("[歌词下载] 正在查询 LRCIB: %s - %s", artist, title)
	log.Printf("[歌词下载] URL: %s", reqURL)

	resp, err := client.Get(reqURL)
	if err != nil {
		log.Printf("[歌词下载] 请求失败: %v", err)
		return ""
	}
	defer resp.Body.Close()

	if resp.StatusCode != 200 {
		log.Printf("[歌词下载] LRCIB 返回状态码: %d", resp.StatusCode)
		return ""
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		log.Printf("[歌词下载] 读取响应失败: %v", err)
		return ""
	}

	var result LrcLibResponse
	if err := json.Unmarshal(body, &result); err != nil {
		log.Printf("[歌词下载] 解析 JSON 失败: %v, body: %s", err, string(body))
		return ""
	}

	// 必须有同步歌词（时间戳），普通歌词不要
	if result.Lyrics == "" {
		log.Printf("[歌词下载] LRCIB 未找到有时间戳的歌词: %s - %s, body: %s", artist, title, string(body))
		return ""
	}

	log.Printf("[歌词下载] 成功获取歌词: %s - %s", artist, title)
	return result.Lyrics
}

// downloadLyric downloads lyric from LRCIB and saves to lyricsDir
func (a *App) downloadLyric(musicPath string, artist string, title string, duration float64) string {
	log.Printf("[歌词下载] 开始下载歌词: %s - %s, 时长: %.0f秒", artist, title, duration)

	lyricsDir := filepath.Join(getDataDir(), "lyrics")
	log.Printf("[歌词下载] 歌词目录: %s", lyricsDir)
	if err := os.MkdirAll(lyricsDir, 0755); err != nil {
		log.Printf("[歌词下载] 创建目录失败: %v", err)
		return ""
	}

	lyricContent := fetchLyricFromLRCIB(a.lyricClient, artist, title, duration)
	log.Printf("[歌词下载] 获取到的歌词长度: %d 字符", len(lyricContent))
	if lyricContent == "" {
		log.Printf("[歌词下载] 获取歌词内容为空: %s - %s", artist, title)
		return ""
	}

	// Use the same filename as the music file (just change extension to .lrc)
	musicName := strings.TrimSuffix(filepath.Base(musicPath), filepath.Ext(musicPath))
	lyricPath := filepath.Join(lyricsDir, musicName+".lrc")
	log.Printf("[歌词下载] 保存路径: %s", lyricPath)

	if err := os.WriteFile(lyricPath, []byte(lyricContent), 0644); err != nil {
		log.Printf("[歌词下载] 保存文件失败: %v", err)
		return ""
	}

	if db := a.getLyricDB(); db != nil {
		saveLyricToDB(db, lyricDBKey(musicPath), lyricContent)
	}

	log.Printf("[歌词下载] 歌词已保存: %s", lyricPath)
	return lyricPath
}

// ============== 网易云歌词获取 ==============

// NetEaseLyricSearchResult 网易云歌词搜索结果
type NetEaseLyricSearchResult struct {
	Code   int `json:"code"`
	Result struct {
		Songs []struct {
			ID      int    `json:"id"`
			Name    string `json:"name"`
			Artists []struct {
				Name string `json:"name"`
			} `json:"artists"`
		} `json:"songs"`
	} `json:"result"`
}

// NetEaseLyricContent 网易云歌词内容
type NetEaseLyricContent struct {
	Code int `json:"code"`
	LRC  struct {
		Lyric string `json:"lyric"`
	} `json:"lrc,omitempty"`
}

// fetchLyricFromNetEase 通过网易云API获取歌词
func (a *App) fetchLyricFromNetEase(artist, title string) string {
	// 搜索歌曲
	searchURL := fmt.Sprintf("http://music.163.com/api/search/get?s=%s&type=1&limit=1",
		url.QueryEscape(artist+" "+title))

	resp, err := a.lyricClient.Get(searchURL)
	if err != nil {
		log.Printf("[网易云歌词] 搜索请求失败: %v", err)
		return ""
	}
	defer resp.Body.Close()

	if resp.StatusCode != 200 {
		log.Printf("[网易云歌词] 搜索返回状态码: %d", resp.StatusCode)
		return ""
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		log.Printf("[网易云歌词] 读取搜索响应失败: %v", err)
		return ""
	}

	var searchResult NetEaseLyricSearchResult
	if err := json.Unmarshal(body, &searchResult); err != nil {
		log.Printf("[网易云歌词] 解析搜索结果失败: %v", err)
		return ""
	}

	if searchResult.Code != 200 || len(searchResult.Result.Songs) == 0 {
		log.Printf("[网易云歌词] 未找到歌曲: %s - %s", artist, title)
		return ""
	}

	songID := searchResult.Result.Songs[0].ID
	log.Printf("[网易云歌词] 找到歌曲 ID: %d, 名称: %s", songID, searchResult.Result.Songs[0].Name)

	// 获取歌词
	lyricURL := fmt.Sprintf("http://music.163.com/api/song/lyric?id=%d&lv=1&kv=1&tv=-1", songID)
	resp, err = a.lyricClient.Get(lyricURL)
	if err != nil {
		log.Printf("[网易云歌词] 获取歌词请求失败: %v", err)
		return ""
	}
	defer resp.Body.Close()

	if resp.StatusCode != 200 {
		log.Printf("[网易云歌词] 获取歌词返回状态码: %d", resp.StatusCode)
		return ""
	}

	body, err = io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		log.Printf("[网易云歌词] 读取歌词响应失败: %v", err)
		return ""
	}

	var lyricResult NetEaseLyricContent
	if err := json.Unmarshal(body, &lyricResult); err != nil {
		log.Printf("[网易云歌词] 解析歌词结果失败: %v", err)
		return ""
	}

	if lyricResult.Code != 200 || lyricResult.LRC.Lyric == "" {
		log.Printf("[网易云歌词] 未获取到歌词: %s - %s", artist, title)
		return ""
	}

	log.Printf("[网易云歌词] 成功获取歌词: %s - %s", artist, title)
	return lyricResult.LRC.Lyric
}

// downloadLyricFromNetEase 从网易云下载歌词
func (a *App) downloadLyricFromNetEase(musicPath, artist, title string) string {
	log.Printf("[网易云歌词] 开始下载歌词: %s - %s", artist, title)

	lyricsDir := filepath.Join(getDataDir(), "lyrics")
	if err := os.MkdirAll(lyricsDir, 0755); err != nil {
		log.Printf("[网易云歌词] 创建目录失败: %v", err)
		return ""
	}

	lyricContent := a.fetchLyricFromNetEase(artist, title)
	if lyricContent == "" {
		log.Printf("[网易云歌词] 获取歌词内容为空: %s - %s", artist, title)
		return ""
	}

	// 使用音乐文件名作为歌词文件名
	musicName := strings.TrimSuffix(filepath.Base(musicPath), filepath.Ext(musicPath))
	lyricPath := filepath.Join(lyricsDir, musicName+".lrc")

	if err := os.WriteFile(lyricPath, []byte(lyricContent), 0644); err != nil {
		log.Printf("[网易云歌词] 保存文件失败: %v", err)
		return ""
	}

	if db := a.getLyricDB(); db != nil {
		saveLyricToDB(db, lyricDBKey(musicPath), lyricContent)
	}

	log.Printf("[网易云歌词] 歌词已保存: %s", lyricPath)
	return lyricPath
}

func formatSize(bytes int64) string {
	const KB = 1024
	const MB = KB * 1024
	const GB = MB * 1024
	if bytes >= GB {
		return fmt.Sprintf("%.1fGB", float64(bytes)/GB)
	}
	if bytes >= MB {
		return fmt.Sprintf("%.1fMB", float64(bytes)/MB)
	}
	if bytes < KB {
		return fmt.Sprintf("%dB", bytes)
	}
	return fmt.Sprintf("%dKB", bytes/KB)
}

// getThumbnailDir returns the thumbnail cache directory.
// 目录只创建一次：原实现每次 GetVideoThumbnailAsync 都 MkdirAll，扫描视频时是纯浪费。
var (
	thumbnailDirOnce  sync.Once
	thumbnailDirValue string
)

func getThumbnailDir() string {
	thumbnailDirOnce.Do(func() {
		thumbnailDirValue = filepath.Join(getDataDir(), "thumbnails")
		if err := os.MkdirAll(thumbnailDirValue, 0755); err != nil {
			log.Printf("[Thumbnail] 创建缩略图目录失败: %v", err)
		}
	})
	return thumbnailDirValue
}

var (
	thumbnailQueue    chan thumbnailTask
	thumbnailQuit     chan struct{}
	thumbnailStartOne sync.Once
	thumbnailStopOne  sync.Once
	exiting           atomic.Bool
)

type thumbnailTask struct {
	videoPath     string
	thumbnailPath string
}

// startThumbnailWorker 启动唯一的后台 worker（channel 驱动，不再忙等轮询）。
func startThumbnailWorker() {
	thumbnailStartOne.Do(func() {
		thumbnailQueue = make(chan thumbnailTask, 128)
		thumbnailQuit = make(chan struct{})
		go func() {
			for {
				select {
				case <-thumbnailQuit:
					log.Printf("[Thumbnail] 后台任务已停止")
					return
				case task := <-thumbnailQueue:
					log.Printf("[Thumbnail] 后台生成封面: %s", task.videoPath)
					if err := generateVideoThumbnail(task.videoPath, task.thumbnailPath); err != nil {
						log.Printf("[Thumbnail] 后台生成封面失败: %v", err)
					} else {
						log.Printf("[Thumbnail] 后台封面已生成: %s", task.thumbnailPath)
					}
				}
			}
		}()
	})
}

// stopThumbnailWorker 通知后台 worker 退出，非阻塞。
func stopThumbnailWorker() {
	if thumbnailQuit != nil {
		thumbnailStopOne.Do(func() { close(thumbnailQuit) })
	}
}

// enqueueThumbnail 投递任务；队列满或已退出时直接丢弃，绝不阻塞调用方。
func enqueueThumbnail(task thumbnailTask) bool {
	startThumbnailWorker()
	select {
	case <-thumbnailQuit:
		return false
	case thumbnailQueue <- task:
		return true
	default:
		log.Printf("[Thumbnail] 队列已满，跳过: %s", task.videoPath)
		return false
	}
}

// GetVideoThumbnailAsync checks cache and returns immediately, queues thumbnail for background generation
func GetVideoThumbnailAsync(videoPath string) string {
	if videoPath == "" {
		return ""
	}

	thumbDir := getThumbnailDir()

	videoBase := strings.TrimSuffix(filepath.Base(videoPath), filepath.Ext(videoPath))
	// 去掉文件名末尾的 . (filepath.Ext 对 "xxx." 返回 ".")
	videoBase = strings.TrimRight(videoBase, ".")
	thumbnailName := videoBase + "_thumb.jpg"
	thumbnailPath := filepath.Join(thumbDir, thumbnailName)

	// Check if thumbnail already exists - if so, return immediately
	if _, err := os.Stat(thumbnailPath); err == nil {
		return thumbnailPath
	}

	// 投递后台任务（非阻塞，队列满或已退出时跳过）
	enqueueThumbnail(thumbnailTask{videoPath: videoPath, thumbnailPath: thumbnailPath})

	return ""
}

// GetVideoThumbnail generates or retrieves a cached thumbnail for a video file
// This is blocking - waits for thumbnail generation if not cached
func GetVideoThumbnail(videoPath string) string {
	if videoPath == "" {
		return ""
	}

	thumbDir := getThumbnailDir()

	videoBase := strings.TrimSuffix(filepath.Base(videoPath), filepath.Ext(videoPath))
	// 去掉文件名末尾的 . (filepath.Ext 对 "xxx." 返回 ".")
	videoBase = strings.TrimRight(videoBase, ".")
	thumbnailName := videoBase + "_thumb.jpg"
	thumbnailPath := filepath.Join(thumbDir, thumbnailName)

	// Check if thumbnail already exists
	if _, err := os.Stat(thumbnailPath); err == nil {
		return thumbnailPath
	}

	// Generate thumbnail using ffmpeg
	log.Printf("[Thumbnail] 正在生成封面: %s", videoPath)
	err := generateVideoThumbnail(videoPath, thumbnailPath)
	if err != nil {
		log.Printf("[Thumbnail] 生成封面失败: %v", err)
		return ""
	}

	log.Printf("[Thumbnail] 封面已生成: %s", thumbnailPath)
	return thumbnailPath
}

const thumbnailTimeout = 20 * time.Second

// generateVideoThumbnail uses ffmpeg to extract the first frame of the video.
// -ss before -i seeks before input (fast); -2 keeps dimensions divisible by 2.
func generateVideoThumbnail(videoPath string, outputPath string) error {
	args := []string{
		"-y",
		"-ss", "00:00:00",
		"-i", videoPath,
		"-vframes", "1",
		"-q:v", "2",
		"-vf", "scale='min(1920,iw)':-2",
		outputPath,
	}
	return runCommandWithTimeout(args, thumbnailTimeout)
}

// runCommandWithTimeout 执行 ffmpeg 并限制最长耗时，避免损坏的视频把后台 worker 永久卡住。
// 不修改传入的切片，避免调用方复用参数时出现副作用。
func runCommandWithTimeout(args []string, timeout time.Duration) error {
	exe, err := exec.LookPath("ffmpeg")
	if err != nil {
		// Windows 下 PATHEXT 未覆盖时补一次显式查找
		for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
			p := filepath.Join(dir, "ffmpeg.exe")
			if _, statErr := os.Stat(p); statErr == nil {
				exe = p
				err = nil
				break
			}
		}
		if err != nil {
			return fmt.Errorf("未找到 ffmpeg，请确认已加入 PATH: %w", err)
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	// 用 exec.Command 直接调用，不经过 shell，避免文件名中的特殊字符被解释。
	execCmd := exec.CommandContext(ctx, exe, args...)
	if runtime.GOOS == "windows" {
		execCmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	}
	output, err := execCmd.CombinedOutput()
	if err != nil {
		if ctx.Err() != nil {
			log.Printf("[Thumbnail] ffmpeg 超时(%s): %v", timeout, args)
			return ctx.Err()
		}
		log.Printf("[Thumbnail] ffmpeg 执行失败: %v, output: %s", err, string(output))
		return err
	}
	return nil
}

// ClearThumbnails 清空缓存：缩略图、主题背景图与设置文件一并删除。
func (a *App) ClearThumbnails() error {
	clearThemeFiles()
	thumbDir := getThumbnailDir()
	entries, err := os.ReadDir(thumbDir)
	if err != nil {
		// Directory doesn't exist, nothing to clear
		return nil
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		filePath := filepath.Join(thumbDir, entry.Name())
		if err := os.Remove(filePath); err != nil {
			log.Printf("[ClearThumbnails] 删除缩略图失败: %v", err)
			return err
		}
	}
	log.Printf("[ClearThumbnails] 缩略图缓存已清理")
	return nil
}

var (
	dataDirOnce  sync.Once
	dataDirValue string
)

// getDataDir returns the application data directory (C:\Users\xxx\AppData\Local\my_music)
// 结果缓存：原实现每次调用都做一次 MkdirAll，在扫描/播放路径上被高频调用，属于无谓的磁盘 I/O。
func getDataDir() string {
	dataDirOnce.Do(func() {
		dir := os.Getenv("LOCALAPPDATA")
		if dir == "" {
			dir, _ = os.UserConfigDir()
		}
		dataDirValue = filepath.Join(dir, "my_music")
		if err := os.MkdirAll(dataDirValue, 0755); err != nil {
			log.Printf("[数据目录] 创建失败: %v", err)
		}
	})
	return dataDirValue
}

// OpenCacheFolder opens the data folder in Windows Explorer
func (a *App) OpenCacheFolder() {
	dir := getDataDir()
	cmd := exec.Command("explorer", dir)
	// Start 而非 Run：explorer 偶尔不会立即返回，避免阻塞 binding 调用线程。
	if err := cmd.Start(); err != nil {
		log.Printf("[OpenCacheFolder] 打开目录失败: %v", err)
		return
	}
	// 仍要 Wait 回收子进程，避免留下僵尸进程（在独立 goroutine 里不阻塞调用方）。
	go func() { _ = cmd.Wait() }()
}

// getThemeDir returns the theme directory path (AppData\Local\my_music\theme)
func getThemeDir() string {
	return filepath.Join(getDataDir(), "theme")
}

// SaveBgImage saves a background image (base64 data URL) to the theme directory
// Returns true if background image exists after saving
func (a *App) SaveBgImage(base64Data string) (bool, error) {
	if base64Data == "" {
		return false, nil
	}

	// Decode base64 data URL
	dataStr := base64Data
	if strings.HasPrefix(base64Data, "data:") {
		commaIdx := strings.Index(base64Data, ",")
		if commaIdx > 0 {
			dataStr = base64Data[commaIdx+1:]
		}
	}

	data, err := base64.StdEncoding.DecodeString(dataStr)
	if err != nil {
		log.Printf("[SaveBgImage] 解码 base64 失败: %v", err)
		return false, fmt.Errorf("解码图片数据失败: %v", err)
	}

	// Create theme directory if not exists
	themeDir := getThemeDir()
	if err := os.MkdirAll(themeDir, 0755); err != nil {
		log.Printf("[SaveBgImage] 创建 theme 目录失败: %v", err)
		return false, fmt.Errorf("创建目录失败: %v", err)
	}

	// Save to background.png in theme directory
	bgImagePath := filepath.Join(themeDir, "background.png")
	if err := os.WriteFile(bgImagePath, data, 0644); err != nil {
		log.Printf("[SaveBgImage] 保存图片失败: %v", err)
		return false, fmt.Errorf("保存图片失败: %v", err)
	}

	log.Printf("[SaveBgImage] 背景图片已保存: %s", bgImagePath)
	return true, nil
}

// GetThemeBgPath returns the full path of theme background image
func (a *App) GetThemeBgPath() string {
	return filepath.Join(getThemeDir(), "background.png")
}

// SettingsResult holds all color settings
type SettingsResult struct {
	BgColor       string `json:"bgColor"`
	BtnColor      string `json:"btnColor"`
	VizColor      string `json:"vizColor"`
	LyricColor    string `json:"lyricColor"`
	TitleColor    string `json:"titleColor"`
	TitlebarColor string `json:"titlebarColor"`
	LyricsColor   string `json:"lyricsColor"`
}

// SaveSettings saves all color settings to a JSON file in theme directory
func (a *App) SaveSettings(settings string) error {
	themeDir := getThemeDir()
	if err := os.MkdirAll(themeDir, 0755); err != nil {
		log.Printf("[SaveSettings] 创建 theme 目录失败: %v", err)
		return fmt.Errorf("创建目录失败: %v", err)
	}

	settingsPath := filepath.Join(themeDir, "settings.json")
	if err := os.WriteFile(settingsPath, []byte(settings), 0644); err != nil {
		log.Printf("[SaveSettings] 保存设置失败: %v", err)
		return fmt.Errorf("保存设置失败: %v", err)
	}

	log.Printf("[SaveSettings] 设置已保存: %s", settingsPath)
	return nil
}

// GetSettings reads all color settings from the JSON file in theme directory
func (a *App) GetSettings() (string, error) {
	themeDir := getThemeDir()
	settingsPath := filepath.Join(themeDir, "settings.json")

	if _, err := os.Stat(settingsPath); err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		return "", err
	}

	data, err := os.ReadFile(settingsPath)
	if err != nil {
		return "", err
	}

	// Validate it's valid JSON
	var settings SettingsResult
	if err := json.Unmarshal(data, &settings); err != nil {
		log.Printf("[GetSettings] 解析设置文件失败: %v", err)
		return "", nil
	}

	return string(data), nil
}

// clearThemeFiles 删除主题背景图与设置文件，作为清空缓存的一部分（私有，不生成 binding）。
func clearThemeFiles() {
	themeDir := getThemeDir()
	for _, name := range []string{"background.png", "settings.json"} {
		p := filepath.Join(themeDir, name)
		if _, err := os.Stat(p); err == nil {
			if err := os.Remove(p); err != nil {
				log.Printf("[ClearThemeFiles] 删除 %s 失败: %v", name, err)
			}
		}
	}
	log.Printf("[ClearThemeFiles] 主题文件已清理")
}

// NetEaseSongDetail 网易云歌曲详情响应
type NetEaseSongDetail struct {
	Songs []struct {
		Album struct {
			PicURL string `json:"picUrl"`
		} `json:"album"`
	} `json:"songs"`
}

// NetEaseSearchResult 网易云搜索响应
type NetEaseSearchResult struct {
	Result struct {
		Songs []struct {
			ID   int    `json:"id"`
			Name string `json:"name"`
			// API 实际返回 artists 数组；若声明成 string 会让整个 json.Unmarshal
			// 返回 UnmarshalTypeError，导致封面搜索永远失败。字段没被使用，直接忽略。
			Artists []struct {
				Name string `json:"name"`
			} `json:"artists"`
		} `json:"songs"`
	} `json:"result"`
}

// fetchCoverFromNetEase 从网易云获取歌曲封面并保存到 cover 目录
// 返回保存后的封面路径，如果失败返回空字符串
func (a *App) fetchCoverFromNetEase(artist string, title string, fileBase string) string {
	if artist == "" && title == "" {
		log.Printf("[FetchCover] 歌手和歌名都为空，跳过")
		return ""
	}

	coverDir := filepath.Join(getDataDir(), "cover")
	if err := os.MkdirAll(coverDir, 0755); err != nil {
		log.Printf("[FetchCover] 创建 cover 目录失败: %v", err)
		return ""
	}

	// 构造搜索关键词：优先用 "歌手 歌名" 格式
	searchKeyword := title
	if artist != "" {
		searchKeyword = artist + " " + title
	}

	// 搜索歌曲 ID
	// 只取首个匹配结果，limit=100 会白白下载上百首歌的 JSON。
	searchURL := fmt.Sprintf("http://music.163.com/api/search/get?s=%s&type=1&limit=5", url.QueryEscape(searchKeyword))
	log.Printf("[FetchCover] 搜索URL: %s", searchURL)

	req, err := http.NewRequest("GET", searchURL, nil)
	if err != nil {
		log.Printf("[FetchCover] 创建搜索请求失败: %v", err)
		return ""
	}
	req.Header.Set("Referer", "http://music.163.com/")
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36")

	resp, err := a.httpClient.Do(req)
	if err != nil {
		log.Printf("[FetchCover] 搜索请求失败: %v", err)
		return ""
	}
	defer resp.Body.Close()

	if resp.StatusCode != 200 {
		log.Printf("[FetchCover] 搜索返回状态码: %d", resp.StatusCode)
		return ""
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		log.Printf("[FetchCover] 读取搜索响应失败: %v", err)
		return ""
	}

	var searchResult NetEaseSearchResult
	if err := json.Unmarshal(body, &searchResult); err != nil {
		log.Printf("[FetchCover] 解析搜索响应失败: %v", err)
		return ""
	}

	if len(searchResult.Result.Songs) == 0 {
		log.Printf("[FetchCover] 未找到歌曲: %s", searchKeyword)
		return ""
	}

	// 找到匹配的歌曲 ID
	songID := searchResult.Result.Songs[0].ID
	log.Printf("[FetchCover] 找到歌曲 ID: %d, 名称: %s", songID, searchResult.Result.Songs[0].Name)

	// 获取歌曲详情（包含封面 URL）
	detailURL := fmt.Sprintf("https://music.163.com/api/song/detail/?id=%d&ids=[%d]", songID, songID)
	log.Printf("[FetchCover] 详情URL: %s", detailURL)

	req2, err := http.NewRequest("GET", detailURL, nil)
	if err != nil {
		log.Printf("[FetchCover] 创建详情请求失败: %v", err)
		return ""
	}
	req2.Header.Set("Referer", "http://music.163.com/")
	req2.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36")

	resp2, err := a.httpClient.Do(req2)
	if err != nil {
		log.Printf("[FetchCover] 详情请求失败: %v", err)
		return ""
	}
	defer resp2.Body.Close()

	if resp2.StatusCode != 200 {
		log.Printf("[FetchCover] 详情返回状态码: %d", resp2.StatusCode)
		return ""
	}

	body2, err := io.ReadAll(io.LimitReader(resp2.Body, 2<<20))
	if err != nil {
		log.Printf("[FetchCover] 读取详情响应失败: %v", err)
		return ""
	}

	var detailResult NetEaseSongDetail
	if err := json.Unmarshal(body2, &detailResult); err != nil {
		log.Printf("[FetchCover] 解析详情响应失败: %v", err)
		return ""
	}

	if len(detailResult.Songs) == 0 {
		log.Printf("[FetchCover] 未找到歌曲详情")
		return ""
	}

	picURL := detailResult.Songs[0].Album.PicURL
	if picURL == "" {
		log.Printf("[FetchCover] 歌曲无封面图")
		return ""
	}
	log.Printf("[FetchCover] 封面URL: %s", picURL)

	// 下载封面图片
	req3, err := http.NewRequest("GET", picURL, nil)
	if err != nil {
		log.Printf("[FetchCover] 创建图片请求失败: %v", err)
		return ""
	}
	req3.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36")

	resp3, err := a.httpClient.Do(req3)
	if err != nil {
		log.Printf("[FetchCover] 下载封面失败: %v", err)
		return ""
	}
	defer resp3.Body.Close()

	if resp3.StatusCode != 200 {
		log.Printf("[FetchCover] 下载封面返回状态码: %d", resp3.StatusCode)
		return ""
	}

	imageData, err := io.ReadAll(io.LimitReader(resp3.Body, 10<<20))
	if err != nil {
		log.Printf("[FetchCover] 读取封面数据失败: %v", err)
		return ""
	}
	if len(imageData) == 0 {
		log.Printf("[FetchCover] 封面数据为空")
		return ""
	}

	// 保存封面图片，文件名使用 fileBase（原始文件名规范化后的名称）
	base := sanitizeFileName(fileBase)
	if base == "" {
		base = "cover"
	}
	savePath := filepath.Join(coverDir, base+".jpg")

	if err := os.WriteFile(savePath, imageData, 0644); err != nil {
		log.Printf("[FetchCover] 保存封面失败: %v", err)
		return ""
	}

	invalidateCoverIndex()
	log.Printf("[FetchCover] 封面已保存: %s", savePath)
	return savePath
}

// ============== 网络请求去重 / 封面索引缓存 ==============

type inflightCall struct {
	done chan struct{}
	val  string
}

const (
	negCacheTTL         = 2 * time.Minute
	coverIndexTTL       = 30 * time.Second
	netDedupWaitTimeout = 20 * time.Second
)

var (
	netCallMu sync.Mutex
	inflight  = make(map[string]*inflightCall)
	negCache  = make(map[string]time.Time)

	coverIndexMu sync.RWMutex
	coverIndex   map[string]string
	coverIndexAt time.Time
)

// withNetDedup 把同一 key 的并发请求合并成一次；失败结果短期缓存。
// 切歌时 GetCover 与 preloadNextCover 常常同时请求同一首，且失败会反复重试，
// 每次都是 3 个网易云 HTTP 请求，去重后能显著减少网络与主线程 binding 占用。
func withNetDedup(key string, fn func() string) string {
	now := time.Now()
	netCallMu.Lock()
	if exp, ok := negCache[key]; ok && now.Before(exp) {
		netCallMu.Unlock()
		return ""
	}
	if c, ok := inflight[key]; ok {
		netCallMu.Unlock()
		// 等待方也要有上限，避免某个网络调用卡死时所有 binding 一起被拖住。
		select {
		case <-c.done:
			return c.val
		case <-time.After(netDedupWaitTimeout):
			return ""
		}
	}
	c := &inflightCall{done: make(chan struct{})}
	inflight[key] = c
	// 顺带清理过期负缓存，避免无限增长
	if len(negCache) > 128 {
		for k, exp := range negCache {
			if !now.Before(exp) {
				delete(negCache, k)
			}
		}
	}
	netCallMu.Unlock()

	c.val = fn()

	netCallMu.Lock()
	if c.val == "" {
		negCache[key] = time.Now().Add(negCacheTTL)
	} else {
		delete(negCache, key)
	}
	delete(inflight, key)
	close(c.done) // 先写 c.val 再 close，等待方通过 <-c.done 可见
	netCallMu.Unlock()
	return c.val
}

func invalidateCoverIndex() {
	coverIndexMu.Lock()
	coverIndex = nil
	coverIndexMu.Unlock()
}

// getCoverIndex 返回 normalizedBase -> 完整路径 的索引，带 TTL。
// 原实现每次 GetCover 都 ReadDir + 逐个 normalize，封面越多越慢。
func getCoverIndex(coverDir string) map[string]string {
	coverIndexMu.RLock()
	if coverIndex != nil && time.Since(coverIndexAt) < coverIndexTTL {
		m := coverIndex
		coverIndexMu.RUnlock()
		return m
	}
	coverIndexMu.RUnlock()

	coverIndexMu.Lock()
	defer coverIndexMu.Unlock()
	if coverIndex != nil && time.Since(coverIndexAt) < coverIndexTTL {
		return coverIndex
	}
	m := make(map[string]string)
	entries, err := os.ReadDir(coverDir)
	if err == nil {
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			ext := strings.ToLower(filepath.Ext(entry.Name()))
			if !localImageExts[ext] {
				continue
			}
			base := normalize(strings.TrimSuffix(entry.Name(), ext))
			if _, ok := m[base]; !ok {
				m[base] = filepath.Join(coverDir, entry.Name())
			}
		}
	}
	coverIndex = m
	coverIndexAt = time.Now()
	return m
}

// GetCover returns the path to the cover image for a given artist and title
// If no local cover is found, it downloads from NetEase and saves to cover directory
func (a *App) GetCover(artist string, title string) string {
	if artist == "" && title == "" {
		return ""
	}

	coverDir := filepath.Join(getDataDir(), "cover")
	keyword := title
	if artist != "" {
		keyword = artist + " " + title
	}
	normalizedKeyword := normalize(keyword)

	if path, ok := getCoverIndex(coverDir)[normalizedKeyword]; ok {
		return path
	}

	return withNetDedup("cover:"+normalizedKeyword, func() string {
		return a.fetchCoverFromNetEase(artist, title, normalizedKeyword)
	})
}
