# 我的音乐盒

一款简洁优雅的本地音乐播放器，基于 [Wails](https://wails.io/)（Go + Vue.js）开发的桌面应用。

![主界面](doc/软件界面-主界面.png)

## 功能特性

### 音乐播放
- 支持 MP3、WAV、FLAC、M4A、OGG、AAC、WMA、APE 等主流音频格式
- 支持 MP4、MKV、AVI、MOV、WMV、WebM 等视频格式
- 本地 HTTP 音频流服务，高效稳定
- **自动记忆播放状态**：下次启动自动恢复播放位置、歌曲、音量、播放模式
- 播放完毕自动跳至下一首

### 歌词
- 自动扫描本地歌词文件（与音频文件同名的 `.lrc` 文件，位于 `lyrics` 目录）
- 支持读取音频内嵌歌词（ID3/Vorbis），优先显示内嵌歌词
- 本地未找到时，自动从 [LRCLIB](https://lrclib.net/) 和网易云音乐在线下载
- 支持逐行高亮显示，跟随播放进度滚动
- 下载成功后将歌词保存至本地，无需重复下载

### 封面与背景
- 自动匹配专辑封面（`cover` 目录下与歌曲同名的图片文件）
- 自动匹配背景图片（`cover` 目录下名为 `background` 的图片）
- 支持 JPG、PNG、GIF、WebP、BMP 等格式
- 未找到本地封面时，自动从网易云音乐下载

### 音频可视化
- 实时音频频谱可视化（Web Audio API AnalyserNode）
- 动态音浪条，伴随音乐律动

### 播放列表
- 双栏布局，显示所有歌曲名称和大小
- 内置搜索功能，快速定位歌曲
- 显示歌词标记，标识哪些歌曲已有歌词（内嵌歌词显示"嵌"，本地/下载歌词显示"词"）
- 播放指示器动画，直观显示当前播放

### 多视图模式
- **大屏模式**：完整界面，左侧封面 + 右侧信息面板
- **小屏模式**：紧凑布局，三分之一窗口宽度，适合边工作边听
- **迷你模式**：仅显示当前歌词 + 基本控制，超小窗口

### 快捷操作
- 空格键：播放 / 暂停
- 左右方向键：快退 / 快进 10 秒
- M 键：静音 / 恢复音量
- F11 键：视频全屏
- 进度条支持拖拽定位

### 主题定制
- **7种颜色自定义**：背景色、按钮色、音浪条色、歌词高亮色、歌名色、标题栏歌名色、歌词色
- **自定义背景图片**：支持设置全局背景
- **主题包导出**：可将所有设置和图片导出
- 所有颜色设置自动保存到本地

### 数据持久化
- 音乐文件夹路径
- 所有颜色设置
- 音量（默认100%）
- 播放模式（顺序/单曲循环/随机）
- 播放状态（当前歌曲、播放位置）
- 背景图片、封面图片
- 窗口位置和尺寸

## 目录结构要求

```
音乐文件夹/
├── 歌曲1.mp3
├── 歌曲2.flac
├── 歌曲1.mp4          (视频文件，自动识别)
├── cover/
│   ├── 歌曲1.jpg      (专辑封面)
│   ├── 歌曲2.png      (专辑封面)
│   ├── background.jpg (背景图片，所有歌曲共用)
│   └── 视频1_thumb.jpg (视频缩略图，自动生成)
└── lyrics/
    ├── 歌曲1.lrc      (歌词文件)
    └── 歌曲2.lrc      (歌词文件)
```

> 封面和歌词文件与歌曲同名即可自动匹配，可选放置。背景图片命名为 `background` 即可。

## 快捷键

| 快捷键 | 功能 |
|--------|------|
| `Space` | 播放 / 暂停 |
| `←` | 快退 10 秒 |
| `→` | 快进 10 秒 |
| `M` | 静音 / 恢复（100%） |
| `F11` | 视频全屏 |

## 技术亮点

- **Wails 框架**：原生桌面体验，Go 后端 + Vue.js 前端
- **本地 HTTP 流**：音频通过本地 HTTP 服务器流式播放，高效利用缓存
- **Web Audio API**：实时音频分析，驱动可视化音浪效果
- **目录预扫描**：启动时一次性读取音乐目录下的媒体文件，并预建歌词/封面查找表，文件再多也流畅
- **多源歌词下载**：支持 LRCLIB 和网易云音乐双重来源
- **FFmpeg 集成**：自动提取视频缩略图
- **持久化分层**：IndexedDB 存播放状态/音量/窗口状态，主题设置由 Go 侧 `settings.json` 保存，歌词另存 SQLite 缓存
- **主题系统**：支持主题包导入导出，方便分享和备份个性化设置
- **本地文件服务安全**：系统分配动态端口 + 每次启动随机路径令牌 + 目录白名单，仅允许读取音乐目录与应用数据目录

## 安装使用

### 预构建版本

**下载地址：**
- GitHub: https://github.com/wyzzgzhdcxy/my_music/releases
- Gitee: https://gitee.com/wangchaojun100/my_music/releases

下载 `my_music.exe` 双击运行即可。

### 从源码构建

**环境要求**

| 工具 | 版本 |
|------|------|
| Go | 1.27+（go.mod 为 1.27.1） |
| Node.js | 20+ |
| Wails CLI | v3.1.0（`wails3`） |

```bash
# 克隆项目
git clone git@github.com:wyzzgzhdcxy/my_music.git
cd my_music

# 安装 Wails CLI v3（如未安装）
go install github.com/wailsapp/wails/v3/cmd/wails3@v3.1.0

# 安装依赖
go mod download
cd frontend && npm install && cd ..

# 开发模式运行
wails3 dev

# 构建发布版本（会自动生成 TS 绑定并构建前端）
wails3 build
# 或使用脚本: .\scripts\build-local.ps1
# 部署目录由环境变量 app_output_dir 决定（优先级 -DeployDir > 环境变量 > 兜底），
# 用 -DeployDir <目录> 覆盖，-NoDeploy 跳过部署
```

构建产物位于 `build/bin/我的音乐盒.exe`。

### 发布版本

本地打 tag 并推送后会触发 GitHub Actions 自动构建 Windows 包并发布 Release：

```powershell
.\scripts\release.ps1              # 交互输入版本号
.\scripts\release.ps1 -Version 1.2.3
```

## 项目结构

```
my_music/
├── main.go                   # Wails 应用入口、单例检测
├── app.go                    # Go 后端逻辑
│   ├── 文件扫描              # 音乐/视频文件检索、元数据缓存
│   ├── 歌词下载              # LRCLIB + 网易云
│   ├── 封面获取              # 网易云封面下载
│   ├── 视频缩略图            # FFmpeg 生成
│   └── 主题管理              # 设置持久化
├── db.go                     # SQLite 歌词缓存
├── webview_udf.go            # 共用 WebView2 用户数据目录
├── internal/wcj-go-common/   # 内联通用库（core / utils / whttp）
│   └── whttp/file_server.go  # 本地文件/音频流服务
├── Taskfile.yml              # 构建任务（含 build/Taskfile.yml）
├── frontend/
│   ├── src/
│   │   ├── App.vue           # Vue 主组件
│   │   ├── components/       # MenuPanel / PlaylistPanel / VideoPlayer
│   │   └── composables/      # useAudio / usePlaylist / useVisualizer / useTheme / useStorage
│   ├── bindings/             # wails3 generate bindings 自动生成（TS）
│   └── dist/                 # 前端构建产物（go:embed）
├── scripts/                  # 本地构建与发布脚本
├── doc/                      # 文档图片
└── build/                    # 构建资源（图标、info、Taskfile）
```

## 界面预览

### 主界面
![主界面](doc/软件界面-主界面.png)

### 菜单栏
![菜单栏](doc/软件界面-菜单栏.png)

### 播放列表
![播放列表](doc/软件界面-播放列表.png)

## 开源协议

MIT License
