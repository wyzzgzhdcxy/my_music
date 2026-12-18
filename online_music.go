package main

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const onlineUserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36"

// 在线接口请求（搜索/封面/歌词，超时较短，避免界面长时间等待）
var onlineAPIHTTPClient = &http.Client{Timeout: 12 * time.Second}

// 候选地址解析（meting 并发请求，限制等待时间，避免慢接口拖住下载）
var onlineResolveHTTPClient = &http.Client{Timeout: 6 * time.Second}

// gdstudio 解析接口（备用源，响应慢/不可用时快速失败，不拖慢主流程）
var onlineGdstudioHTTPClient = &http.Client{Timeout: 2 * time.Second}

// gdstudio 失败退避：全部档位都失败后 5 分钟内不再请求，避免每次下载都白等
var (
	gdstudioBackoffMu    sync.Mutex
	gdstudioBackoffUntil time.Time
)

// 候选地址探测（Range 只取 1 字节，快速确认可用性与文件大小）
var onlineProbeHTTPClient = &http.Client{Timeout: 12 * time.Second}

// 音频文件下载（体积较大、网络可能较慢，给足超时）
var onlineFileHTTPClient = &http.Client{Timeout: 5 * time.Minute}

// OnlineSong 网络搜索到的一首歌曲
type OnlineSong struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Artist   string `json:"artist"`
	Album    string `json:"album"`
	Duration int    `json:"duration"` // 毫秒
	Source   string `json:"source"`   // netease
}

// OnlineDownloadResult 网络歌曲下载结果
type OnlineDownloadResult struct {
	FilePath string `json:"filePath"` // 下载后的音频完整路径
	FileName string `json:"fileName"` // 文件名
	Size     int64  `json:"size"`     // 字节数
	HasCover bool   `json:"hasCover"` // 是否同时下载了封面
	HasLyric bool   `json:"hasLyric"` // 是否同时下载了歌词
}

// SearchOnlineMusic 通过网络搜索歌曲（网易云音乐公开搜索接口）
func (a *App) SearchOnlineMusic(keyword string) ([]OnlineSong, error) {
	keyword = strings.TrimSpace(keyword)
	if keyword == "" {
		return nil, fmt.Errorf("请输入搜索关键词")
	}

	form := url.Values{}
	form.Set("s", keyword)
	form.Set("type", "1")
	form.Set("limit", "20")
	form.Set("offset", "0")

	req, err := http.NewRequest(http.MethodPost, "http://music.163.com/api/search/get/", strings.NewReader(form.Encode()))
	if err != nil {
		return nil, fmt.Errorf("创建搜索请求失败: %v", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", onlineUserAgent)
	req.Header.Set("Referer", "http://music.163.com/")

	resp, err := onlineAPIHTTPClient.Do(req)
	if err != nil {
		log.Printf("[网络搜索] 请求失败: keyword=%q err=%v", keyword, err)
		return nil, fmt.Errorf("网络请求失败: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("搜索接口返回状态码 %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, fmt.Errorf("读取搜索结果失败: %v", err)
	}

	var parsed struct {
		Code   int `json:"code"`
		Result struct {
			Songs []struct {
				ID    int64  `json:"id"`
				Name  string `json:"name"`
				Album struct {
					Name string `json:"name"`
				} `json:"album"`
				Duration int `json:"duration"`
				Artists  []struct {
					Name string `json:"name"`
				} `json:"artists"`
			} `json:"songs"`
		} `json:"result"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("解析搜索结果失败: %v", err)
	}
	if parsed.Code != 0 && parsed.Code != 200 {
		return nil, fmt.Errorf("搜索接口返回错误码 %d", parsed.Code)
	}

	songs := make([]OnlineSong, 0, len(parsed.Result.Songs))
	for _, s := range parsed.Result.Songs {
		if s.ID <= 0 {
			continue
		}
		artists := make([]string, 0, len(s.Artists))
		for _, ar := range s.Artists {
			if n := strings.TrimSpace(ar.Name); n != "" {
				artists = append(artists, n)
			}
		}
		songs = append(songs, OnlineSong{
			ID:       s.ID,
			Name:     s.Name,
			Artist:   strings.Join(artists, " / "),
			Album:    s.Album.Name,
			Duration: s.Duration,
			Source:   "netease",
		})
	}

	log.Printf("[网络搜索] 关键词=%q 结果数=%d", keyword, len(songs))
	return songs, nil
}

// DownloadOnlineMusic 下载网络歌曲到指定音乐目录（同时尽力下载封面与歌词）
func (a *App) DownloadOnlineMusic(songID int64, source, name, artist, musicDir string) (OnlineDownloadResult, error) {
	var result OnlineDownloadResult
	if songID <= 0 {
		return result, fmt.Errorf("无效的歌曲 ID")
	}
	musicDir = strings.TrimSpace(musicDir)
	if musicDir == "" {
		return result, fmt.Errorf("未设置音乐文件夹")
	}
	if err := os.MkdirAll(musicDir, 0o755); err != nil {
		return result, fmt.Errorf("创建音乐目录失败: %v", err)
	}

	src := strings.TrimSpace(source)
	if src == "" {
		src = "netease"
	}
	baseName := buildOnlineBaseName(artist, name, songID)

	// 1. 并发收集所有候选下载地址（meting / gdstudio 多档音质 / 网易云外链）
	candidates, picURL, lrcURL := collectOnlineAudioCandidates(songID, src)
	if len(candidates) == 0 {
		return result, fmt.Errorf("该歌曲暂无可用音源（可能为 VIP 或版权受限）")
	}

	// 2. 并发探测每个候选地址：是否可用、文件大小、是否无损
	available := probeOnlineAudioCandidates(candidates)
	sortProbedCandidates(available)

	// 3. 按“无损优先 -> 文件最大(码率最高) -> 码率提示 -> 来源优先级”顺序下载，
	//    某个候选下载中途失败则自动顺延到下一个候选
	var lastErr error
	for _, cand := range available {
		urls := []string{cand.FinalURL}
		if cand.URL != "" && cand.URL != cand.FinalURL {
			urls = append(urls, cand.URL)
		}
		for _, u := range urls {
			if u == "" {
				continue
			}
			filePath, size, err := downloadAudioToFile(u, musicDir, baseName)
			if err == nil {
				result.FilePath, result.FileName, result.Size = filePath, filepath.Base(filePath), size
				log.Printf("[网络下载] 选用音源: source=%s 无损=%v 探测大小=%d 实际大小=%d url=%s",
					cand.Source, cand.Lossless, cand.Size, size, u)
				break
			}
			lastErr = err
			log.Printf("[网络下载] 下载失败: source=%s url=%s err=%v", cand.Source, u, err)
		}
		if result.FilePath != "" {
			break
		}
	}

	// 4. 全部候选探测失败时，按原始优先级兜底直接尝试完整下载
	//    （个别服务器可能拒绝 Range 探测但允许普通 GET）
	if result.FilePath == "" && len(available) == 0 {
		for _, cand := range candidates {
			filePath, size, err := downloadAudioToFile(cand.URL, musicDir, baseName)
			if err == nil {
				result.FilePath, result.FileName, result.Size = filePath, filepath.Base(filePath), size
				log.Printf("[网络下载] 兜底选用音源: source=%s size=%d url=%s", cand.Source, size, cand.URL)
				break
			}
			lastErr = err
			log.Printf("[网络下载] 兜底下载失败: source=%s url=%s err=%v", cand.Source, cand.URL, err)
		}
	}

	if result.FilePath == "" {
		if lastErr != nil {
			return result, fmt.Errorf("该歌曲暂无可用音源（可能为 VIP 或版权受限）: %v", lastErr)
		}
		return result, fmt.Errorf("该歌曲暂无可用音源（可能为 VIP 或版权受限）")
	}

	// 补全默认封面/歌词地址并尽力下载，保存文件名与音频同名，便于本地列表自动匹配
	if picURL == "" && src == "netease" {
		picURL = fmt.Sprintf("https://api.injahow.cn/meting/?server=netease&type=pic&id=%d", songID)
	}
	if lrcURL == "" && src == "netease" {
		lrcURL = fmt.Sprintf("https://api.injahow.cn/meting/?server=netease&type=lrc&id=%d", songID)
	}
	result.HasCover = saveOnlineCover(picURL, baseName)
	result.HasLyric = saveOnlineLyric(lrcURL, baseName)

	log.Printf("[网络下载] 完成: %s (%d bytes, 封面=%v, 歌词=%v)", result.FilePath, result.Size, result.HasCover, result.HasLyric)
	return result, nil
}

type onlineResolveItem struct {
	URL     string `json:"url"`
	Pic     string `json:"pic"`
	Lrc     string `json:"lrc"`
	Bitrate int    `json:"-"` // 音质提示（kbps），仅 gdstudio 返回
}

// audioCandidate 一个候选下载地址
type audioCandidate struct {
	URL         string
	Source      string
	BitrateHint int // kbps，0 表示未知
	Order       int // 同分时的来源优先级
}

// probedAudioCandidate 探测后的候选地址
type probedAudioCandidate struct {
	audioCandidate
	FinalURL    string // 跟随重定向后的最终地址
	Size        int64  // 文件总大小（字节，未知为 0）
	Lossless    bool   // 是否无损格式
	ContentType string
}

// fetchMetingItem 通过 meting 接口解析歌曲的音频/封面/歌词地址
func fetchMetingItem(songID int64) (onlineResolveItem, bool) {
	endpoint := fmt.Sprintf("https://api.injahow.cn/meting/?type=song&id=%d&raw=1", songID)
	body, err := onlineGetBytes(endpoint, onlineResolveHTTPClient, 1<<20)
	if err != nil {
		log.Printf("[网络解析] meting 失败: id=%d err=%v", songID, err)
		return onlineResolveItem{}, false
	}

	var list []onlineResolveItem
	if err := json.Unmarshal(body, &list); err == nil {
		for _, it := range list {
			if it.URL != "" {
				return it, true
			}
		}
	}
	var single onlineResolveItem
	if err := json.Unmarshal(body, &single); err == nil && single.URL != "" {
		return single, true
	}
	return onlineResolveItem{}, false
}

// fetchGdstudioItems 并发请求 gdstudio 的多档音质（无损/高品/标准），收集多个候选地址
func fetchGdstudioItems(songID int64) []onlineResolveItem {
	gdstudioBackoffMu.Lock()
	backoff := time.Now().Before(gdstudioBackoffUntil)
	gdstudioBackoffMu.Unlock()
	if backoff {
		return nil
	}

	brs := []int{999, 320, 128}
	type result struct {
		idx  int
		item onlineResolveItem
	}
	ch := make(chan result, len(brs))
	var wg sync.WaitGroup
	for i, br := range brs {
		wg.Add(1)
		go func(idx, br int) {
			defer wg.Done()
			if item, ok := fetchGdstudioItem(songID, br); ok {
				ch <- result{idx: idx, item: item}
			}
		}(i, br)
	}
	wg.Wait()
	close(ch)

	results := make([]result, 0, len(brs))
	for r := range ch {
		results = append(results, r)
	}
	if len(results) == 0 {
		// 全部档位失败：进入退避期，后续下载直接跳过该备用源
		gdstudioBackoffMu.Lock()
		gdstudioBackoffUntil = time.Now().Add(5 * time.Minute)
		gdstudioBackoffMu.Unlock()
		return nil
	}
	gdstudioBackoffMu.Lock()
	gdstudioBackoffUntil = time.Time{}
	gdstudioBackoffMu.Unlock()

	sort.Slice(results, func(i, j int) bool { return results[i].idx < results[j].idx })

	items := make([]onlineResolveItem, 0, len(results))
	for _, r := range results {
		items = append(items, r.item)
	}
	return items
}

// fetchGdstudioItem 按指定音质请求 gdstudio 解析接口
func fetchGdstudioItem(songID int64, br int) (onlineResolveItem, bool) {
	endpoint := fmt.Sprintf("https://music-api.gdstudio.xyz/api.php?types=url&id=%d&source=netease&br=%d", songID, br)
	body, err := onlineGetBytes(endpoint, onlineGdstudioHTTPClient, 1<<20)
	if err != nil {
		return onlineResolveItem{}, false
	}
	var raw struct {
		URL   string          `json:"url"`
		Pic   string          `json:"pic"`
		Lrc   string          `json:"lrc"`
		Lyric string          `json:"lyric"`
		Br    json.RawMessage `json:"br"`
	}
	if err := json.Unmarshal(body, &raw); err != nil || raw.URL == "" {
		return onlineResolveItem{}, false
	}
	hint := br
	if v := parseJSONNumberInt(raw.Br); v > 0 {
		hint = v
		if hint > 1000 { // 响应可能是 320000 形式，统一为 kbps
			hint = hint / 1000
		}
	}
	lrc := raw.Lrc
	if lrc == "" {
		lrc = raw.Lyric
	}
	return onlineResolveItem{URL: raw.URL, Pic: raw.Pic, Lrc: lrc, Bitrate: hint}, true
}

// collectOnlineAudioCandidates 并发解析并汇总所有候选下载地址，同时取出封面/歌词地址
func collectOnlineAudioCandidates(songID int64, source string) ([]audioCandidate, string, string) {
	var (
		mu         sync.Mutex
		metingItem onlineResolveItem
		metingOK   bool
		gdItems    []onlineResolveItem
		wg         sync.WaitGroup
	)

	wg.Add(2)
	go func() {
		defer wg.Done()
		item, ok := fetchMetingItem(songID)
		mu.Lock()
		metingItem, metingOK = item, ok
		mu.Unlock()
	}()
	go func() {
		defer wg.Done()
		items := fetchGdstudioItems(songID)
		mu.Lock()
		gdItems = items
		mu.Unlock()
	}()
	wg.Wait()

	var candidates []audioCandidate
	var picURL, lrcURL string
	if metingOK {
		picURL, lrcURL = metingItem.Pic, metingItem.Lrc
		if metingItem.URL != "" {
			candidates = append(candidates, audioCandidate{URL: metingItem.URL, Source: "meting", Order: 0})
		}
	}
	for i, gd := range gdItems {
		if picURL == "" && gd.Pic != "" {
			picURL = gd.Pic
		}
		if lrcURL == "" && gd.Lrc != "" {
			lrcURL = gd.Lrc
		}
		if gd.URL == "" {
			continue
		}
		candidates = append(candidates, audioCandidate{
			URL:         gd.URL,
			Source:      fmt.Sprintf("gdstudio-%dk", gd.Bitrate),
			BitrateHint: gd.Bitrate,
			Order:       10 + i,
		})
	}
	if source == "netease" {
		candidates = append(candidates, audioCandidate{
			URL:         fmt.Sprintf("https://music.163.com/song/media/outer/url?id=%d.mp3", songID),
			Source:      "netease-outer",
			BitrateHint: 128,
			Order:       100,
		})
	}
	return dedupeAudioCandidates(candidates), picURL, lrcURL
}

// dedupeAudioCandidates 按 URL 去重，同一地址保留更高的音质提示和更靠前的来源优先级
func dedupeAudioCandidates(in []audioCandidate) []audioCandidate {
	seen := make(map[string]int, len(in))
	out := make([]audioCandidate, 0, len(in))
	for _, c := range in {
		c.URL = strings.TrimSpace(c.URL)
		if c.URL == "" {
			continue
		}
		if idx, ok := seen[c.URL]; ok {
			if c.BitrateHint > out[idx].BitrateHint {
				out[idx].BitrateHint = c.BitrateHint
			}
			continue
		}
		seen[c.URL] = len(out)
		out = append(out, c)
	}
	return out
}

// probeOnlineAudioCandidates 并发探测候选地址是否可用及文件大小
func probeOnlineAudioCandidates(candidates []audioCandidate) []probedAudioCandidate {
	if len(candidates) == 0 {
		return nil
	}
	var (
		mu  sync.Mutex
		wg  sync.WaitGroup
		out []probedAudioCandidate
	)
	for _, c := range candidates {
		wg.Add(1)
		go func(c audioCandidate) {
			defer wg.Done()
			if p, ok := probeOnlineAudioCandidate(c); ok {
				mu.Lock()
				out = append(out, p)
				mu.Unlock()
			}
		}(c)
	}
	wg.Wait()
	return out
}

// probeOnlineAudioCandidate 用 Range: bytes=0-0 探测：206/200 且返回音频类型即视为可用
func probeOnlineAudioCandidate(c audioCandidate) (probedAudioCandidate, bool) {
	req, err := http.NewRequest(http.MethodGet, c.URL, nil)
	if err != nil {
		return probedAudioCandidate{}, false
	}
	req.Header.Set("User-Agent", onlineUserAgent)
	req.Header.Set("Referer", "https://music.163.com/")
	req.Header.Set("Range", "bytes=0-0")

	resp, err := onlineProbeHTTPClient.Do(req)
	if err != nil {
		log.Printf("[网络探测] 不可用: source=%s err=%v", c.Source, err)
		return probedAudioCandidate{}, false
	}
	defer resp.Body.Close()
	_, _ = io.CopyN(io.Discard, resp.Body, 1)

	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
		log.Printf("[网络探测] 不可用: source=%s status=%d", c.Source, resp.StatusCode)
		return probedAudioCandidate{}, false
	}
	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	if strings.Contains(ct, "text/") || strings.Contains(ct, "json") || strings.Contains(ct, "xml") {
		log.Printf("[网络探测] 不可用: source=%s content-type=%s", c.Source, ct)
		return probedAudioCandidate{}, false
	}

	finalURL := c.URL
	finalPath := ""
	if resp.Request != nil && resp.Request.URL != nil {
		finalURL = resp.Request.URL.String()
		finalPath = resp.Request.URL.Path
	}

	var size int64
	if resp.StatusCode == http.StatusPartialContent {
		// 206: Content-Range 形如 bytes 0-0/720813
		size = parseContentRangeTotal(resp.Header.Get("Content-Range"))
	} else if resp.ContentLength > 0 {
		// 200: 服务器忽略了 Range，Content-Length 即完整大小
		size = resp.ContentLength
	}
	if size > 0 && size < 4096 {
		log.Printf("[网络探测] 不可用: source=%s 文件过小 size=%d", c.Source, size)
		return probedAudioCandidate{}, false
	}

	p := probedAudioCandidate{
		audioCandidate: c,
		FinalURL:       finalURL,
		Size:           size,
		Lossless:       isLosslessProbed(finalPath, ct, c.BitrateHint),
		ContentType:    ct,
	}
	log.Printf("[网络探测] 可用: source=%s 大小=%d 无损=%v type=%s", p.Source, p.Size, p.Lossless, p.ContentType)
	return p, true
}

// sortProbedCandidates 按无损优先 -> 文件最大(码率最高) -> 码率提示 -> 来源优先级排序
func sortProbedCandidates(list []probedAudioCandidate) {
	sort.SliceStable(list, func(i, j int) bool {
		a, b := list[i], list[j]
		if a.Lossless != b.Lossless {
			return a.Lossless
		}
		if a.Size != b.Size {
			return a.Size > b.Size
		}
		if a.BitrateHint != b.BitrateHint {
			return a.BitrateHint > b.BitrateHint
		}
		return a.Order < b.Order
	})
}

func isLosslessProbed(finalPath, contentType string, bitrateHint int) bool {
	ct := strings.ToLower(contentType)
	if strings.Contains(ct, "flac") || strings.Contains(ct, "wav") || strings.Contains(ct, "ape") || strings.Contains(ct, "alac") {
		return true
	}
	ext := strings.ToLower(filepath.Ext(finalPath))
	switch ext {
	case ".flac", ".wav", ".ape", ".aiff", ".aif", ".alac":
		return true
	case ".mp3", ".m4a", ".aac", ".ogg", ".wma":
		return false
	}
	// 地址没有扩展名时参考音质提示（gdstudio 740/999 为高品质/无损）
	return bitrateHint >= 740
}

func parseContentRangeTotal(v string) int64 {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0
	}
	idx := strings.LastIndex(v, "/")
	if idx < 0 || idx+1 >= len(v) {
		return 0
	}
	s := strings.TrimSpace(v[idx+1:])
	if s == "" || s == "*" {
		return 0
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0
	}
	return n
}

func parseJSONNumberInt(raw json.RawMessage) int {
	if len(raw) == 0 {
		return 0
	}
	s := strings.Trim(strings.TrimSpace(string(raw)), "\"")
	if s == "" || s == "null" {
		return 0
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0
	}
	return int(v)
}

func onlineGetBytes(rawURL string, client *http.Client, limit int64) ([]byte, error) {
	if strings.TrimSpace(rawURL) == "" {
		return nil, fmt.Errorf("空地址")
	}
	req, err := http.NewRequest(http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", onlineUserAgent)
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, limit))
}

// downloadAudioToFile 下载音频到临时文件，校验成功后改名为正式文件
func downloadAudioToFile(rawURL, dir, baseName string) (string, int64, error) {
	if strings.TrimSpace(rawURL) == "" {
		return "", 0, fmt.Errorf("空音源地址")
	}
	req, err := http.NewRequest(http.MethodGet, rawURL, nil)
	if err != nil {
		return "", 0, err
	}
	req.Header.Set("User-Agent", onlineUserAgent)
	req.Header.Set("Referer", "https://music.163.com/")

	resp, err := onlineFileHTTPClient.Do(req)
	if err != nil {
		return "", 0, fmt.Errorf("请求失败: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", 0, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	// 音源不可用时接口可能返回 200 + 空 HTML 页面，需要识别并拒绝
	if strings.Contains(ct, "text/") || strings.Contains(ct, "json") || strings.Contains(ct, "xml") {
		return "", 0, fmt.Errorf("返回内容不是音频(%s)", ct)
	}

	ext := detectOnlineAudioExt(resp.Request.URL.Path, ct)
	finalPath := filepath.Join(dir, baseName+ext)
	tmpPath := filepath.Join(dir, fmt.Sprintf(".%s.%d.part", baseName, time.Now().UnixNano()))

	out, err := os.Create(tmpPath)
	if err != nil {
		return "", 0, fmt.Errorf("创建文件失败: %v", err)
	}
	written, copyErr := io.Copy(out, resp.Body)
	closeErr := out.Close()
	if copyErr != nil {
		_ = os.Remove(tmpPath)
		return "", 0, fmt.Errorf("写入文件失败: %v", copyErr)
	}
	if closeErr != nil {
		_ = os.Remove(tmpPath)
		return "", 0, fmt.Errorf("保存文件失败: %v", closeErr)
	}
	if written < 4096 {
		_ = os.Remove(tmpPath)
		return "", 0, fmt.Errorf("音频数据为空或过小(%d 字节)", written)
	}

	// Windows 下目标文件已存在时 Rename 会失败，先删除旧文件
	_ = os.Remove(finalPath)
	if err := os.Rename(tmpPath, finalPath); err != nil {
		_ = os.Remove(tmpPath)
		return "", 0, fmt.Errorf("保存文件失败: %v", err)
	}
	return finalPath, written, nil
}

func detectOnlineAudioExt(urlPath, contentType string) string {
	ext := strings.ToLower(filepath.Ext(urlPath))
	switch ext {
	case ".mp3", ".flac", ".m4a", ".aac", ".ogg", ".wav", ".ape", ".wma":
		return ext
	}
	switch {
	case strings.Contains(contentType, "flac"):
		return ".flac"
	case strings.Contains(contentType, "wav"):
		return ".wav"
	case strings.Contains(contentType, "ogg"):
		return ".ogg"
	case strings.Contains(contentType, "mp4"), strings.Contains(contentType, "m4a"):
		return ".m4a"
	case strings.Contains(contentType, "aac"):
		return ".aac"
	default:
		return ".mp3"
	}
}

// saveOnlineCover 下载封面并保存到应用封面目录（与音频同名，便于本地列表匹配）
func saveOnlineCover(rawURL, baseName string) bool {
	if strings.TrimSpace(rawURL) == "" {
		return false
	}
	data, err := onlineGetBytes(rawURL, onlineAPIHTTPClient, 10<<20)
	if err != nil || len(data) < 512 {
		return false
	}
	ct := strings.ToLower(http.DetectContentType(data))
	if !strings.HasPrefix(ct, "image/") {
		return false
	}
	ext := ".jpg"
	switch {
	case strings.Contains(ct, "png"):
		ext = ".png"
	case strings.Contains(ct, "webp"):
		ext = ".webp"
	case strings.Contains(ct, "gif"):
		ext = ".gif"
	case strings.Contains(ct, "bmp"):
		ext = ".bmp"
	}
	coverDir := filepath.Join(getDataDir(), "cover")
	if err := os.MkdirAll(coverDir, 0o755); err != nil {
		return false
	}
	if err := os.WriteFile(filepath.Join(coverDir, baseName+ext), data, 0o644); err != nil {
		log.Printf("[网络下载] 保存封面失败: %v", err)
		return false
	}
	invalidateCoverIndex()
	return true
}

// saveOnlineLyric 下载歌词并保存到应用歌词目录（与音频同名，本地播放时直接读取）
func saveOnlineLyric(rawURL, baseName string) bool {
	if strings.TrimSpace(rawURL) == "" {
		return false
	}
	data, err := onlineGetBytes(rawURL, onlineAPIHTTPClient, 2<<20)
	if err != nil {
		return false
	}
	text := strings.TrimSpace(string(data))
	if text == "" {
		return false
	}
	// 排除接口错误时返回的 JSON / HTML
	if strings.HasPrefix(text, "{") || strings.HasPrefix(text, "<") || strings.HasPrefix(text, "Error") {
		return false
	}
	lyricDir := filepath.Join(getDataDir(), "lyrics")
	if err := os.MkdirAll(lyricDir, 0o755); err != nil {
		return false
	}
	if err := os.WriteFile(filepath.Join(lyricDir, baseName+".lrc"), data, 0o644); err != nil {
		log.Printf("[网络下载] 保存歌词失败: %v", err)
		return false
	}
	return true
}

// buildOnlineBaseName 生成安全的文件名（不含扩展名）：歌手 - 歌名
func buildOnlineBaseName(artist, name string, songID int64) string {
	artist = strings.TrimSpace(artist)
	name = strings.TrimSpace(name)
	var raw string
	switch {
	case artist != "" && name != "":
		raw = artist + " - " + name
	case name != "":
		raw = name
	case artist != "":
		raw = artist
	default:
		raw = fmt.Sprintf("网络歌曲_%d", songID)
	}

	replacer := strings.NewReplacer(
		"\\", "_", "/", "_", ":", "_", "*", "_", "?", "", "\"", "", "<", "", ">", "", "|", "_",
		"\r", " ", "\n", " ", "\t", " ",
	)
	raw = replacer.Replace(raw)
	raw = strings.Join(strings.Fields(raw), " ")
	raw = strings.TrimRight(raw, ". ")

	runes := []rune(raw)
	if len(runes) > 80 {
		raw = strings.TrimSpace(string(runes[:80]))
	}
	if raw == "" {
		raw = fmt.Sprintf("网络歌曲_%d", songID)
	}
	return raw
}
