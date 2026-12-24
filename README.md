# 我的音乐盒

仓库提供两个桌面版本。Windows 本地构建默认生成 **Rust + GPUI Kit** 版，原有 [Wails](https://wails.io/)（Go + Vue.js）版保留独立构建入口。

## Rust + GPUI 版（Windows）

安装稳定版 Rust（MSVC 工具链）、Visual Studio C++ 生成工具和 Windows SDK。部署脚本使用 PowerShell 7。

```powershell
cargo run --locked
cargo run --locked -- "D:\Music"     # 也可在启动时指定曲库
cargo test --locked
cargo test --locked -- --include-ignored  # 另测 FFmpeg 和联网搜索
pwsh -NoProfile -ExecutionPolicy Bypass -File scripts/build-local.ps1
```

- 本地产物为 `build\bin\我的音乐盒-GPUI.exe`。默认部署到环境变量 `app_output_dir` 指定的目录，未设置时使用 `D:\app_mgr\my`。可传 `-NoDeploy`、`-DeployDir` 或 `-DryRun`。
- 首次启动选择音乐目录，扫描当前层的歌曲。支持列表搜索、顺序播放、单曲循环和随机播放。按空格播放或暂停，左右键跳转 10 秒，M 键静音。可拖动进度条和音量条，点击带时间戳的歌词定位。
- 原生解码常见的 MP3、FLAC、WAV、M4A、AAC、Ogg Vorbis 等音频。WMA、APE 等无法直接解码的文件需要 PATH 中的 `ffmpeg.exe`，会先转成临时 WAV，首次播放需等待转换完成。
- 封面放在曲库的 `cover` 目录，歌词放在 `lyrics` 目录或与音频同目录。支持内嵌封面、歌词和 GBK/UTF-8/UTF-16（带 BOM）歌词文件。设置菜单提供七种颜色、背景图、主题导入导出、置顶、小屏和迷你模式。导出时选择父目录，导入时选择导出文件夹中的 `theme.json`。
- **封面首次加载时自动缩小**。宽度超过 512 像素的独立封面会按原比例缩至宽 512 像素，校验后原位替换，不保留大图备份。小图、背景图和音频文件保持原样。内嵌封面和只读文件仅缩小显示副本。动态 WebP 和 APNG 使用 FFmpeg 缩放，处理失败保留原图。
- **联网匹配默认关闭**。开启后仅在缺少封面或歌词时，向网易云音乐或 LRCLIB 查询曲名、歌手和时长。播放列表的“搜网络”按钮可单独查询曲目信息，点击结果打开官方页面。音频播放仅使用本地文件。
- 播放进度、目录、音量、模式、窗口及主题保存在 `%LOCALAPPDATA%\my_music\gpui\state.json`。启动时直接进入上次的播放页，播放中关闭会自动续播，暂停后关闭仍保持暂停。旧版未记录暂停状态，首次升级时若有播放进度则自动续播。首次启动读取旧版主题，兼容旧版封面、歌词目录和 `D:\myData\lyrics.db`。旧版 WebView 的 IndexedDB 播放记录不迁移。清空缓存仅处理 GPUI 版的联网封面与歌词，并关闭联网匹配。
- 目录扫描和标签读取在后台进行。曲库标签缓存在同目录的 `metadata.json` 中，按文件路径、大小和修改时间判断是否需要重读。切换歌曲或背景时释放旧图的解码缓存。
- `src/main.rs` 初始化窗口，`src/app.rs` 管理状态、后台任务和播放生命周期。`core` 负责配置、歌词时间轴和 Windows 接口，`services` 负责曲库、音频、FFT 频谱与网络查询，`pages` 和 `ui` 负责页面和共用控件。

---

## Wails 版

下方截图、功能和安装说明对应原有 Wails 版。

![主界面](doc/软件界面-主界面.png)

## 功能特性

### 音乐播放
- 支持 MP3、WAV、FLAC、M4A、OGG、AAC、WMA、APE 等主流音频格式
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
- **网络歌曲搜索与下载**：点击刷新按钮后的“搜网络”按钮，可搜索网络歌曲，每条结果都带下载链接，下载时自动保存封面和歌词到对应目录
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
├── cover/
│   ├── 歌曲1.jpg      (专辑封面)
│   ├── 歌曲2.png      (专辑封面)
│   ├── background.jpg (背景图片，所有歌曲共用)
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

## 技术亮点

- **Wails 框架**：原生桌面体验，Go 后端 + Vue.js 前端
- **本地 HTTP 流**：音频通过本地 HTTP 服务器流式播放，高效利用缓存
- **Web Audio API**：实时音频分析，驱动可视化音浪效果
- **目录预扫描**：启动时一次性读取音乐目录下的音频文件，并预建歌词/封面查找表，文件再多也流畅
- **多源歌词下载**：支持 LRCLIB 和网易云音乐双重来源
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
# 或使用脚本: .\scripts\build-local.ps1 -Wails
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
│   ├── 文件扫描              # 音频文件检索、元数据缓存
│   ├── 歌词下载              # LRCLIB + 网易云
│   ├── 封面获取              # 网易云封面下载
│   └── 主题管理              # 设置持久化
├── db.go                     # SQLite 歌词缓存
├── webview_udf.go            # 共用 WebView2 用户数据目录
├── internal/wcj-go-common/   # 内联通用库（core / utils / whttp）
│   └── whttp/file_server.go  # 本地文件/音频流服务
├── Taskfile.yml              # 构建任务（含 build/Taskfile.yml）
├── frontend/
│   ├── src/
│   │   ├── App.vue           # Vue 主组件
│   │   ├── components/       # MenuPanel / PlaylistPanel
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
