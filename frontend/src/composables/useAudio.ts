import { ref } from 'vue'
import { getVolume, setVolumeDB } from './useStorage'

export interface AudioCallbacks {
  onLoadedMetadata?: (duration: number) => void
  onTimeUpdate?: (time: number) => void
  onEnded?: () => void
  onPlay?: () => void
  onPause?: () => void
  onError?: (msg: string) => void
  onDurationChange?: (duration: number) => void
}

export function useAudio(callbacks: AudioCallbacks = {}) {
  // Playback state
  const isPlaying = ref(false)
  const currentTime = ref(0)
  const duration = ref(0)
  const volume = ref(100)
  const isAudioLoading = ref(false)

  // Audio element
  const audio = new Audio()
  audio.crossOrigin = 'anonymous'

  // Stream URL
  const streamUrl = ref('')

  // 主动清空音源时不弹错误提示；加载超时兜底保证 isAudioLoading 能复位。
  let intentionalClear = false
  let loadTimeout: ReturnType<typeof setTimeout> | null = null

  function clearLoadTimeout() {
    if (loadTimeout !== null) {
      clearTimeout(loadTimeout)
      loadTimeout = null
    }
  }

  // Audio events
  audio.addEventListener('loadedmetadata', () => {
    clearLoadTimeout()
    isAudioLoading.value = false
    duration.value = audio.duration
    callbacks.onLoadedMetadata?.(audio.duration)
  })

  audio.addEventListener('timeupdate', () => {
    currentTime.value = audio.currentTime
    callbacks.onTimeUpdate?.(audio.currentTime)
  })

  audio.addEventListener('ended', () => {
    callbacks.onEnded?.()
  })

  audio.addEventListener('play', () => {
    isPlaying.value = true
    callbacks.onPlay?.()
  })

  audio.addEventListener('pause', () => {
    isPlaying.value = false
    callbacks.onPause?.()
  })

  audio.addEventListener('error', () => {
    clearLoadTimeout()
    isAudioLoading.value = false
    if (intentionalClear || !audio.src) {
      intentionalClear = false
      return
    }
    // 真正加载失败要上报，App.vue 里的失败提示才不会成为死代码。
    callbacks.onError?.('音频加载失败')
  })

  // Set stream URL
  function setStreamUrl(url: string) {
    streamUrl.value = url
  }

  // Load track
  function loadTrack(trackPath: string) {
    if (!streamUrl.value) return
    clearLoadTimeout()
    intentionalClear = false
    isAudioLoading.value = true
    const src = `${streamUrl.value}?path=${encodeURIComponent(trackPath)}`
    audio.src = src
    audio.load()
    currentTime.value = 0
    duration.value = 0
    // 某些损坏文件既不触发 loadedmetadata 也不触发 error，超时后复位并提示。
    loadTimeout = setTimeout(() => {
      loadTimeout = null
      if (isAudioLoading.value) {
        isAudioLoading.value = false
        callbacks.onError?.('音频加载超时')
      }
    }, 8000)
  }

  // Playback controls
  function play() {
    audio.play().catch((e: Error) => console.error('play error:', e))
  }

  function pause() {
    audio.pause()
  }

  function togglePlay() {
    if (isPlaying.value) {
      pause()
    } else {
      play()
    }
  }

  function seek(time: number) {
    audio.currentTime = time
    currentTime.value = time
  }

  function setVolume(vol: number) {
    volume.value = vol
    audio.volume = vol / 100
    void setVolumeDB(vol).catch(() => {})
  }

  function toggleMute() {
    volume.value = volume.value > 0 ? 0 : 100
    audio.volume = volume.value / 100
    void setVolumeDB(volume.value).catch(() => {})
  }

  // Initialize volume from storage
  async function initVolume() {
    const saved = await getVolume()
    volume.value = saved
    audio.volume = saved / 100
  }

  // Pause and clear
  function pauseAndClear() {
    clearLoadTimeout()
    intentionalClear = true
    audio.pause()
    audio.src = ''
    isPlaying.value = false
    currentTime.value = 0
    duration.value = 0
  }

  function cleanup() {
    pauseAndClear()
  }

  return {
    audio,
    isPlaying,
    currentTime,
    duration,
    volume,
    isAudioLoading,
    streamUrl,
    setStreamUrl,
    loadTrack,
    play,
    pause,
    togglePlay,
    seek,
    setVolume,
    toggleMute,
    initVolume,
    pauseAndClear,
    cleanup
  }
}
