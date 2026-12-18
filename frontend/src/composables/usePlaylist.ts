import { ref, computed } from 'vue'
import { getPlayModeDB, setPlayModeDB } from './useStorage'

export interface MediaFile {
  path: string
  name: string
  lyricPath?: string
  backgroundPath?: string
  coverPath?: string
  artist?: string
  title?: string
  [key: string]: any
}

export function usePlaylist() {
  const playlist = ref<MediaFile[]>([])
  const currentIndex = ref(0)

  const playMode = ref<'sequence' | 'loop' | 'random'>('sequence')
  const playModeTitle = computed(() => {
    return playMode.value === 'sequence' ? '顺序播放' : playMode.value === 'loop' ? '单曲循环' : '随机播放'
  })

  const currentTrack = computed(() => {
    return playlist.value[currentIndex.value] ?? { name: '未选择', path: '', size: '' }
  })

  function selectTrack(index: number) {
    currentIndex.value = index
    return index
  }

  function prevTrack(): number {
    const len = playlist.value.length
    if (len === 0) return -1
    currentIndex.value = (currentIndex.value - 1 + len) % len
    return currentIndex.value
  }

  function nextTrack(): number {
    const len = playlist.value.length
    if (len === 0) return -1

    if (playMode.value === 'loop') {
      return currentIndex.value
    }

    if (playMode.value === 'random') {
      if (len === 1) return currentIndex.value
      let nextIdx: number
      do {
        nextIdx = Math.floor(Math.random() * len)
      } while (nextIdx === currentIndex.value)
      currentIndex.value = nextIdx
      return nextIdx
    }

    currentIndex.value = (currentIndex.value + 1) % len
    return currentIndex.value
  }

  function togglePlayMode() {
    const modes: Array<'sequence' | 'loop' | 'random'> = ['sequence', 'loop', 'random']
    const idx = modes.indexOf(playMode.value)
    playMode.value = modes[(idx + 1) % modes.length]
    void setPlayModeDB(playMode.value).catch(() => {})
  }

  async function initPlayMode() {
    playMode.value = await getPlayModeDB()
  }

  function setPlaylist(files: MediaFile[]) {
    playlist.value = files
  }

  function clearPlaylist() {
    playlist.value = []
    currentIndex.value = 0
  }

  return {
    playlist,
    currentIndex,
    playMode,
    playModeTitle,
    currentTrack,
    selectTrack,
    prevTrack,
    nextTrack,
    togglePlayMode,
    initPlayMode,
    setPlaylist,
    clearPlaylist
  }
}
