<script lang="ts" setup>
import { ref, onMounted, onUnmounted, computed, watch, nextTick } from 'vue'
import { App } from '../bindings/my_music'
import { Window } from '@wailsio/runtime'
import PlaylistPanel from './components/PlaylistPanel.vue'
import MenuPanel from './components/MenuPanel.vue'
import VideoPlayer from './components/VideoPlayer.vue'
import { useTheme } from './composables/useTheme'
import { useVisualizer } from './composables/useVisualizer'
import { usePlaylist, type MediaFile } from './composables/usePlaylist'
import { useAudio } from './composables/useAudio'
import {
  getAlwaysOnTop, setAlwaysOnTopState,
  getMusicDir, setMusicDir,
  getPlayState, setPlayState,
  getVideoResolutions, setVideoResolution,
  getWindowState, setWindowState
} from './composables/useStorage'

// ============== Composables ==============
const theme = useTheme()
const visualizer = useVisualizer()
const playlistState = usePlaylist()

// ============== Audio Player ==============
const audioPlayer = useAudio({
  onEnded: () => {
    handleTrackEnded()
  },
  onPlay: () => {
    visualizer.startVisualizer()
    saveCurrentPlayState()
  },
  onPause: () => {
    visualizer.stopVisualizer()
    saveCurrentPlayState()
  },
  onError: (msg) => {
    showToastMsg('音频加载失败，请尝试播放其他歌曲', 'error')
  },
  onLoadedMetadata: () => {
    const track = playlistState.playlist.value[playlistState.currentIndex.value]
    if (track && !track.isVideo) {
      loadLyric(track.lyricPath || '', track.artist || '', track.title || '', track.path, audioPlayer.duration.value)
    }
  },
  onTimeUpdate: () => {
    maybeSavePlayState()
  }
})

// ============== UI State ==============
const showPlaylist = ref(false)
const showVolume = ref(false)
const showMenu = ref(false)
const showSetupPrompt = ref(false)

// Toast
const toastMessage = ref('')
const toastType = ref<'success' | 'error'>('success')
const showToast = ref(false)
let toastTimer: ReturnType<typeof setTimeout> | null = null

function showToastMsg(msg: string, type: 'success' | 'error' = 'success') {
  if (toastTimer !== null) {
    clearTimeout(toastTimer)
  }
  toastMessage.value = msg
  toastType.value = type
  showToast.value = true
  toastTimer = setTimeout(() => {
    showToast.value = false
  }, 3000)
}

// Lyric
const lyricLines = ref<{ time: number; text: string }[]>([])
const embeddedLyricPaths = ref(new Set<string>())

// Current lyric index (binary search)
const currentLyricIndex = computed(() => {
  if (lyricLines.value.length === 0) return -1
  const t = audioPlayer.currentTime.value
  let lo = 0, hi = lyricLines.value.length - 1, idx = -1
  while (lo <= hi) {
    const mid = (lo + hi) >> 1
    if (lyricLines.value[mid].time <= t) {
      idx = mid
      lo = mid + 1
    } else {
      hi = mid - 1
    }
  }
  return idx
})

// Progress through current lyric line (0-100)
const currentLyricProgress = computed(() => {
  const idx = currentLyricIndex.value
  const lines = lyricLines.value
  if (idx < 0 || lines.length === 0) return 0
  const t = audioPlayer.currentTime.value
  const currentTime = lines[idx].time
  const nextTime = idx + 1 < lines.length ? lines[idx + 1].time : currentTime + 5
  const duration = nextTime - currentTime
  if (duration <= 0) return 100
  return Math.min(100, ((t - currentTime) / duration) * 100)
})

// Display 9 lyric lines centered at current
const lyricDisplayLines = computed(() => {
  const idx = currentLyricIndex.value
  const lines = lyricLines.value
  const progress = currentLyricProgress.value
  if (lines.length === 0) {
    return Array.from({ length: 9 }, () => ({ text: '', active: false, progress: 0 }))
  }
  const result = []
  for (let i = -4; i <= 4; i++) {
    const lineIdx = idx + i
    if (lineIdx >= 0 && lineIdx < lines.length) {
      result.push({ text: lines[lineIdx].text, active: i === 0, progress: i === 0 ? progress : 0 })
    } else {
      result.push({ text: '', active: false, progress: 0 })
    }
  }
  return result
})

// Cover and background
const coverUrl = ref('')
const backgroundUrl = ref('')

// whttp server address for file serving
const whttpAddr = ref('')

// Icon
const iconUrl = '/icon.png'

// Audio extension regex
const audioExtRegex = /\.[^.]+$/

// Music directory
const musicDir = ref('')

// Video
const isVideoMode = ref(false)
const isVideoFullscreen = ref(false)
const videoPlayerRef = ref<InstanceType<typeof VideoPlayer> | null>(null)

// Window state
const isSmallScreen = ref(false)
const isMiniMode = ref(false)
const alwaysOnTop = ref(false)
const isMinimized = ref(false)
const wasVideoPlaying = ref(false)
const isMaximized = ref(false)
const miniModeRestorePos = ref({ x: 0, y: 0 })
const miniModeRestoreSize = ref({ width: 924, height: 568 })
const miniModeRestoreAlwaysOnTop = ref(false)
const smallScreenRestoreSize = ref({ width: 924, height: 568 })

// Window size constants
const FULL_WIDTH = 924
const FULL_HEIGHT = 568
const SMALL_WIDTH = 300

// Computed
const trackTitle = computed(() => {
  const t = playlistState.currentTrack.value.name
  return t.replace(audioExtRegex, '')
})

const titlebarTitle = computed(() => {
  const mode = isVideoMode.value ? '视频' : '音乐'
  return trackTitle.value === '未选择' ? '我的音乐盒' : `${mode} - ${trackTitle.value}`
})

// 当前视频的缩略图URL
const videoThumbnailUrl = computed(() => {
  const track = playlistState.currentTrack.value
  if (!track?.thumbnailPath || !whttpAddr.value) return ''
  return `${whttpAddr.value}/file?path=${encodeURIComponent(track.thumbnailPath)}`
})

const volumeIcon = computed(() => {
  if (audioPlayer.volume.value === 0) return 'vol-mute'
  if (audioPlayer.volume.value < 50) return 'vol-low'
  return 'vol-high'
})

// 进度百分比：duration 为 0 时给 0，避免算出 NaN% 的无效样式。
const progressPercent = computed(() => {
  const d = audioPlayer.duration.value
  return d > 0 ? Math.min(100, audioPlayer.currentTime.value / d * 100) : 0
})

// ============== Window Controls ==============
function toggleMenu() {
  showMenu.value = !showMenu.value
}

async function toggleSmallScreen() {
  isSmallScreen.value = !isSmallScreen.value

  const pos = await Window.Position()
  const size = await Window.Size()

  if (isSmallScreen.value) {
    // 进入小屏模式，保存当前窗口尺寸
    smallScreenRestoreSize.value = { width: size.width, height: size.height }
    Window.SetMinSize(SMALL_WIDTH, FULL_HEIGHT)
    Window.SetMaxSize(SMALL_WIDTH, FULL_HEIGHT)
    Window.SetSize(SMALL_WIDTH, FULL_HEIGHT)
    Window.SetPosition(pos.x + size.width - SMALL_WIDTH, pos.y)
  } else {
    // 退出小屏模式，恢复之前的大小和位置
    Window.SetMinSize(0, 0)
    Window.SetMaxSize(0, 0)
    Window.SetSize(smallScreenRestoreSize.value.width, smallScreenRestoreSize.value.height)
    Window.SetPosition(pos.x + SMALL_WIDTH - smallScreenRestoreSize.value.width, pos.y)
    // 视频模式下不限制最小尺寸，允许用户自由缩放窗口
    if (!isVideoMode.value) {
      Window.SetMinSize(FULL_WIDTH, FULL_HEIGHT)
    }
  }
}

async function toggleMiniMode() {
  const wasSmallScreen = isSmallScreen.value
  isMiniMode.value = !isMiniMode.value
  if (isMiniMode.value) {
    const pos = await Window.Position()
    const size = await Window.Size()
    const currentWidth = wasSmallScreen ? 300 : 924
    const miniWidth = 300
    const newX = pos.x + currentWidth - miniWidth
    miniModeRestorePos.value = { x: pos.x, y: pos.y }
    miniModeRestoreSize.value = { width: size.width, height: size.height }
    miniModeRestoreAlwaysOnTop.value = alwaysOnTop.value
    Window.SetPosition(newX, pos.y)
    Window.SetSize(miniWidth, 60)
    Window.SetMinSize(miniWidth, 60)
    Window.SetMaxSize(miniWidth, 60)
    alwaysOnTop.value = true
    Window.SetAlwaysOnTop(true)
    setAlwaysOnTopState(true)
  } else {
    const restoreWidth = miniModeRestoreSize.value.width || 924
    const restoreHeight = miniModeRestoreSize.value.height || 568
    Window.SetMinSize(0, 0)
    Window.SetMaxSize(0, 0)
    Window.SetSize(restoreWidth, restoreHeight)
    Window.SetPosition(miniModeRestorePos.value.x, miniModeRestorePos.value.y)
    // 视频模式下不限制最小尺寸，允许用户自由缩放窗口
    if (!isVideoMode.value) {
      Window.SetMinSize(restoreWidth, restoreHeight)
    }
    alwaysOnTop.value = miniModeRestoreAlwaysOnTop.value
    Window.SetAlwaysOnTop(alwaysOnTop.value)
    setAlwaysOnTopState(alwaysOnTop.value)
  }
}

function toggleAlwaysOnTop() {
  alwaysOnTop.value = !alwaysOnTop.value
  Window.SetAlwaysOnTop(alwaysOnTop.value)
  setAlwaysOnTopState(alwaysOnTop.value)
}

function minimize() {
  if (audioPlayer.isPlaying.value) {
    visualizer.stopVisualizer()
  }
  isMinimized.value = true
  Window.Minimise()
}

async function toggleMaximize() {
  isMaximized.value = !isMaximized.value
  Window.ToggleMaximise()
}

// 退出标记：保证清理与退出请求都只做一次，避免重复点击关闭按钮。
let quitting = false
// 持有退出请求的 <img> 引用，防止请求被 GC 提前取消。
let quitBeacon: HTMLImageElement | null = null
// 异步请求序号：快速切歌时丢弃过期响应，避免封面/歌词串到下一首。
let coverRequestId = 0
let lyricRequestId = 0

/**
 * 退出前的前端清理：全部同步完成，且不再发起 Window.* 等运行时调用。
 * 关键是先停掉两个轮询定时器（200ms / 1000ms 各一次 IPC），
 * 否则 WebView2 销毁过程中仍有调用打向正在销毁的窗口，容易造成死锁。
 */
function prepareForQuit() {
  if (quitting) return
  quitting = true

  stopMinimizePolling()
  stopWindowStatePolling()
  if (windowStateSaveTimer) {
    clearTimeout(windowStateSaveTimer)
    windowStateSaveTimer = null
  }
  if (toastTimer !== null) {
    clearTimeout(toastTimer)
    toastTimer = null
  }

  // 必须先保存播放状态再清音频：pauseAndClear() 会把 audio.src 置空、
  // currentTime 归零，顺序反了退出后恢复播放就会从头开始。
  void saveCurrentPlayState().catch(() => {})

  visualizer.stopVisualizer()
  visualizer.cleanup()
  audioPlayer.pauseAndClear()
  audioPlayer.cleanup()

  window.removeEventListener('keydown', handleKeydown)
  window.removeEventListener('focus', handleWindowFocus)
  window.removeEventListener('beforeunload', handleBeforeUnload)
  window.removeEventListener('wheel', handleWheel)
  // 不再 setTimeout 关闭 IndexedDB：进程会在百毫秒内结束，
  // 由 WebView2 进程退出时自动释放，延后 close 反而会打断异步写入。
}

function closeWindow() {
  if (quitting) return

  // 1. 退出信号走本地 HTTP /quit，而不是 Wails binding。
  //    binding 是 WebView2→Go 的同步 IPC，Go 侧在它的返回路径上销毁
  //    WebView2 就是「自毁」；普通 HTTP 请求没有这个约束，也不会阻塞 UI 线程。
  //    keepalive 保证即便页面随后被卸载，请求仍会送达；不 await。
  // whttpAddr 已含本次启动的随机路径令牌与动态端口，不再硬编码 19891。
  const base = whttpAddr.value
  const quitUrl = `${base}/quit?t=${Date.now()}`
  if (base) {
    try {
      void fetch(quitUrl, { mode: 'no-cors', keepalive: true }).catch(() => {})
    } catch {
      // 忽略
    }
  }
  // 图片通道兜底：WebView2 对 fetch 的 mixed-content / CSP 限制比 <img src>
  // 更严，而 <img src> 已被本项目用于加载封面，是确定可用的通道。
  // 持有引用避免请求被 GC 提前取消；Go 侧 quitOnce 保证重复请求只退出一次。
  if (base) {
    try {
      quitBeacon = new Image()
      quitBeacon.src = quitUrl
    } catch {
      // 忽略
    }
  }

  // 2. 前端清理（停轮询、停音频/可视化、移除监听、保存状态）
  prepareForQuit()

  // 3. 兜底：HTTP 通道异常时改走 binding（Go 侧 fastExitOnce 保证只退出一次）
  setTimeout(() => {
    void App.Quit().catch(() => {})
  }, 150)
}

function onWindowRestore() {
  if (isMinimized.value) {
    isMinimized.value = false
    if (audioPlayer.isPlaying.value) {
      visualizer.startVisualizer()
    }
    if (wasVideoPlaying.value && isVideoMode.value) {
      nextTick(() => {
        videoPlayerRef.value?.play()
      })
      wasVideoPlaying.value = false
    }
  }
}

function handleWindowFocus() {
  onWindowRestore()
}

let minimizeCheckInterval: ReturnType<typeof setInterval> | null = null

function startMinimizePolling() {
  if (minimizeCheckInterval) return
  let inFlight = false
  minimizeCheckInterval = setInterval(async () => {
    // 退出中或上一次 IPC 未返回时不再叠加调用（原实现 200ms 一次且无防重入）
    if (quitting || inFlight) return
    inFlight = true
    try {
      const isMin = await Window.IsMinimised()
      if (isMin && !isMinimized.value) {
        isMinimized.value = true
        wasVideoPlaying.value = isVideoMode.value && audioPlayer.isPlaying.value
        if (audioPlayer.isPlaying.value) {
          visualizer.stopVisualizer()
        }
      } else if (!isMin && isMinimized.value) {
        isMinimized.value = false
        if (audioPlayer.isPlaying.value) {
          visualizer.startVisualizer()
        }
        if (wasVideoPlaying.value && isVideoMode.value) {
          nextTick(() => {
            videoPlayerRef.value?.play()
          })
          wasVideoPlaying.value = false
        }
      }
    } catch {
      // 窗口销毁过程中 IPC 失败属正常，忽略
    } finally {
      inFlight = false
    }
  }, 400)
}

function stopMinimizePolling() {
  if (minimizeCheckInterval) {
    clearInterval(minimizeCheckInterval)
    minimizeCheckInterval = null
  }
}

// ============== Window State Save/Restore ==============
let windowStateSaveTimer: ReturnType<typeof setTimeout> | null = null

async function saveWindowState() {
  if (isMiniMode.value || isSmallScreen.value) return
  if (windowStateSaveTimer) {
    clearTimeout(windowStateSaveTimer)
  }
  windowStateSaveTimer = setTimeout(async () => {
    try {
      const pos = await Window.Position()
      const size = await Window.Size()
      // Only save if window is in a valid position (not off-screen)
      if (pos.x >= 0 && pos.y >= 0) {
        await setWindowState({ x: pos.x, y: pos.y, width: size.width, height: size.height })
      }
    } catch (e) {
      console.error('saveWindowState error:', e)
    }
  }, 500)
}

async function restoreWindowState() {
  try {
    const state = await getWindowState()
    if (state && state.x !== undefined && state.y !== undefined && state.width && state.height) {
      // Validate position is on-screen (positive coordinates)
      // If saved position is off-screen, skip restore to prevent window auto-minimize
      if (state.x >= 0 && state.y >= 0) {
        Window.SetPosition(state.x, state.y)
        Window.SetSize(state.width, state.height)
        // 视频模式下不设置最小尺寸限制，允许自由缩放
        if (!isVideoMode.value) {
          Window.SetMinSize(FULL_WIDTH, FULL_HEIGHT)
        }
      }
    }
  } catch (e) {
    console.error('restoreWindowState error:', e)
  }
}

let windowStateCheckInterval: ReturnType<typeof setInterval> | null = null

function startWindowStatePolling() {
  if (windowStateCheckInterval) return
  let lastX = 0, lastY = 0, lastW = 0, lastH = 0
  let inFlight = false
  windowStateCheckInterval = setInterval(async () => {
    if (quitting || inFlight || isMiniMode.value || isSmallScreen.value) return
    inFlight = true
    try {
      const pos = await Window.Position()
      const size = await Window.Size()
      if (pos.x !== lastX || pos.y !== lastY || size.width !== lastW || size.height !== lastH) {
        lastX = pos.x
        lastY = pos.y
        lastW = size.width
        lastH = size.height
        void saveWindowState().catch(() => {})
      }
    } catch {
      // 窗口销毁过程中 IPC 失败属正常，忽略
    } finally {
      inFlight = false
    }
  }, 2000)
}

function stopWindowStatePolling() {
  if (windowStateCheckInterval) {
    clearInterval(windowStateCheckInterval)
    windowStateCheckInterval = null
  }
}

// ============== Format Time ==============
function formatTime(seconds: number): string {
  const m = Math.floor(seconds / 60)
  const s = Math.floor(seconds % 60)
  return `${m}:${s.toString().padStart(2, '0')}`
}

// ============== Parse LRC Lyric ==============
function parseLyric(lrc: string): { time: number; text: string }[] {
  const lines: { time: number; text: string }[] = []
  const regex = /\[(\d{2}):(\d{2})\.(\d{2,3})\](.*)/g
  let match
  while ((match = regex.exec(lrc)) !== null) {
    const min = parseInt(match[1])
    const sec = parseInt(match[2])
    const ms = match[3].length === 3 ? parseInt(match[3]) : parseInt(match[3]) * 10
    const time = min * 60 + sec + ms / 1000
    const text = match[4].trim()
    if (text) {
      lines.push({ time, text })
    }
  }
  return lines.sort((a, b) => a.time - b.time)
}

// ============== Load Lyric ==============
async function loadLyric(lyricPath: string, artist: string, title: string, musicPath: string, durationVal?: number) {
  const reqId = ++lyricRequestId
  const targetPath = musicPath
  try {
    const result = await App.GetLyric(lyricPath, artist, title, musicPath, durationVal || 0)
    // 已经切歌/退出，丢弃过期响应，否则会显示上一首的歌词
    if (reqId !== lyricRequestId) return
    lyricLines.value = parseLyric(result.content)
    // 只回写到发起请求的那首，避免写错当前索引的曲目
    const current = playlistState.playlist.value[playlistState.currentIndex.value]
    if (!result.lyricPath && result.content && current && current.path === targetPath) {
      embeddedLyricPaths.value.add(current.path)
    }
    if (result.lyricPath && !lyricPath && current && current.path === targetPath) {
      current.lyricPath = result.lyricPath
    }
  } catch (e) {
    if (reqId !== lyricRequestId) return
    lyricLines.value = []
  }
}

// ============== Load Track ==============
function loadTrack(index: number) {
  const track = playlistState.playlist.value[index]
  if (!track || !audioPlayer.streamUrl.value) return

  if (!track.isVideo) {
    audioPlayer.isAudioLoading.value = true
  } else {
    isVideoLoading.value = true
  }

  // Stop other source
  if (track.isVideo) {
    audioPlayer.audio.pause()
    audioPlayer.audio.src = ''
    // 视频使用 /file 接口（/audio 只支持音频格式）
    const videoSrc = `${whttpAddr.value}/file?path=${encodeURIComponent(track.path)}`
    // 计算视频封面缩略图URL
    const thumbUrl = track.thumbnailPath
      ? `${whttpAddr.value}/file?path=${encodeURIComponent(track.thumbnailPath)}`
      : ''
    nextTick(() => {
      videoPlayerRef.value?.loadSrc(videoSrc, thumbUrl)
    })
  } else {
    if (videoPlayerRef.value) {
      videoPlayerRef.value.pause()
    }
    audioPlayer.loadTrack(track.path)
  }

  audioPlayer.currentTime.value = 0
  audioPlayer.duration.value = 0
  lyricLines.value = []

  // Background and cover
  if (track.backgroundPath) {
    backgroundUrl.value = `${whttpAddr.value}/file?path=${encodeURIComponent(track.backgroundPath)}`
  } else {
    backgroundUrl.value = ''
  }

  const reqId = ++coverRequestId
  coverUrl.value = ''
  if (track.coverPath) {
    coverUrl.value = `${whttpAddr.value}/file?path=${encodeURIComponent(track.coverPath)}`
  } else {
    // 从网易云获取封面；用序号丢弃切歌前的过期响应
    void App.GetCover(track.artist || '', track.title || '').then(coverPath => {
      if (reqId !== coverRequestId) return
      coverUrl.value = coverPath
        ? `${whttpAddr.value}/file?path=${encodeURIComponent(coverPath)}`
        : ''
    }).catch(() => {
      if (reqId === coverRequestId) coverUrl.value = ''
    })
  }

  if (audioPlayer.isPlaying.value) {
    if (track.isVideo) {
      pendingVideoPlay.value = true
    } else {
      audioPlayer.play()
    }
  }

  // 预加载下一首歌曲的封面
  preloadNextCover()
}

// 预加载下一首歌曲的封面
function preloadNextCover() {
  const filtered = playlistState.filteredPlaylist.value
  if (filtered.length === 0) return

  const currentIdx = playlistState.currentFilteredIndex.value
  let nextIdx: number

  if (playlistState.playMode.value === 'loop') {
    // 单曲循环时不预加载下一首
    return
  } else if (playlistState.playMode.value === 'random') {
    nextIdx = Math.floor(Math.random() * filtered.length)
  } else {
    nextIdx = (currentIdx + 1) % filtered.length
  }

  const nextTrack = filtered[nextIdx]
  if (!nextTrack) return

  // 如果已经有封面则不需要预加载
  if (nextTrack.coverPath) return

  // 异步预加载封面，不等待结果
  void App.GetCover(nextTrack.artist || '', nextTrack.title || '').then(coverPath => {
    if (coverPath) {
      nextTrack.coverPath = coverPath
    }
  }).catch(() => {})
}

// ============== Playback Controls ==============
function togglePlay() {
  if (!playlistState.currentTrack.value.path) return
  const track = playlistState.playlist.value[playlistState.currentIndex.value]
  if (track?.isVideo) {
    videoPlayerRef.value?.togglePlay()
  } else {
    audioPlayer.togglePlay()
  }
}

function prevTrack() {
  const newIndex = playlistState.prevTrack()
  if (newIndex >= 0) {
    loadTrack(newIndex)
  }
}

function handleTrackEnded() {
  const newIndex = playlistState.nextTrack(playlistState.playlist.value[playlistState.currentIndex.value])
  if (newIndex >= 0) {
    loadTrack(newIndex)
    // 视频模式下等待 canplay 事件后再播放，音频模式下直接播放
    const track = playlistState.playlist.value[playlistState.currentIndex.value]
    if (track?.isVideo) {
      pendingVideoPlay.value = true
    } else {
      audioPlayer.play()
    }
  }
}

function nextTrack() {
  const newIndex = playlistState.nextTrack(playlistState.playlist.value[playlistState.currentIndex.value])
  if (newIndex >= 0) {
    if (playlistState.playMode.value === 'loop') {
      const track = playlistState.playlist.value[playlistState.currentIndex.value]
      if (track?.isVideo) {
        videoPlayerRef.value?.seek(0)
        videoPlayerRef.value?.play()
      } else {
        audioPlayer.seek(0)
        audioPlayer.play()
      }
    } else {
      loadTrack(newIndex)
    }
  }
}

function togglePlayMode() {
  playlistState.togglePlayMode()
}

function selectTrack(index: number) {
  playlistState.selectTrack(index)
  loadTrack(index)
  audioPlayer.isPlaying.value = true
  showPlaylist.value = false
  const track = playlistState.playlist.value[index]
  if (track?.isVideo) {
    videoPlayerRef.value?.play()
  } else {
    audioPlayer.play()
  }
  saveCurrentPlayState()
}

function seekProgress(e: MouseEvent) {
  if (!audioPlayer.duration.value) return
  const bar = (e.currentTarget as HTMLElement)
  const rect = bar.getBoundingClientRect()
  const ratio = Math.max(0, Math.min(1, (e.clientX - rect.left) / rect.width))
  const targetTime = ratio * audioPlayer.duration.value
  audioPlayer.currentTime.value = targetTime
  const currentTrackItem = playlistState.playlist.value[playlistState.currentIndex.value]
  if (currentTrackItem?.isVideo) {
    videoPlayerRef.value?.seek(targetTime)
  } else {
    audioPlayer.seek(targetTime)
  }
}

function toggleVideoFullscreen() {
  isVideoFullscreen.value = !isVideoFullscreen.value
  if (isVideoFullscreen.value) {
    Window.Fullscreen()
  } else {
    Window.UnFullscreen()
  }
}

function changeVolume(e: Event) {
  const input = e.target as HTMLInputElement
  const vol = parseInt(input.value)
  audioPlayer.setVolume(vol)
  videoPlayerRef.value?.setVolume(vol)
}

function togglePlaylist() {
  showPlaylist.value = !showPlaylist.value
}

// Video loading ref
const isVideoLoading = ref(false)
// 视频准备好后自动播放的标记
const pendingVideoPlay = ref(false)

// Video event handlers
function onVideoCanplay() {
  if (pendingVideoPlay.value) {
    pendingVideoPlay.value = false
    videoPlayerRef.value?.play()
  }
}

async function fitWindowToVideo() {
  const videoEl = videoPlayerRef.value?.video
  if (!videoEl || videoEl.videoWidth <= 0 || videoEl.videoHeight <= 0) return
  showMenu.value = false

  const videoW = videoEl.videoWidth
  const videoH = videoEl.videoHeight
  const titlebarH = 30

  // WebView2 无边框窗口存在外框与内容区的偏移，通过当前窗口反算
  const curSize = await Window.Size()
  const insetW = curSize.width - window.innerWidth
  const insetH = curSize.height - window.innerHeight

  // 屏幕限制：不超过屏幕的 90%
  const screenW = window.screen.availWidth
  const screenH = window.screen.availHeight
  const maxW = Math.round(screenW * 0.9)
  const maxH = Math.round(screenH * 0.9)

  let targetW = videoW + insetW
  let targetH = videoH + titlebarH + insetH

  // 如果超过屏幕限制，等比缩放（内容区缩放）
  const contentMaxW = maxW - insetW
  const contentMaxH = maxH - titlebarH - insetH
  if (videoW > contentMaxW || videoH > contentMaxH) {
    const scale = Math.min(contentMaxW / videoW, contentMaxH / videoH)
    targetW = Math.round(videoW * scale) + insetW
    targetH = Math.round(videoH * scale) + titlebarH + insetH
  }

  // 最小窗口尺寸
  targetW = Math.max(targetW, 320)
  targetH = Math.max(targetH, 200)

  const pos = await Window.Position()
  const size = await Window.Size()
  const newX = pos.x + Math.round((size.width - targetW) / 2)
  const newY = pos.y + Math.round((size.height - targetH) / 2)

  Window.SetSize(targetW, targetH)
  Window.SetPosition(Math.max(0, newX), Math.max(0, newY))
}

function onVideoLoadedmetadata(durationVal: number) {
  isVideoLoading.value = false
  audioPlayer.duration.value = durationVal
  // Save video resolution
  if (videoPlayerRef.value?.video) {
    const v = videoPlayerRef.value.video
    if (v.videoWidth > 0 && v.videoHeight > 0) {
      const resolution = `${v.videoWidth}x${v.videoHeight}`
      const currentPath = playlistState.playlist.value[playlistState.currentIndex.value]?.path
      if (currentPath && !playlistState.videoResolutions.value[currentPath]) {
        playlistState.videoResolutions.value[currentPath] = resolution
        setVideoResolution(currentPath, resolution)
      }
    }
  }
}

function onVideoTimeupdate(time: number) {
  audioPlayer.currentTime.value = time
  maybeSavePlayState()
}

function onVideoEnded() {
  handleTrackEnded()
}

function onVideoError(msg: string) {
  isVideoLoading.value = false
  showToastMsg('视频加载失败，请尝试播放其他文件', 'error')
}

function onVideoPlay() {
  audioPlayer.isPlaying.value = true
  saveCurrentPlayState()
}

function onVideoPause() {
  audioPlayer.isPlaying.value = false
  saveCurrentPlayState()
}

// ============== Click Outside ==============
// 只保留 capture 阶段的一次监听：原实现还有一份 click 冒泡监听，
// 逻辑相同却每次点击各做 3 次 querySelector。
function handleClickCapture(e: MouseEvent) {
  const target = e.target as Node
  const menuBtn = (e.target as Element).closest('.menu-btn')
  const menuPanel = document.querySelector('.menu-panel')
  const volumeWrap = document.querySelector('.volume-wrap')
  if (menuPanel?.contains(target) || menuBtn || volumeWrap?.contains(target)) {
    return
  }
  if (showMenu.value || showVolume.value) {
    showMenu.value = false
    showVolume.value = false
  }
}

// ============== Keyboard ==============
function handleKeydown(e: KeyboardEvent) {
  if (e.target instanceof HTMLInputElement || e.target instanceof HTMLTextAreaElement) {
    return
  }
  switch (e.code) {
    case 'Space':
      e.preventDefault()
      togglePlay()
      break
    case 'ArrowLeft':
      e.preventDefault()
      if (isVideoMode.value) {
        const v = videoPlayerRef.value?.video
        if (v) v.currentTime = Math.max(0, v.currentTime - 10)
      } else {
        audioPlayer.seek(Math.max(0, audioPlayer.currentTime.value - 10))
      }
      break
    case 'ArrowRight':
      e.preventDefault()
      if (isVideoMode.value) {
        const v = videoPlayerRef.value?.video
        if (v) v.currentTime = Math.min(audioPlayer.duration.value, v.currentTime + 10)
      } else {
        audioPlayer.seek(Math.min(audioPlayer.duration.value, audioPlayer.currentTime.value + 10))
      }
      break
    case 'KeyM':
      e.preventDefault()
      audioPlayer.toggleMute()
      break
    case 'F11':
      e.preventDefault()
      if (isVideoMode.value) {
        toggleVideoFullscreen()
      }
      break
  }
}

// ============== Mouse Wheel ==============
function handleWheel(e: WheelEvent) {
  // 只在视频模式下处理，且不在输入框上
  if (!isVideoMode.value) return
  if (e.target instanceof HTMLInputElement || e.target instanceof HTMLTextAreaElement) return

  // 防止误触进度条等情况，只在视频区域处理
  const videoContainer = document.querySelector('.video-container')
  if (!videoContainer?.contains(e.target as Node)) return

  // 滚轮向上滚动（deltaY < 0）切换上一首，向下滚动（deltaY > 0）切换下一首
  if (e.deltaY < 0) {
    prevTrack()
  } else {
    nextTrack()
  }
}

// ============== Save/Restore Play State ==============
// 播放中每 5 秒落一次盘。退出走 120ms 硬退出、不等 IndexedDB 写完，
// 这个周期保存是播放位置不回退到上次 play/pause 的唯一保障。
let lastPlayStateSave = 0
function maybeSavePlayState() {
  const now = Date.now()
  if (now - lastPlayStateSave < 5000) return
  lastPlayStateSave = now
  void saveCurrentPlayState().catch(() => {})
}

// 恢复状态用模块内变量传递，不再挂 window 全局回调。
let pendingRestore: (() => void) | null = null

async function saveCurrentPlayState() {
  if (musicDir.value && playlistState.playlist.value.length > 0) {
    await setPlayState({
      musicDir: musicDir.value,
      currentIndex: playlistState.currentIndex.value,
      currentTime: audioPlayer.audio.currentTime,
      isPlaying: audioPlayer.isPlaying.value
    })
  }
}

async function restorePlayState() {
  const state = await getPlayState()
  if (state && state.musicDir && state.currentIndex >= 0) {
    const savedMusicDir = state.musicDir
    const savedIndex = state.currentIndex
    const savedTime = state.currentTime
    const savedIsPlaying = state.isPlaying
    pendingRestore = () => {
      if (musicDir.value === savedMusicDir && playlistState.playlist.value.length > savedIndex) {
        playlistState.currentIndex.value = savedIndex
        loadTrack(savedIndex)
        if (savedIsPlaying) {
          audioPlayer.seek(savedTime)
          audioPlayer.play()
        } else {
          audioPlayer.seek(savedTime)
        }
      }
    }
  }
}

function handleBeforeUnload() {
  // 只做尽力而为的同步保存，不 await、不做定时器，避免阻塞页面卸载。
  void saveCurrentPlayState().catch(() => {})
  theme.flushSettings()
}

// ============== Load Playlist ==============
async function loadPlaylist() {
  const loadStart = Date.now()
  App.LogMessage(`[前端] loadPlaylist 开始`)
  audioPlayer.pauseAndClear()
  audioPlayer.isPlaying.value = false
  audioPlayer.currentTime.value = 0
  audioPlayer.duration.value = 0
  lyricLines.value = []

  const dir = await getMusicDir()

  if (!dir) {
    showSetupPrompt.value = true
    playlistState.clearPlaylist()
    App.LogMessage(`[前端] loadPlaylist 完成 (无音乐目录) 耗时 ${Date.now() - loadStart}ms`)
    return
  }

  if (dir === musicDir.value && playlistState.playlist.value.length > 0) {
    showSetupPrompt.value = false
    App.LogMessage(`[前端] loadPlaylist 完成 (使用缓存) 耗时 ${Date.now() - loadStart}ms`)
    return
  }

  musicDir.value = dir
  showSetupPrompt.value = false

  // 用 whttp 实际绑定地址（127.0.0.1），不要硬编码 localhost：
  // Windows 上 localhost 可能优先解析到 ::1，而服务只监听 IPv4。
  audioPlayer.setStreamUrl(whttpAddr.value ? `${whttpAddr.value}/file` : '')

  const result = await App.GetMediaFiles(dir)

  const files = result.files ?? []
  playlistState.setPlaylist(files, result.isVideoMode)
  isVideoMode.value = result.isVideoMode
  // 视频模式下清除窗口尺寸限制
  if (result.isVideoMode) {
    Window.SetMinSize(0, 0)
    Window.SetMaxSize(0, 0)
  }
  const scanElapsed = Date.now() - loadStart
  App.LogMessage(`[前端] GetMediaFiles 扫描完成，共 ${files.length} 个文件 (耗时 ${scanElapsed}ms)`)

  if (files.length > 0) {
    playlistState.currentIndex.value = 0
    await nextTick()
    loadTrack(0)
    if (pendingRestore) {
      pendingRestore()
      pendingRestore = null
    }
  } else {
    showSetupPrompt.value = true
  }
  App.LogMessage(`[前端] loadPlaylist 完成 总耗时 ${Date.now() - loadStart}ms`)
}

// ============== Select Music Folder ==============
async function selectMusicFolder() {
  try {
    const path = await App.SelectMusicFolder()
    if (!path) return

    audioPlayer.pauseAndClear()
    if (videoPlayerRef.value) {
      videoPlayerRef.value.stopAndClear()
    }
    audioPlayer.isPlaying.value = false
    audioPlayer.currentTime.value = 0
    audioPlayer.duration.value = 0
    lyricLines.value = []
    playlistState.clearPlaylist()

    await setMusicDir(path)

    musicDir.value = path
    showSetupPrompt.value = false

    audioPlayer.setStreamUrl(whttpAddr.value ? `${whttpAddr.value}/file` : '')

    const result = await App.GetMediaFiles(path)

    const files = result.files ?? []
    playlistState.setPlaylist(files, result.isVideoMode)
    isVideoMode.value = result.isVideoMode
    // 视频模式下清除窗口尺寸限制
    if (result.isVideoMode) {
      Window.SetMinSize(0, 0)
      Window.SetMaxSize(0, 0)
    }

    if (files.length > 0) {
      playlistState.currentIndex.value = 0
      await nextTick()
      if (result.isVideoMode) {
        isVideoLoading.value = true
      }
      loadTrack(0)
    } else {
      showSetupPrompt.value = true
    }
  } catch (e) {
    console.error('选择文件夹失败:', e)
  }
}

// ============== Refresh Playlist ==============
async function refreshPlaylist() {
  if (!musicDir.value) return

  try {
    const result = await App.GetMediaFiles(musicDir.value)
    const files = result.files ?? []
    playlistState.setPlaylist(files, result.isVideoMode)
    isVideoMode.value = result.isVideoMode
    // 视频模式下清除窗口尺寸限制
    if (result.isVideoMode) {
      Window.SetMinSize(0, 0)
      Window.SetMaxSize(0, 0)
    }

    // 如果当前播放的曲目已不存在，重置
    if (playlistState.currentIndex.value >= files.length) {
      playlistState.currentIndex.value = 0
    }

    if (files.length > 0 && playlistState.currentIndex.value < files.length) {
      loadTrack(playlistState.currentIndex.value)
    }
  } catch (e) {
    console.error('刷新播放列表失败:', e)
  }
}

// ============== Clear Cache ==============
async function clearCache() {
  const { openDB } = await import('./composables/useStorage')
  const db = await openDB()
  return new Promise<void>((resolve, reject) => {
    const tx = db.transaction('settings', 'readwrite')
    const store = tx.objectStore('settings')
    const request = store.clear()
    request.onerror = () => reject(request.error)
    request.onsuccess = () => {
      theme.resetTheme()
      musicDir.value = ''
      playlistState.clearPlaylist()
      showMenu.value = false
      showSetupPrompt.value = true
      audioPlayer.pauseAndClear()
      audioPlayer.isPlaying.value = false
      isVideoMode.value = false
      alwaysOnTop.value = false
      void Window.SetAlwaysOnTop(false).catch(() => {})
      void setAlwaysOnTopState(false).catch(() => {})
      audioPlayer.setVolume(100)
      playlistState.playMode.value = 'sequence'
      coverUrl.value = ''
      // 原实现是 async 回调里 await：一旦抛错，外层 Promise 永远不 settle。
      void App.ClearThumbnails().catch(() => {}).finally(resolve)
    }
  })
}

// ============== Open Cache Folder ==============
async function openCacheFolder() {
  await App.OpenCacheFolder()
}

// ============== Watch video mode ==============
watch(isVideoMode, (newVal) => {
  if (newVal) {
    nextTick(() => {
      // 视频模式下清除窗口尺寸限制，允许自由缩放
      Window.SetMinSize(0, 0)
      Window.SetMaxSize(0, 0)
    })
  }
})

// ============== Watch minimize state - restore video on unminimize ==============
watch(isMinimized, (newVal, oldVal) => {
  if (oldVal === true && newVal === false && isVideoMode.value) {
    // Coming out of minimized mode while in video mode - reload video
    nextTick(() => {
      const idx = playlistState.currentIndex.value
      if (idx >= 0) {
        loadTrack(idx)
      }
    })
  }
})

// 歌词高亮由 currentLyricIndex / lyricDisplayLines 这两个 computed 驱动，
// 不需要额外的空 watch（原实现每次 timeupdate 都触发一次空回调）。

// ============== onMounted ==============
onMounted(async () => {
  const mountStart = Date.now()
  App.LogMessage(`[前端] onMounted 开始`)
  let stepStart = Date.now()
  visualizer.setupAnalyser(audioPlayer.audio)
  App.LogMessage(`[前端]   - setupAnalyser 耗时: ${Date.now() - stepStart}ms`)
  stepStart = Date.now()
  await nextTick()
  App.LogMessage(`[前端]   - nextTick 耗时: ${Date.now() - stepStart}ms`)
  stepStart = Date.now()
  await theme.initTheme()
  App.LogMessage(`[前端]   - initTheme 耗时: ${Date.now() - stepStart}ms`)
  stepStart = Date.now()
  const savedOnTop = await getAlwaysOnTop()
  alwaysOnTop.value = savedOnTop
  Window.SetAlwaysOnTop(savedOnTop)
  App.LogMessage(`[前端]   - alwaysOnTop 耗时: ${Date.now() - stepStart}ms`)
  stepStart = Date.now()
  whttpAddr.value = await App.GetWhttpAddr()
  App.LogMessage(`[前端]   - whttpAddr: ${whttpAddr.value}`)
  App.LogMessage(`[前端]   - GetWhttpAddr 耗时: ${Date.now() - stepStart}ms`)
  stepStart = Date.now()
  audioPlayer.initVolume()
  playlistState.initPlayMode()
  playlistState.videoResolutions.value = await getVideoResolutions()
  await restorePlayState()
  App.LogMessage(`[前端]   - 播放状态恢复 耗时: ${Date.now() - stepStart}ms`)
  stepStart = Date.now()
  void loadPlaylist().catch((e) => console.error('loadPlaylist failed:', e))
  startMinimizePolling()
  startWindowStatePolling()
  await restoreWindowState()
  window.addEventListener('keydown', handleKeydown)
  window.addEventListener('focus', handleWindowFocus)
  window.addEventListener('beforeunload', handleBeforeUnload)
  window.addEventListener('wheel', handleWheel)
  const mountElapsed = Date.now() - mountStart
  App.LogMessage(`[前端] onMounted 完成，界面已渲染 (耗时 ${mountElapsed}ms)`)
})

// ============== onUnmounted ==============
onUnmounted(() => {
  prepareForQuit()
})
</script>

<template>
  <div class="player-container" @mousedown.capture="handleClickCapture">
    <!-- 自定义标题栏 -->
    <div class="custom-titlebar" style="--wails-draggable: drag;">
      <!-- 迷你模式：只显示图标 + 播放/暂停 + 退出 -->
      <div v-if="isMiniMode" class="mini-mode-content">
        <img :src="iconUrl" alt="" class="titlebar-icon" @error="($event.target as HTMLImageElement).style.display = 'none'" />
        <div class="mini-controls">
          <button class="mini-btn" @click.stop="prevTrack" style="--wails-draggable: no-drag;">
            <svg viewBox="0 0 24 24" fill="currentColor"><path d="M6 6h2v12H6zm3.5 6l8.5 6V6z"/></svg>
          </button>
          <button class="mini-btn" @click.stop="togglePlay" style="--wails-draggable: no-drag;">
            <svg v-if="!audioPlayer.isPlaying.value" viewBox="0 0 24 24" fill="currentColor"><path d="M8 5v14l11-7z"/></svg>
            <svg v-else viewBox="0 0 24 24" fill="currentColor"><path d="M6 19h4V5H6v14zm8-14v14h4V5h-4z"/></svg>
          </button>
          <button class="mini-btn" @click.stop="nextTrack" style="--wails-draggable: no-drag;">
            <svg viewBox="0 0 24 24" fill="currentColor"><path d="M6 18l8.5-6L6 6v12zM16 6v12h2V6h-2z"/></svg>
          </button>
          <button class="mini-btn mini-exit" @click.stop="toggleMiniMode" style="--wails-draggable: no-drag;" title="退出迷你模式">
            <svg viewBox="0 0 24 24" fill="currentColor"><path d="M5 16h3v3h2v-5H5v2zm3-8H5v2h5V5H8v3zm6 11h2v-3h3v-2h-5v5zm2-11V5h-2v5h5V8h-3z"/></svg>
          </button>
        </div>
      </div>
      <!-- 普通/小屏模式 -->
      <template v-else>
        <div class="titlebar-drag" @dblclick="toggleMaximize">
          <img :src="iconUrl" alt="" class="titlebar-icon" @error="($event.target as HTMLImageElement).style.display = 'none'" />
          <span>{{ isSmallScreen ? trackTitle : titlebarTitle }}</span>
        </div>
        <div class="titlebar-controls" style="--wails-draggable: no-drag;">
          <button class="titlebar-btn menu-btn" @click.stop="toggleMenu" style="--wails-draggable: no-drag;" title="菜单">☰</button>
          <MenuPanel
            v-if="showMenu"
            :bgColor="theme.bgColor.value"
            :btnColor="theme.btnColor.value"
            :vizColor="theme.vizColor.value"
            :lyricColor="theme.lyricColor.value"
            :titleColor="theme.titleColor.value"
            :titlebarColor="theme.titlebarColor.value"
            :lyricsColor="theme.lyricsColor.value"
            :bgImageEnabled="theme.bgImageEnabled.value"
            :isSmallScreen="isSmallScreen"
            :isMiniMode="isMiniMode"
            :alwaysOnTop="alwaysOnTop"
            :isVideoMode="isVideoMode"
            @selectFolder="selectMusicFolder(); showMenu = false"
            @selectBgImage="theme.saveBgImage(); showMenu = false"
            @toggleBgImageEnabled="theme.updateBgImageEnabled(!theme.bgImageEnabled.value); showMenu = false"
            @clearCache="clearCache(); showMenu = false"
            @openCacheFolder="openCacheFolder(); showMenu = false"
            @toggleSmallScreen="toggleSmallScreen(); showMenu = false"
            @toggleMiniMode="toggleMiniMode(); showMenu = false"
            @toggleAlwaysOnTop="toggleAlwaysOnTop(); showMenu = false"
            @fitToVideo="fitWindowToVideo()"
            @update:bgColor="theme.updateBgColor"
            @update:btnColor="theme.updateBtnColor"
            @update:vizColor="theme.updateVizColor"
            @update:lyricColor="theme.updateLyricColor"
            @update:titleColor="theme.updateTitleColor"
            @update:titlebarColor="theme.updateTitlebarColor"
            @update:lyricsColor="theme.updateLyricsColor"
          />
          <button class="titlebar-btn minimize" @click="minimize" style="--wails-draggable: no-drag;">─</button>
          <button v-if="!isSmallScreen" class="titlebar-btn maximize" @click="toggleMaximize" style="--wails-draggable: no-drag;" :title="isMaximized ? '还原' : '最大化'">
            <svg v-if="isMaximized" viewBox="0 0 24 24" fill="currentColor" width="12" height="12"><path d="M5 16h3v3h2v-5H5v2zm3-8H5v2h5V5H8v3zm6 11h2v-3h3v-2h-5v5zm2-11V5h-2v5h5V8h-3z"/></svg>
            <svg v-else viewBox="0 0 24 24" fill="currentColor" width="12" height="12"><path d="M19 3H5c-1.1 0-2 .9-2 2v14c0 1.1.9 2 2 2h14c1.1 0 2-.9 2-2V5c0-1.1-.9-2-2-2zm0 16H5V5h14v14z"/></svg>
          </button>
          <button class="titlebar-btn close" @click="closeWindow" style="--wails-draggable: no-drag;">✕</button>
        </div>
      </template>
    </div>

    <!-- 迷你模式主内容区 -->
    <div v-if="isMiniMode" class="mini-main-content">
      <span class="mini-lyric-text">{{ lyricLines[currentLyricIndex]?.text || '暂无歌词' }}</span>
    </div>

    <!-- 背景装饰 -->
    <div class="bg-glow bg-glow-1" v-show="!isMiniMode && !isMinimized"></div>
    <div class="bg-glow bg-glow-2" v-show="!isMiniMode && !isMinimized"></div>
    <div class="bg-glow bg-glow-3" v-show="!isMiniMode && !isMinimized"></div>
    <img v-show="backgroundUrl && !isMiniMode && !isMinimized" :src="backgroundUrl" class="background-image" alt="" @error="($event.target as HTMLImageElement).style.display = 'none'" />
    <img v-show="theme.bgImage.value && theme.bgImageEnabled.value && !isMiniMode && !isMinimized" :src="theme.bgImage.value" class="custom-bg-image" alt="" @error="theme.bgImage.value = ''" />

    <!-- 设置提示 -->
    <div v-if="showSetupPrompt && !isMiniMode && !isMinimized" class="setup-prompt" @click="selectMusicFolder">
      <div class="setup-content">
        <div class="setup-icon">&#127925;</div>
        <h2>单击添加你的音乐文件夹</h2>
      </div>
    </div>

    <!-- Toast -->
    <div v-if="showToast && !isMiniMode && !isMinimized" class="toast" :class="toastType">
      {{ toastMessage }}
    </div>

    <!-- 视频播放区域 -->
    <VideoPlayer
      v-if="isVideoMode && !isMiniMode && !isMinimized"
      ref="videoPlayerRef"
      :thumbnail="videoThumbnailUrl"
      :isFullscreen="isVideoFullscreen"
      @dblclick-fullscreen="toggleVideoFullscreen"
      @loadedmetadata="onVideoLoadedmetadata"
      @timeupdate="onVideoTimeupdate"
      @canplay="onVideoCanplay"
      @ended="onVideoEnded"
      @error="onVideoError"
      @play="onVideoPlay"
      @pause="onVideoPause"
    />

    <!-- 主内容区 -->
    <div class="main-content" :class="{ 'small-screen': isSmallScreen }" v-show="!showSetupPrompt && !isMiniMode && !isMinimized && !isVideoMode">
      <div class="album-wrapper" v-if="!isSmallScreen">
        <div class="album-glow"></div>
        <div class="album-cover">
          <img
            :src="coverUrl || '/default_cover.jpeg'"
            :alt="trackTitle"
            @error="($event.target as HTMLImageElement).src = '/default_cover.jpeg'"
          />
        </div>
      </div>

      <div class="right-content" :class="{ 'small-screen': isSmallScreen, 'centered': isSmallScreen }">
        <div class="track-info">
          <div class="track-title">{{ trackTitle }}</div>
          <div class="lyric-display">
            <div
              v-for="(line, i) in lyricDisplayLines"
              :key="i"
              class="lyric-line"
              :class="{ active: line.active }"
              :style="line.active ? { '--progress': line.progress + '%' } : {}"
            >{{ line.text }}</div>
          </div>
        </div>

        <div class="visualizer" v-show="!isSmallScreen">
          <div
            v-for="(h, i) in visualizer.visualizerBars.value"
            :key="i"
            class="viz-bar"
            :style="{ height: audioPlayer.isPlaying.value ? Math.min(120, Math.max(4, h * 0.6)) + 'px' : '4px' }"
          ></div>
        </div>
      </div>
    </div>

    <!-- 底部控制栏 -->
    <div class="controls-bar" :class="{ 'small-screen': isSmallScreen }" v-show="!isMiniMode && !isMinimized">
      <template v-if="!isSmallScreen">
        <div class="ctrl-group">
          <button class="ctrl-btn" @click="prevTrack">
            <svg viewBox="0 0 24 24" fill="currentColor"><path d="M6 6h2v12H6zm3.5 6l8.5 6V6z"/></svg>
          </button>
          <button class="ctrl-btn play-btn" @click="togglePlay">
            <svg v-if="!audioPlayer.isPlaying.value" viewBox="0 0 24 24" fill="currentColor"><path d="M8 5v14l11-7z"/></svg>
            <svg v-else viewBox="0 0 24 24" fill="currentColor"><path d="M6 19h4V5H6v14zm8-14v14h4V5h-4z"/></svg>
          </button>
          <button class="ctrl-btn" @click="nextTrack">
            <svg viewBox="0 0 24 24" fill="currentColor"><path d="M6 18l8.5-6L6 6v12zM16 6v12h2V6h-2z"/></svg>
          </button>
        </div>

        <div class="progress-section">
          <div class="progress-bar" @click="seekProgress">
            <div class="progress-fill" :style="{ width: progressPercent + '%' }"></div>
            <div class="progress-thumb" :style="{ left: progressPercent + '%' }"></div>
            <div
              v-for="i in Math.floor((audioPlayer.duration.value || 0) / 600)"
              :key="i"
              class="progress-tick"
              :style="{ left: (i * 600 / (audioPlayer.duration.value || 1) * 100) + '%' }"
            ></div>
          </div>
          <span class="time-label">{{ formatTime(audioPlayer.currentTime.value) }} / {{ formatTime(audioPlayer.duration.value || 0) }}</span>
        </div>

        <div class="ctrl-group-right">
          <div class="volume-wrap" @click.stop>
            <button class="icon-btn" @click="showVolume = !showVolume">
              <svg viewBox="0 0 24 24" fill="currentColor">
                <path v-if="volumeIcon === 'vol-mute'" d="M16.5 12c0-1.77-1.02-3.29-2.5-4.03v2.21l2.45 2.45c.03-.2.05-.41.05-.63zm2.5 0c0 .94-.2 1.82-.54 2.64l1.51 1.51C20.63 14.91 21 13.5 21 12c0-4.28-2.99-7.86-7-8.77v2.06c2.89.86 5 3.54 5 6.71zM4.27 3L3 4.27 7.73 9H3v6h4l5 5v-6.73l4.25 4.25c-.67.52-1.42.93-2.25 1.18v2.06c1.38-.31 2.63-.95 3.69-1.81L19.73 21 21 19.73l-9-9L4.27 3zM12 4L9.91 6.09 12 8.18V4z"/>
                <path v-else-if="volumeIcon === 'vol-low'" d="M7 9v6h4l5 5V4l-5 5H7z"/>
                <path v-else d="M3 9v6h4l5 5V4L7 9H3zm13.5 3c0-1.77-1.02-3.29-2.5-4.03v8.05c1.48-.73 2.5-2.25 2.5-4.02zM14 3.23v2.06c2.89.86 5 3.54 5 6.71s-2.11 5.85-5 6.71v2.06c4.01-.91 7-4.49 7-8.77s-2.99-7.86-7-8.77z"/>
              </svg>
            </button>
            <div class="volume-popup" v-if="showVolume">
              <div class="vol-track" @click="changeVolume">
                <div class="vol-fill" :style="{ height: audioPlayer.volume.value + '%' }"></div>
              </div>
              <input type="range" class="vol-slider" min="0" max="100" :value="audioPlayer.volume.value" @input="changeVolume" orient="vertical" />
            </div>
          </div>

          <button class="icon-btn mode-btn" @click="togglePlayMode" :title="playlistState.playModeTitle.value">
            <svg v-if="playlistState.playMode.value === 'sequence'" viewBox="0 0 24 24" fill="currentColor"><path d="M3 13h2v-2H3v2zm0 4h2v-2H3v2zm0-8h2V7H3v2zm4 4h14v-2H7v2zm0 4h14v-2H7v2zM7 7v2h14V7H7z"/></svg>
            <svg v-else-if="playlistState.playMode.value === 'loop'" viewBox="0 0 24 24" fill="currentColor"><path d="M12 4V1L8 5l4 4V6c3.31 0 6 2.69 6 6 0 1.01-.25 1.97-.7 2.8l1.46 1.46C19.54 15.03 20 13.57 20 12c0-4.42-3.58-8-8-8zm0 14c-3.31 0-6-2.69-6-6 0-1.01.25-1.97.7-2.8L5.24 7.74C4.46 8.97 4 10.43 4 12c0 4.42 3.58 8 8 8v3l4-4-4-4v3z"/></svg>
            <svg v-else viewBox="0 0 24 24" fill="currentColor"><path d="M10.59 9.17L5.41 4 4 5.41l5.17 5.17 1.42-1.41zM14.5 4l2.04 2.04L4 18.59 5.41 20 17.96 7.46 20 9.5V4h-5.5zm.33 9.41l-1.41 1.41 3.13 3.13L14.5 20H20v-5.5l-2.04 2.04-3.13-3.13z"/></svg>
          </button>
          <button class="icon-btn" :class="{ active: showPlaylist }" @click="togglePlaylist" title="播放列表">
            <svg viewBox="0 0 24 24" fill="currentColor"><path d="M15 6H3v2h12V6zm0 4H3v2h12v-2zM3 16h8v-2H3v2zM17 6v6.18c-.31-.11-.65-.18-1-.18-1.66 0-3 1.34-3 3s1.34 3 3 3 3-1.34 3-3V8h3V6h-5z"/></svg>
          </button>
        </div>
      </template>

      <template v-else>
        <div class="progress-section small-screen-progress">
          <div class="progress-bar" @click="seekProgress">
            <div class="progress-fill" :style="{ width: progressPercent + '%' }"></div>
            <div class="progress-thumb" :style="{ left: progressPercent + '%' }"></div>
            <div
              v-for="i in Math.floor((audioPlayer.duration.value || 0) / 600)"
              :key="i"
              class="progress-tick"
              :style="{ left: (i * 600 / (audioPlayer.duration.value || 1) * 100) + '%' }"
            ></div>
          </div>
          <span class="time-label">{{ formatTime(audioPlayer.currentTime.value) }} / {{ formatTime(audioPlayer.duration.value || 0) }}</span>
        </div>

        <div class="ctrl-row">
          <div class="ctrl-group">
            <button class="ctrl-btn" @click="prevTrack">
              <svg viewBox="0 0 24 24" fill="currentColor"><path d="M6 6h2v12H6zm3.5 6l8.5 6V6z"/></svg>
            </button>
            <button class="ctrl-btn play-btn" @click="togglePlay">
              <svg v-if="!audioPlayer.isPlaying.value" viewBox="0 0 24 24" fill="currentColor"><path d="M8 5v14l11-7z"/></svg>
              <svg v-else viewBox="0 0 24 24" fill="currentColor"><path d="M6 19h4V5H6v14zm8-14v14h4V5h-4z"/></svg>
            </button>
            <button class="ctrl-btn" @click="nextTrack">
              <svg viewBox="0 0 24 24" fill="currentColor"><path d="M6 18l8.5-6L6 6v12zM16 6v12h2V6h-2z"/></svg>
            </button>
          </div>

          <div class="ctrl-group-right">
            <div class="volume-wrap" @click.stop>
              <button class="icon-btn" @click="showVolume = !showVolume">
                <svg viewBox="0 0 24 24" fill="currentColor">
                  <path v-if="volumeIcon === 'vol-mute'" d="M16.5 12c0-1.77-1.02-3.29-2.5-4.03v2.21l2.45 2.45c.03-.2.05-.41.05-.63zm2.5 0c0 .94-.2 1.82-.54 2.64l1.51 1.51C20.63 14.91 21 13.5 21 12c0-4.28-2.99-7.86-7-8.77v2.06c2.89.86 5 3.54 5 6.71zM4.27 3L3 4.27 7.73 9H3v6h4l5 5v-6.73l4.25 4.25c-.67.52-1.42.93-2.25 1.18v2.06c1.38-.31 2.63-.95 3.69-1.81L19.73 21 21 19.73l-9-9L4.27 3zM12 4L9.91 6.09 12 8.18V4z"/>
                  <path v-else-if="volumeIcon === 'vol-low'" d="M7 9v6h4l5 5V4l-5 5H7z"/>
                  <path v-else d="M3 9v6h4l5 5V4L7 9H3zm13.5 3c0-1.77-1.02-3.29-2.5-4.03v8.05c1.48-.73 2.5-2.25 2.5-4.02zM14 3.23v2.06c2.89.86 5 3.54 5 6.71s-2.11 5.85-5 6.71v2.06c4.01-.91 7-4.49 7-8.77s-2.99-7.86-7-8.77z"/>
                </svg>
              </button>
            </div>

            <button class="icon-btn mode-btn" @click="togglePlayMode" :title="playlistState.playModeTitle.value">
              <svg v-if="playlistState.playMode.value === 'sequence'" viewBox="0 0 24 24" fill="currentColor"><path d="M3 13h2v-2H3v2zm0 4h2v-2H3v2zm0-8h2V7H3v2zm4 4h14v-2H7v2zm0 4h14v-2H7v2zM7 7v2h14V7H7z"/></svg>
              <svg v-else-if="playlistState.playMode.value === 'loop'" viewBox="0 0 24 24" fill="currentColor"><path d="M12 4V1L8 5l4 4V6c3.31 0 6 2.69 6 6 0 1.01-.25 1.97-.7 2.8l1.46 1.46C19.54 15.03 20 13.57 20 12c0-4.42-3.58-8-8-8zm0 14c-3.31 0-6-2.69-6-6 0-1.01.25-1.97.7-2.8L5.24 7.74C4.46 8.97 4 10.43 4 12c0 4.42 3.58 8 8 8v3l4-4-4-4v3z"/></svg>
              <svg v-else viewBox="0 0 24 24" fill="currentColor"><path d="M10.59 9.17L5.41 4 4 5.41l5.17 5.17 1.42-1.41zM14.5 4l2.04 2.04L4 18.59 5.41 20 17.96 7.46 20 9.5V4h-5.5zm.33 9.41l-1.41 1.41 3.13 3.13L14.5 20H20v-5.5l-2.04 2.04-3.13-3.13z"/></svg>
            </button>
            <button class="icon-btn" :class="{ active: showPlaylist }" @click="togglePlaylist" title="播放列表">
              <svg viewBox="0 0 24 24" fill="currentColor"><path d="M15 6H3v2h12V6zm0 4H3v2h12v-2zM3 16h8v-2H3v2zM17 6v6.18c-.31-.11-.65-.18-1-.18-1.66 0-3 1.34-3 3s1.34 3 3 3 3-1.34 3-3V8h3V6h-5z"/></svg>
            </button>
          </div>
        </div>
      </template>
    </div>

    <!-- 播放列表面板 -->
    <Transition name="slide">
      <PlaylistPanel
        v-show="showPlaylist && !isMiniMode && !isMinimized"
        :playlist="(playlistState.playlist.value as any[])"
        :currentIndex="playlistState.currentIndex.value"
        :isPlaying="audioPlayer.isPlaying.value"
        :embeddedLyricPaths="embeddedLyricPaths"
        :isSmallScreen="isSmallScreen"
        :videoResolutions="(playlistState.videoResolutions.value as Record<string, string>)"
        @select="selectTrack"
        @refresh="refreshPlaylist"
      />
    </Transition>
  </div>
</template>

<style scoped>
/* 自定义标题栏 */
.custom-titlebar {
  position: relative;
  z-index: 999;
  display: flex;
  align-items: center;
  justify-content: space-between;
  width: 100%;
  height: 30px;
  background: rgba(5, 8, 18, 0.5);
  flex-shrink: 0;
  user-select: none;
  cursor: move;
}

.titlebar-drag {
  flex: 1;
  height: 100%;
  display: flex;
  align-items: center;
  padding-left: 8px;
  font-size: 13px;
  color: rgba(255, 255, 255, 0.3);
  letter-spacing: 1px;
  gap: 8px;
  overflow: hidden;
}

.titlebar-drag img {
  flex-shrink: 0;
}

.titlebar-drag span {
  flex: 1;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
  min-width: 0;
  color: var(--titlebar-color);
}

.titlebar-icon {
  width: 16px;
  height: 16px;
  object-fit: contain;
}

.titlebar-controls {
  display: flex;
  gap: 0;
}

.titlebar-btn {
  width: 46px;
  height: 30px;
  border: none;
  background: transparent;
  color: rgba(255, 255, 255, 0.35);
  cursor: pointer;
  font-size: 12px;
  display: flex;
  align-items: center;
  justify-content: center;
  transition: background 0.15s, color 0.15s;
  flex-shrink: 0;
}

.titlebar-btn:hover {
  background: rgba(255, 255, 255, 0.08);
  color: rgba(255, 255, 255, 0.7);
  cursor: pointer;
}

.titlebar-btn.close:hover {
  background: rgba(220, 60, 60, 0.85);
  color: #ffffff;
  cursor: pointer;
}

.titlebar-btn.maximize:hover {
  background: rgba(255, 255, 255, 0.08);
  color: rgba(255, 255, 255, 0.7);
  cursor: pointer;
}

/* 迷你模式内容 */
.mini-mode-content {
  display: flex;
  align-items: center;
  justify-content: space-between;
  width: 100%;
  height: 100%;
  padding: 0 8px;
  gap: 12px;
}

/* 迷你模式主内容区 */
.mini-main-content {
  position: absolute;
  top: 30px;
  left: 0;
  right: 0;
  height: 30px;
  display: flex;
  align-items: center;
  justify-content: center;
  background: rgba(10, 15, 30, 0.6);
  backdrop-filter: blur(5px);
}

.mini-lyric-text {
  font-size: 13px;
  color: rgba(255, 255, 255, 0.7);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
  letter-spacing: 1px;
  padding: 0 16px;
  text-align: center;
}

.mini-controls {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-shrink: 0;
}

.mini-btn {
  background: none;
  border: none;
  color: rgba(255, 255, 255, 0.5);
  cursor: pointer;
  font-size: 14px;
  display: flex;
  align-items: center;
  justify-content: center;
  width: 28px;
  height: 28px;
  border-radius: 4px;
  transition: all 0.15s;
}

.mini-btn:hover {
  background: rgba(255, 255, 255, 0.1);
  color: rgba(255, 255, 255, 0.8);
}

.mini-btn svg {
  width: 16px;
  height: 16px;
}

.mini-exit:hover {
  background: rgba(220, 60, 60, 0.7);
  color: #ffffff;
}

.player-container {
  position: relative;
  width: 100%;
  height: 100vh;
  margin: 0;
  padding: 0;
  background: v-bind('theme.bgColor.value');
  --btn-color: v-bind('theme.btnColor.value');
  --viz-color: v-bind('theme.vizColor.value');
  --lyric-color: v-bind('theme.lyricColor.value');
  --title-color: v-bind('theme.titleColor.value');
  --titlebar-color: v-bind('theme.titlebarColor.value');
  --lyrics-color: v-bind('theme.lyricsColor.value');
  display: flex;
  flex-direction: column;
  overflow: hidden;
  color: #e0e6f0;
  font-family: 'Microsoft YaHei', 'PingFang SC', -apple-system, sans-serif;
}

* {
  margin: 0;
  padding: 0;
  box-sizing: border-box;
}

/* 设置音乐文件夹提示 */
.setup-prompt {
  position: absolute;
  top: 36px;
  left: 0;
  right: 0;
  bottom: 0;
  display: flex;
  align-items: center;
  justify-content: center;
  z-index: 50;
}

.setup-content {
  text-align: center;
  padding: 40px;
}

.setup-icon {
  font-size: 64px;
  margin-bottom: 20px;
}

.setup-content h2 {
  font-size: 24px;
  font-weight: 600;
  margin: 0 0 12px 0;
  color: rgba(255, 255, 255, 0.9);
}

/* Toast 提示 */
.toast {
  position: fixed;
  bottom: 100px;
  left: 50%;
  transform: translateX(-50%);
  padding: 12px 24px;
  border-radius: 8px;
  font-size: 14px;
  z-index: 1000;
  animation: toastFadeIn 0.3s ease;
}

.toast.success {
  background: rgba(46, 204, 113, 0.9);
  color: white;
}

.toast.error {
  background: rgba(231, 76, 60, 0.9);
  color: white;
}

@keyframes toastFadeIn {
  from {
    opacity: 0;
    transform: translateX(-50%) translateY(20px);
  }
  to {
    opacity: 1;
    transform: translateX(-50%) translateY(0);
  }
}

.setup-content p {
  font-size: 14px;
  margin: 0 0 24px 0;
  color: rgba(255, 255, 255, 0.5);
}

.setup-btn {
  background: linear-gradient(135deg, #4a90d9 0%, #74b9ff 100%);
  color: white;
  border: none;
  padding: 12px 32px;
  border-radius: 24px;
  font-size: 15px;
  cursor: pointer;
  transition: all 0.2s;
}

.setup-btn:hover {
  transform: scale(1.05);
  box-shadow: 0 4px 20px rgba(74, 144, 217, 0.4);
}

/* 背景光晕 */
.bg-glow {
  position: absolute;
  border-radius: 50%;
  filter: blur(20px);
  opacity: 0.4;
  pointer-events: none;
  will-change: opacity, transform;
  contain: layout style;
}

.bg-glow-1 {
  width: 400px;
  height: 400px;
  background: radial-gradient(circle, #1e3a5f 0%, transparent 70%);
  top: -100px;
  left: 50%;
  transform: translateX(-50%);
}

.bg-glow-2 {
  width: 300px;
  height: 300px;
  background: radial-gradient(circle, #2d4a6f 0%, transparent 70%);
  top: 20%;
  left: 10%;
  opacity: 0.2;
}

.bg-glow-3 {
  width: 250px;
  height: 250px;
  background: radial-gradient(circle, #1a3050 0%, transparent 70%);
  bottom: 25%;
  right: 10%;
  opacity: 0.25;
}

/* 背景图片 */
.background-image {
  position: absolute;
  top: 0;
  left: 0;
  width: 100%;
  height: 100%;
  object-fit: cover;
  opacity: 0.3;
  pointer-events: none;
  z-index: 0;
}

/* 自定义背景图片 */
.custom-bg-image {
  position: absolute;
  top: 0;
  left: 0;
  width: 100%;
  height: 100%;
  object-fit: cover;
  opacity: 0.6;
  pointer-events: none;
  z-index: 0;
}

/* 主内容区 */
.main-content {
  flex: 1;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 40px;
  min-height: 0;
  width: 100%;
  margin: 0;
  padding: 0;
  box-sizing: border-box;
}

.main-content > * {
  margin: 0;
  padding: 0;
  box-sizing: border-box;
}

.main-content.small-screen {
  justify-content: center;
}

/* 左侧专辑封面 */
.album-wrapper {
  position: relative;
  display: flex;
  align-items: center;
  justify-content: flex-start;
  flex: 1;
  width: 100%;
  max-width: 100%;
  margin-top: -50px;
  padding-left: 20px;
}

.album-glow {
  position: absolute;
  width: 100%;
  height: 100%;
  aspect-ratio: 1;
  background: radial-gradient(circle, rgba(200, 120, 180, 0.4) 0%, rgba(120, 80, 160, 0.2) 40%, transparent 70%);
  border-radius: 50%;
  filter: blur(15px);
  will-change: opacity, transform;
}

@keyframes pulse-glow {
  0%, 100% { opacity: 0.6; transform: scale(1); }
  50% { opacity: 1; transform: scale(1.05); }
}

.album-cover {
  width: 100%;
  aspect-ratio: 1;
  border-radius: 50%;
  overflow: hidden;
  box-shadow: 0 0 60px rgba(180, 100, 200, 0.4), 0 20px 40px rgba(0, 0, 0, 0.4);
  position: relative;
  z-index: 1;
  opacity: 0.6;
  margin-left: 0;
  contain: layout style paint;
}

.album-cover img {
  width: 100%;
  height: 100%;
  object-fit: cover;
}

.album-cover.spinning {
  will-change: transform;
}

@keyframes spin {
  from { transform: rotate(0deg); }
  to { transform: rotate(360deg); }
}

/* 右侧信息区 */
.right-content {
  flex: 0 0 60%;
  width: 60%;
  max-width: 60%;
  height: 100%;
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 20px;
  flex-shrink: 0;
  overflow: hidden;
  margin-top: -50px;
  margin-right: 0;
}

.right-content > .track-info {
  flex: 7;
}

.right-content > .visualizer {
  flex: 3;
}

.right-content.small-screen {
  flex: 0 0 300px;
  width: 300px;
  max-width: 300px;
  margin: 0 auto;
  margin-top: 0;
  padding: 0 20px;
}

.right-content.small-screen .track-title {
  font-size: 32px;
}

.right-content.small-screen .lyric-line {
  font-size: 18px;
}

.right-content.small-screen .lyric-line.active {
  font-size: 28px;
}

.right-content.small-screen .visualizer {
  width: 100%;
}

/* 歌曲信息 */
.track-info {
  text-align: left;
  width: 100%;
  flex: 1;
  height: 100%;
  display: flex;
  flex-direction: column;
  margin-top: 50px;
}

.track-title {
  font-size: clamp(10px, 3.5vw, 56px);
  font-weight: 600;
  color: var(--title-color);
  letter-spacing: 2px;
  text-shadow: 0 2px 10px rgba(0, 0, 0, 0.5);
}

.lyric-display {
  margin-top: 10px;
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 5px;
  flex: 1;
  height: 100%;
  overflow: hidden;
  width: 100%;
}

.lyric-line {
  font-size: clamp(8px, 2vw, 40px);
  color: var(--lyrics-color);
  letter-spacing: 1px;
  transition: all 0.3s ease;
  white-space: nowrap;
  opacity: 0.4;
  line-height: 1.2;
}

.lyric-line.active {
  font-size: clamp(12px, 3vw, 52px);
  opacity: 1;
  background: linear-gradient(to right,
    var(--lyric-color) 0% var(--progress),
    color-mix(in srgb, var(--lyric-color) 40%, var(--lyrics-color)) calc(var(--progress) + 8%),
    var(--lyrics-color) 100%
  );
  background-clip: text;
  -webkit-background-clip: text;
  color: transparent;
  text-shadow: none;
}

/* 可视化 */
.visualizer {
  display: flex;
  align-items: flex-end;
  justify-content: flex-start;
  gap: 3px;
  width: 100%;
  margin-bottom: 75px;
  padding-right: 20px;
  box-sizing: border-box;
  contain: layout style;
}

.viz-bar {
  flex: 1;
  width: clamp(1px, 0.4vw, 8px);
  background: linear-gradient(to top, var(--viz-color), color-mix(in srgb, var(--viz-color) 70%, white));
  border-radius: 2px;
  will-change: height;
  flex-shrink: 0;
}

/* 小屏模式 */
.progress-row {
  position: absolute;
  bottom: 80px;
  left: 30px;
  right: 30px;
  display: flex;
  align-items: center;
  gap: 12px;
}

.progress-row .progress-bar {
  flex: 1;
  height: 8px;
  background: rgba(255, 255, 255, 0.1);
  border-radius: 4px;
  position: relative;
  cursor: pointer;
}

.progress-row .progress-fill {
  height: 100%;
  background: var(--btn-color);
  border-radius: 4px;
}

.progress-row .progress-thumb {
  position: absolute;
  top: 50%;
  width: 16px;
  height: 16px;
  background: #ffffff;
  border-radius: 50%;
  transform: translate(-50%, -50%);
  box-shadow: 0 0 8px rgba(100, 160, 255, 1);
}

.progress-row .progress-tick {
  position: absolute;
  top: 0;
  width: 1px;
  height: 100%;
  background: rgba(255, 255, 255, 0.3);
  transform: translateX(-50%);
}

.progress-row .time-label {
  flex-shrink: 0;
}

/* 控制栏 */
.controls-bar {
  position: absolute;
  bottom: 0;
  left: 0;
  right: 0;
  padding: 0 30px 30px;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  z-index: 10;
}

.controls-bar.small-screen {
  flex-direction: column;
  padding: 0 20px 20px;
  gap: 10px;
  align-items: stretch;
  justify-content: flex-end;
}

.controls-bar.small-screen .small-screen-progress {
  width: 100%;
}

.controls-bar.small-screen .ctrl-row {
  display: flex;
  justify-content: space-between;
  align-items: center;
}

.controls-bar.small-screen .ctrl-group {
  display: flex;
  justify-content: flex-start;
}

.controls-bar.small-screen .ctrl-group-right {
  display: flex;
  justify-content: flex-end;
}

/* 进度条 */
.progress-section {
  flex: 1;
  display: flex;
  align-items: center;
  gap: 10px;
  min-width: 0;
}

/* 播放控制组 */
.ctrl-group {
  display: flex;
  align-items: center;
  gap: 4px;
  flex-shrink: 0;
}

.ctrl-group-right {
  display: flex;
  align-items: center;
  gap: 4px;
  flex-shrink: 0;
}

.ctrl-btn {
  background: none;
  border: none;
  color: var(--btn-color);
  cursor: pointer;
  width: 44px;
  height: 44px;
  display: flex;
  align-items: center;
  justify-content: center;
  border-radius: 50%;
  transition: all 0.2s;
}

.ctrl-btn:hover {
  color: var(--btn-color);
  filter: brightness(1.2);
  background: color-mix(in srgb, var(--btn-color) 15%, transparent);
}

.ctrl-btn svg {
  width: 20px;
  height: 20px;
}

.ctrl-btn.play-btn {
  background: transparent;
}

.ctrl-btn.play-btn svg {
  width: 22px;
  height: 22px;
}

.time-label {
  font-size: 12px;
  color: rgba(255, 255, 255, 0.35);
  min-width: 34px;
  font-variant-numeric: tabular-nums;
  flex-shrink: 0;
}

.progress-bar {
  flex: 1;
  height: 8px;
  background: rgba(255, 255, 255, 0.1);
  border-radius: 4px;
  position: relative;
  cursor: pointer;
}

.progress-fill {
  height: 100%;
  background: var(--btn-color);
  border-radius: 4px;
}

.progress-thumb {
  position: absolute;
  top: 50%;
  width: 16px;
  height: 16px;
  background: #ffffff;
  border-radius: 50%;
  transform: translate(-50%, -50%);
  box-shadow: 0 0 8px rgba(100, 160, 255, 1);
  opacity: 1;
  z-index: 2;
}

.progress-tick {
  position: absolute;
  top: 0;
  width: 1px;
  height: 100%;
  background: rgba(255, 255, 255, 0.3);
  transform: translateX(-50%);
}

/* 音量包装 */
.volume-wrap {
  position: relative;
  flex-shrink: 0;
}

.volume-popup {
  position: absolute;
  bottom: 40px;
  left: 50%;
  transform: translateX(-50%);
  background: rgba(15, 20, 40, 0.95);
  backdrop-filter: blur(5px);
  border: 1px solid rgba(255, 255, 255, 0.1);
  border-radius: 10px;
  padding: 14px 10px;
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 8px;
  box-shadow: 0 4px 20px rgba(0, 0, 0, 0.4);
  z-index: 200;
}

.vol-track {
  width: 6px;
  height: 80px;
  background: rgba(255, 255, 255, 0.1);
  border-radius: 3px;
  position: relative;
  cursor: pointer;
}

.vol-fill {
  position: absolute;
  bottom: 0;
  left: 0;
  right: 0;
  background: linear-gradient(to top, #4a90d9, #74b9ff);
  border-radius: 3px;
}

.vol-slider {
  -webkit-appearance: none;
  writing-mode: vertical-lr;
  direction: rtl;
  width: 6px;
  height: 80px;
  background: transparent;
  cursor: pointer;
  position: absolute;
  top: 14px;
  left: 50%;
  transform: translateX(-50%);
  opacity: 0;
}

.vol-slider::-webkit-slider-thumb {
  -webkit-appearance: none;
  width: 14px;
  height: 14px;
  background: #ffffff;
  border-radius: 50%;
  box-shadow: 0 0 6px rgba(100, 160, 255, 0.8);
}

/* 图标按钮 */
.icon-btn {
  display: flex;
  align-items: center;
  justify-content: center;
  background: none;
  border: none;
  color: var(--btn-color);
  cursor: pointer;
  padding: 6px;
  border-radius: 6px;
  transition: all 0.2s;
  flex-shrink: 0;
}

.icon-btn:hover {
  color: var(--btn-color);
  filter: brightness(1.2);
  background: color-mix(in srgb, var(--btn-color) 15%, transparent);
}

.icon-btn.active {
  color: var(--btn-color);
  filter: brightness(1.1);
}

.icon-btn svg {
  width: 20px;
  height: 20px;
}

/* 播放模式按钮 */
.mode-btn {
  flex-shrink: 0;
}

.mode-btn svg {
  width: 20px;
  height: 20px;
}
</style>
