// IndexedDB storage helper
const DB_NAME = 'my_music_db'
const STORE_NAME = 'settings'

const DB_KEY = 'my_music_home'
const DB_KEY_ALWAYS_ON_TOP = 'my_music_always_on_top'
const DB_KEY_PLAY_STATE = 'my_music_play_state'
const DB_KEY_VOLUME = 'my_music_volume'
const DB_KEY_PLAY_MODE = 'my_music_play_mode'
const DB_KEY_VIDEO_RESOLUTIONS = 'my_music_video_resolutions'
const DB_KEY_WINDOW_STATE = 'my_music_window_state'

// 主题颜色统一由 Go 侧 settings.json 管理（见 useTheme），IndexedDB 只存运行时状态。
let dbInstance: IDBDatabase | null = null
// 缓存 in-flight 的 open：onMounted 里多个 await 会同时调用 openDB，
// 原实现会发起多次 indexedDB.open。
let dbOpening: Promise<IDBDatabase> | null = null

export function openDB(): Promise<IDBDatabase> {
  if (dbInstance) return Promise.resolve(dbInstance)
  if (dbOpening) return dbOpening
  dbOpening = new Promise((resolve, reject) => {
    const request = indexedDB.open(DB_NAME, 1)
    request.onerror = () => { dbOpening = null; reject(request.error) }
    request.onsuccess = () => {
      dbInstance = request.result
      dbOpening = null
      resolve(request.result)
    }
    request.onupgradeneeded = (event) => {
      const db = (event.target as IDBOpenDBRequest).result
      if (!db.objectStoreNames.contains(STORE_NAME)) {
        db.createObjectStore(STORE_NAME)
      }
    }
  })
  return dbOpening
}

export async function dbGet<T>(key: string, defaultValue: T): Promise<T> {
  const db = await openDB()
  return new Promise((resolve, reject) => {
    const tx = db.transaction(STORE_NAME, 'readonly')
    const store = tx.objectStore(STORE_NAME)
    const request = store.get(key)
    request.onerror = () => reject(request.error)
    request.onsuccess = () => resolve((request.result as T) ?? defaultValue)
  })
}

export async function dbSet<T>(key: string, value: T): Promise<void> {
  const db = await openDB()
  return new Promise((resolve, reject) => {
    const tx = db.transaction(STORE_NAME, 'readwrite')
    const store = tx.objectStore(STORE_NAME)
    store.put(value, key)
    // request.onsuccess 只代表请求成功入队；事务 oncomplete 才是真正落盘。
    // 退出前保存播放状态依赖这个 Promise 判断"写完"，用 oncomplete 才不会丢状态。
    tx.oncomplete = () => resolve()
    tx.onerror = () => reject(tx.error)
    tx.onabort = () => reject(tx.error ?? new Error('IndexedDB transaction aborted'))
  })
}

// Music directory
export async function getMusicDir(): Promise<string> {
  return dbGet(DB_KEY, '')
}

export async function setMusicDir(path: string): Promise<void> {
  return dbSet(DB_KEY, path)
}

// Always on top
export async function getAlwaysOnTop(): Promise<boolean> {
  return dbGet(DB_KEY_ALWAYS_ON_TOP, false)
}

export async function setAlwaysOnTopState(onTop: boolean): Promise<void> {
  return dbSet(DB_KEY_ALWAYS_ON_TOP, onTop)
}

// Play state
interface PlayState {
  musicDir: string
  currentIndex: number
  currentTime: number
  isPlaying: boolean
}

export async function getPlayState(): Promise<PlayState | null> {
  return dbGet(DB_KEY_PLAY_STATE, null)
}

export async function setPlayState(state: PlayState): Promise<void> {
  return dbSet(DB_KEY_PLAY_STATE, state)
}

// Volume
export async function getVolume(): Promise<number> {
  return dbGet(DB_KEY_VOLUME, 100)
}

export async function setVolumeDB(vol: number): Promise<void> {
  return dbSet(DB_KEY_VOLUME, vol)
}

// Play mode
export async function getPlayModeDB(): Promise<'sequence' | 'loop' | 'random'> {
  return dbGet(DB_KEY_PLAY_MODE, 'sequence')
}

export async function setPlayModeDB(mode: 'sequence' | 'loop' | 'random'): Promise<void> {
  return dbSet(DB_KEY_PLAY_MODE, mode)
}

// Video resolutions
export async function getVideoResolutions(): Promise<Record<string, string>> {
  return dbGet(DB_KEY_VIDEO_RESOLUTIONS, {})
}

export async function setVideoResolution(path: string, resolution: string): Promise<void> {
  const resolutions = await getVideoResolutions()
  resolutions[path] = resolution
  return dbSet(DB_KEY_VIDEO_RESOLUTIONS, resolutions)
}

// Window state
interface WindowState {
  x: number
  y: number
  width: number
  height: number
}

export async function getWindowState(): Promise<WindowState | null> {
  return dbGet(DB_KEY_WINDOW_STATE, null)
}

export async function setWindowState(state: WindowState): Promise<void> {
  return dbSet(DB_KEY_WINDOW_STATE, state)
}
