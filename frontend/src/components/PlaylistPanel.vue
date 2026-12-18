<script lang="ts" setup>
import { ref, computed, watch, onUnmounted, reactive, nextTick } from 'vue'
import { App } from '../../bindings/my_music'

interface Track {
  name: string
  path: string
  size: string
  quality: string
  artist: string
  title: string
  lyricPath: string
  backgroundPath: string
  coverPath: string
}

interface OnlineSong {
  id: number
  name: string
  artist: string
  album: string
  duration: number
  source: string
}

const props = defineProps<{
  playlist: Track[]
  currentIndex: number
  isPlaying: boolean
  embeddedLyricPaths?: Set<string>
  isSmallScreen?: boolean
  musicDir?: string
}>()

const emit = defineEmits<{
  select: [index: number]
  refresh: []
  notify: [message: string, type: 'success' | 'error']
  downloaded: [filePath: string]
}>()

// ============== 本地列表搜索（带防抖） ==============
const searchQuery = ref('')
const debouncedQuery = ref('')
let searchTimer: ReturnType<typeof setTimeout> | null = null
const audioExtRegex = /\.[^.]+$/

watch(searchQuery, (val) => {
  if (searchTimer) clearTimeout(searchTimer)
  searchTimer = setTimeout(() => {
    debouncedQuery.value = val
  }, 150)
})

onUnmounted(() => {
  if (searchTimer) clearTimeout(searchTimer)
})

// 当前曲目路径：搜索过滤后 index 是过滤后下标，不能与原始 currentIndex 直接比较，
// 用 path 判断才不会把播放指示器标到别的歌上。
const currentPath = computed(() => props.playlist[props.currentIndex]?.path ?? '')

// 过滤后的播放列表
const filteredPlaylist = computed(() => {
  if (!debouncedQuery.value.trim()) return props.playlist
  const keyword = debouncedQuery.value.toLowerCase()
  return props.playlist.filter(file => file.name.toLowerCase().includes(keyword))
})

// 获取过滤后列表中每个元素在原始列表中的索引
function selectTrack(index: number) {
  // 如果有搜索，使用 filteredPlaylist[index] 的 path 在原始 playlist 中找索引
  if (debouncedQuery.value.trim() && filteredPlaylist.value[index]) {
    const selectedPath = filteredPlaylist.value[index].path
    const originalIndex = props.playlist.findIndex(f => f.path === selectedPath)
    if (originalIndex !== -1) {
      emit('select', originalIndex)
      return
    }
  }
  emit('select', index)
}

// ============== 网络歌曲搜索与下载 ==============
const mode = ref<'local' | 'online'>('local')
const onlineKeyword = ref('')
const onlineSongs = ref<OnlineSong[]>([])
const onlineLoading = ref(false)
const onlineSearched = ref(false)
const onlineError = ref('')
const onlineInputRef = ref<HTMLInputElement | null>(null)
const downloadState = reactive<Record<string, 'downloading' | 'done'>>({})

function toggleOnlineMode() {
  mode.value = mode.value === 'online' ? 'local' : 'online'
  if (mode.value === 'online') {
    void nextTick(() => onlineInputRef.value?.focus())
  }
}

async function searchOnline() {
  const kw = onlineKeyword.value.trim()
  if (!kw) {
    emit('notify', '请输入搜索关键词', 'error')
    return
  }
  if (onlineLoading.value) return

  onlineLoading.value = true
  onlineError.value = ''
  onlineSearched.value = false
  try {
    const results = await App.SearchOnlineMusic(kw)
    onlineSongs.value = (results ?? []) as OnlineSong[]
    onlineSearched.value = true
  } catch (e: any) {
    onlineSongs.value = []
    onlineSearched.value = true
    onlineError.value = '搜索失败: ' + (e?.message || String(e) || '未知错误')
  } finally {
    onlineLoading.value = false
  }
}

function songKey(song: OnlineSong): string {
  return `${song.source}:${song.id}`
}

function downloadLabel(song: OnlineSong): string {
  const st = downloadState[songKey(song)]
  if (st === 'downloading') return '下载中...'
  if (st === 'done') return '已下载'
  return '下载'
}

async function downloadSong(song: OnlineSong) {
  const key = songKey(song)
  if (downloadState[key] === 'downloading') return
  if (!props.musicDir) {
    emit('notify', '请先设置音乐文件夹', 'error')
    return
  }

  downloadState[key] = 'downloading'
  try {
    const result = await App.DownloadOnlineMusic(
      song.id,
      song.source,
      song.name,
      song.artist,
      props.musicDir
    )
    downloadState[key] = 'done'
    emit('notify', `下载成功: ${result.fileName || song.name}`, 'success')
    emit('downloaded', result.filePath || '')
  } catch (e: any) {
    delete downloadState[key]
    emit('notify', '下载失败: ' + (e?.message || String(e) || '未知错误'), 'error')
  }
}

function formatDuration(ms: number): string {
  if (!ms || ms <= 0) return ''
  const totalSec = Math.floor(ms / 1000)
  const m = Math.floor(totalSec / 60)
  const s = totalSec % 60
  return `${m}:${s.toString().padStart(2, '0')}`
}
</script>

<template>
  <div class="playlist-panel" :class="{ 'small-screen': isSmallScreen }">
    <div class="playlist-header">
      <span>{{ mode === 'online' ? '网络歌曲' : `播放列表 (${playlist.length})` }}</span>
      <div class="header-actions">
        <template v-if="mode === 'local'">
          <input
            type="text"
            class="playlist-search"
            v-model="searchQuery"
            placeholder="搜索歌曲..."
          />
        </template>
        <template v-else>
          <input
            ref="onlineInputRef"
            type="text"
            class="playlist-search online-search-input"
            v-model="onlineKeyword"
            placeholder="输入歌名或歌手..."
            @keyup.enter="searchOnline"
          />
          <button class="online-search-btn" @click="searchOnline" :disabled="onlineLoading">
            {{ onlineLoading ? '搜索中' : '搜索' }}
          </button>
        </template>
        <button v-if="mode === 'local'" class="refresh-btn" @click="emit('refresh')" title="刷新列表">
          &#128260;
        </button>
        <button
          class="online-toggle-btn"
          :class="{ active: mode === 'online' }"
          @click="toggleOnlineMode"
          :title="mode === 'online' ? '返回播放列表' : '搜索网络歌曲'"
        >
          <svg viewBox="0 0 24 24" fill="currentColor" width="13" height="13">
            <path d="M15.5 14h-.79l-.28-.27A6.47 6.47 0 0 0 16 9.5 6.5 6.5 0 1 0 9.5 16c1.61 0 3.09-.59 4.23-1.57l.27.28v.79l5 4.99L20.49 19l-4.99-5zm-6 0C7.01 14 5 11.99 5 9.5S7.01 5 9.5 5 14 7.01 14 9.5 11.99 14 9.5 14z"/>
          </svg>
          <span>{{ mode === 'online' ? '返回列表' : '搜网络' }}</span>
        </button>
      </div>
    </div>

    <!-- 本地播放列表 -->
    <div class="playlist-content" v-if="mode === 'local'">
      <div
        v-for="(file, index) in filteredPlaylist"
        :key="file.path"
        class="playlist-item"
        :class="{ playing: file.path === currentPath && isPlaying }"
        @click="selectTrack(index)"
      >
        <div class="item-info">
          <span class="item-name">{{ file.name.replace(audioExtRegex, '') }}</span>
          <div class="item-meta" v-if="!isSmallScreen">
            <span class="item-size">{{ file.size }}</span>
            <span class="quality-badge" :class="'quality-' + file.quality">{{ file.quality }}</span>
            <span class="lyric-badge lyric-badge-embed" v-if="embeddedLyricPaths?.has(file.path)">嵌</span>
            <span class="lyric-badge" v-else-if="file.lyricPath">词</span>
            <span class="cover-badge" v-if="file.coverPath">图</span>
          </div>
        </div>
        <div class="playing-indicator" v-if="file.path === currentPath && isPlaying">
          <span></span><span></span><span></span>
        </div>
      </div>
      <div v-if="playlist.length === 0" class="empty-tip">
        未找到音乐文件
      </div>
      <div v-else-if="filteredPlaylist.length === 0 && searchQuery" class="empty-tip">
        未找到匹配的歌曲
      </div>
    </div>

    <!-- 网络歌曲搜索结果 -->
    <div class="playlist-content" v-else>
      <div v-if="onlineLoading" class="empty-tip online-span">正在搜索网络歌曲...</div>
      <div v-else-if="onlineError" class="empty-tip online-span error">{{ onlineError }}</div>
      <div v-else-if="!onlineSearched" class="empty-tip online-span">
        输入歌名或歌手，点击“搜索”查找网络歌曲
      </div>
      <div v-else-if="onlineSongs.length === 0" class="empty-tip online-span">未找到相关歌曲</div>
      <template v-else>
        <div
          v-for="song in onlineSongs"
          :key="songKey(song)"
          class="playlist-item online-item"
        >
          <div class="item-info online-info">
            <span class="item-name online-song-name" :title="song.name">{{ song.name }}</span>
            <div class="item-meta online-meta">
              <span class="online-artist" :title="song.artist">{{ song.artist || '未知歌手' }}</span>
              <span class="item-size">{{ formatDuration(song.duration) }}</span>
            </div>
          </div>
          <button
            class="download-link"
            :class="{
              done: downloadState[songKey(song)] === 'done',
              busy: downloadState[songKey(song)] === 'downloading'
            }"
            :disabled="downloadState[songKey(song)] === 'downloading'"
            :title="downloadState[songKey(song)] === 'done' ? '已下载到音乐目录' : `下载到 ${musicDir || '音乐目录'}`"
            @click.stop="downloadSong(song)"
          >
            <svg viewBox="0 0 24 24" fill="currentColor" width="13" height="13">
              <path d="M19 9h-4V3H9v6H5l7 7 7-7zM5 18v2h14v-2H5z"/>
            </svg>
            <span>{{ downloadLabel(song) }}</span>
          </button>
        </div>
      </template>
    </div>
  </div>
</template>

<style scoped>
.playlist-panel {
  position: absolute;
  top: 30px;
  left: 0;
  right: 0;
  bottom: 75px;
  background: rgba(10, 15, 30, 0.8);
  backdrop-filter: blur(8px);
  border-left: 1px solid rgba(255, 255, 255, 0.08);
  display: flex;
  flex-direction: column;
  z-index: 100;
}

.playlist-header {
  display: flex;
  justify-content: space-between;
  align-items: center;
  padding: 10px 20px;
  border-bottom: 1px solid rgba(255, 255, 255, 0.08);
  font-size: 15px;
  font-weight: 600;
  color: rgba(255, 255, 255, 0.9);
  gap: 12px;
}

.header-actions {
  display: flex;
  align-items: center;
  gap: 8px;
}

.refresh-btn {
  background: rgba(255, 255, 255, 0.1);
  border: 1px solid rgba(255, 255, 255, 0.15);
  border-radius: 6px;
  padding: 5px 8px;
  color: rgba(255, 255, 255, 0.7);
  cursor: pointer;
  font-size: 14px;
  transition: all 0.2s;
}

.refresh-btn:hover {
  background: rgba(255, 255, 255, 0.2);
  color: rgba(255, 255, 255, 0.9);
}

.online-toggle-btn {
  display: flex;
  align-items: center;
  gap: 4px;
  background: rgba(255, 255, 255, 0.1);
  border: 1px solid rgba(255, 255, 255, 0.15);
  border-radius: 6px;
  padding: 5px 10px;
  color: rgba(255, 255, 255, 0.75);
  cursor: pointer;
  font-size: 12px;
  line-height: 1.2;
  transition: all 0.2s;
}

.online-toggle-btn:hover {
  background: rgba(255, 255, 255, 0.2);
  color: rgba(255, 255, 255, 0.95);
}

.online-toggle-btn.active {
  background: rgba(74, 144, 217, 0.3);
  border-color: rgba(74, 144, 217, 0.65);
  color: #fff;
}

.online-search-btn {
  background: rgba(74, 144, 217, 0.3);
  border: 1px solid rgba(74, 144, 217, 0.6);
  border-radius: 6px;
  padding: 6px 14px;
  color: rgba(255, 255, 255, 0.9);
  cursor: pointer;
  font-size: 13px;
  transition: all 0.2s;
}

.online-search-btn:hover:not(:disabled) {
  background: rgba(74, 144, 217, 0.5);
}

.online-search-btn:disabled {
  opacity: 0.6;
  cursor: default;
}

.playlist-search {
  background: rgba(255, 255, 255, 0.1);
  border: 1px solid rgba(255, 255, 255, 0.15);
  border-radius: 6px;
  padding: 6px 12px;
  color: rgba(255, 255, 255, 0.9);
  font-size: 13px;
  width: 160px;
  outline: none;
  transition: border-color 0.2s;
}

.playlist-search:focus {
  border-color: rgba(74, 144, 217, 0.6);
}

.playlist-search::placeholder {
  color: rgba(255, 255, 255, 0.4);
}

.online-search-input {
  width: 200px;
}

.playlist-content {
  flex: 1;
  overflow-y: auto;
  padding: 8px;
  display: grid;
  grid-template-columns: repeat(v-bind(isSmallScreen ? 1 : 2), 1fr);
  gap: 8px;
  align-content: start;
}

.playlist-item {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 8px 10px;
  border-radius: 8px;
  cursor: pointer;
  transition: all 0.15s;
}

.playlist-item:hover {
  background: rgba(255, 255, 255, 0.08);
}

.playlist-item.playing {
  background: rgba(74, 144, 217, 0.2);
}

.item-info {
  display: flex;
  flex-direction: row;
  align-items: center;
  gap: 8px;
  overflow: hidden;
  min-width: 0;
}

.item-name {
  font-size: 13px;
  color: rgba(255, 255, 255, 0.8);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
  max-width: 280px;
}

/* 小屏模式：歌曲名最大250px */
.playlist-panel.small-screen .item-name {
  max-width: 250px;
}

/* 小屏模式：收紧头部控件，避免网络搜索栏溢出 */
.playlist-panel.small-screen .playlist-header {
  padding: 8px 10px;
  gap: 6px;
  font-size: 13px;
}

.playlist-panel.small-screen .online-search-input {
  width: 110px;
}

.playlist-panel.small-screen .online-search-btn {
  padding: 5px 8px;
  font-size: 12px;
}

.playlist-panel.small-screen .online-toggle-btn {
  padding: 5px 7px;
}

.playlist-panel.small-screen .online-toggle-btn span {
  display: none;
}

.item-size {
  font-size: 11px;
  color: rgba(255, 255, 255, 0.3);
}

.item-meta {
  display: flex;
  align-items: center;
  gap: 6px;
  flex-shrink: 0;
}

/* 网络歌曲条目 */
.online-item {
  cursor: default;
  align-items: center;
  gap: 8px;
}

.online-info {
  flex-direction: column;
  align-items: flex-start;
  gap: 3px;
  flex: 1;
}

.online-song-name {
  max-width: 300px;
}

.online-meta {
  max-width: 300px;
  overflow: hidden;
}

.online-artist {
  font-size: 11px;
  color: rgba(255, 255, 255, 0.45);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
  max-width: 220px;
}

.download-link {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  flex-shrink: 0;
  background: rgba(116, 185, 255, 0.15);
  border: 1px solid rgba(116, 185, 255, 0.35);
  border-radius: 6px;
  padding: 4px 8px;
  color: #74b9ff;
  cursor: pointer;
  font-size: 12px;
  text-decoration: underline;
  text-underline-offset: 2px;
  transition: all 0.2s;
}

.download-link:hover:not(:disabled) {
  background: rgba(116, 185, 255, 0.28);
  color: #a8d4ff;
}

.download-link.busy {
  opacity: 0.7;
  cursor: default;
  text-decoration: none;
}

.download-link.done {
  color: #a8e6cf;
  background: rgba(168, 230, 207, 0.15);
  border-color: rgba(168, 230, 207, 0.3);
  text-decoration: none;
}

.lyric-badge {
  font-size: 10px;
  color: #74b9ff;
  background: rgba(116, 185, 255, 0.15);
  padding: 1px 5px;
  border-radius: 3px;
  font-weight: 600;
}

.lyric-badge-embed {
  color: #a8e6cf;
  background: rgba(168, 230, 207, 0.15);
}

.cover-badge {
  font-size: 10px;
  color: #ff9f43;
  background: rgba(255, 159, 67, 0.15);
  padding: 1px 5px;
  border-radius: 3px;
  font-weight: 600;
}

.quality-badge {
  font-size: 10px;
  padding: 1px 5px;
  border-radius: 3px;
  font-weight: 600;
}

.quality-badge.quality-流畅 {
  color: #a0a0a0;
  background: rgba(160, 160, 160, 0.15);
}

.quality-badge.quality-高清 {
  color: #74b9ff;
  background: rgba(116, 185, 255, 0.15);
}

.quality-badge.quality-超清 {
  color: #a8e6cf;
  background: rgba(168, 230, 207, 0.15);
}

.quality-badge.quality-无损 {
  color: #ff9f43;
  background: rgba(255, 159, 67, 0.15);
}

.playing-indicator {
  display: flex;
  align-items: flex-end;
  gap: 2px;
  height: 16px;
}

.playing-indicator span {
  width: 3px;
  background: #74b9ff;
  border-radius: 1px;
}

.playing-indicator span:nth-child(1) { height: 6px; }
.playing-indicator span:nth-child(2) { height: 12px; }
.playing-indicator span:nth-child(3) { height: 8px; }

@keyframes blink {
  0%, 100% { opacity: 0.3; }
  50% { opacity: 1; }
}

.empty-tip {
  text-align: center;
  padding: 40px;
  font-size: 13px;
  color: rgba(255, 255, 255, 0.3);
}

.empty-tip.online-span {
  grid-column: 1 / -1;
}

.empty-tip.error {
  color: #ff7675;
}
</style>
