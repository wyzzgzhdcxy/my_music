<script lang="ts" setup>
import { computed } from 'vue'

const props = defineProps<{
  bgColor: string
  btnColor: string
  vizColor: string
  lyricColor: string
  titleColor: string
  titlebarColor: string
  lyricsColor: string
  bgImageEnabled: boolean
  isSmallScreen: boolean
  isMiniMode: boolean
  alwaysOnTop: boolean
}>()

const emit = defineEmits<{
  selectFolder: []
  selectBgImage: []
  toggleBgImageEnabled: []
  clearCache: []
  openCacheFolder: []
  toggleSmallScreen: []
  toggleMiniMode: []
  toggleAlwaysOnTop: []
  'update:bgColor': [color: string]
  'update:btnColor': [color: string]
  'update:vizColor': [color: string]
  'update:lyricColor': [color: string]
  'update:titleColor': [color: string]
  'update:titlebarColor': [color: string]
  'update:lyricsColor': [color: string]
}>()

type ColorKey = 'bgColor' | 'btnColor' | 'vizColor' | 'lyricColor' | 'titleColor' | 'titlebarColor' | 'lyricsColor'
type MenuAction = { icon: string; label: string; active?: boolean; action: () => void }

// 统一的线性图标，替代各平台渲染不一致的 emoji
const icons: Record<string, string[]> = {
  folder: ['M3 7.5A1.5 1.5 0 0 1 4.5 6h4l2 2h9A1.5 1.5 0 0 1 21 9.5v8A1.5 1.5 0 0 1 19.5 19h-15A1.5 1.5 0 0 1 3 17.5z'],
  image: ['M3 5.5h18v13H3z', 'M3 15l4.5-4.5 3.5 3.5 3-3 7 7', 'M8.5 9.5h.01'],
  screen: ['M4 5h16v11H4z', 'M9 20h6', 'M12 16v4'],
  mini: ['M3 5h18v14H3z', 'M12 12h7v5h-7z'],
  pin: ['M9 3h6l-1 6 3 3v2H7v-2l3-3z', 'M12 14v7'],
  trash: ['M4 7h16', 'M9 7V4h6v3', 'M6 7l1 13h10l1-13', 'M10 11v5', 'M14 11v5'],
  sparkle: ['M12 3l1.8 5.2L19 10l-5.2 1.8L12 17l-1.8-5.2L5 10l5.2-1.8z'],
  check: ['M5 12l4 4L19 7']
}

const colorItems: { key: ColorKey; label: string }[] = [
  { key: 'bgColor', label: '背景' },
  { key: 'btnColor', label: '按钮' },
  { key: 'vizColor', label: '音浪' },
  { key: 'lyricColor', label: '歌词高亮' },
  { key: 'titleColor', label: '歌名' },
  { key: 'titlebarColor', label: '标题栏' },
  { key: 'lyricsColor', label: '歌词' }
]

const fileItems = computed<MenuAction[]>(() => [
  { icon: 'folder', label: '选择音乐目录', action: () => emit('selectFolder') }
])

const windowItems = computed<MenuAction[]>(() => {
  const list: MenuAction[] = [
    {
      icon: 'screen',
      label: props.isSmallScreen ? '退出小屏' : '小屏模式',
      active: props.isSmallScreen,
      action: () => emit('toggleSmallScreen')
    }
  ]
  if (!props.isSmallScreen) {
    list.push({
      icon: 'mini',
      label: props.isMiniMode ? '退出迷你模式' : '迷你模式',
      active: props.isMiniMode,
      action: () => emit('toggleMiniMode')
    })
  }
  list.push({
    icon: 'pin',
    label: props.alwaysOnTop ? '取消置顶' : '窗口置顶',
    active: props.alwaysOnTop,
    action: () => emit('toggleAlwaysOnTop')
  })
  return list
})

const maintainItems: MenuAction[] = [
  { icon: 'trash', label: '清空缓存', action: () => emit('clearCache') },
  { icon: 'folder', label: '打开缓存文件夹', action: () => emit('openCacheFolder') }
]

function colorOf(key: ColorKey): string {
  return props[key]
}

// 默认设置里有 rgba() 半透明色，type=color 只认 #rrggbb，这里做一次归一化，
// 避免打开取色器时直接跳成黑色。
function hexText(color: string): string {
  if (/^#[0-9a-fA-F]{3}$/.test(color)) {
    return '#' + color.slice(1).split('').map(c => c + c).join('').toUpperCase()
  }
  if (color.startsWith('#')) return color.toUpperCase()
  const m = color.match(/rgba?\(\s*(\d+)[,\s]+(\d+)[,\s]+(\d+)/)
  if (!m) return color.toUpperCase()
  return '#' + m.slice(1, 4).map(n => Number(n).toString(16).padStart(2, '0')).join('').toUpperCase()
}

// 宽格里额外展示色值；半透明色标出透明度，避免被误读成不透明色
function colorText(color: string): string {
  const m = color.match(/rgba\([^)]*?,\s*([\d.]+)\s*\)/)
  if (m && Number(m[1]) < 1) return `${hexText(color)} · ${Math.round(Number(m[1]) * 100)}%`
  return hexText(color)
}

function colorInputValue(color: string): string {
  const hex = hexText(color)
  return /^#[0-9A-F]{6}$/.test(hex) ? hex : '#000000'
}

// defineEmits 的重载形式不接受拼接出的事件名，做一次窄范围断言
const colorEmit = emit as unknown as (event: `update:${ColorKey}`, color: string) => void
function handleColorChange(key: ColorKey, e: Event) {
  colorEmit(`update:${key}`, (e.target as HTMLInputElement).value)
}
</script>

<template>
  <div class="menu-panel" @click.stop>
    <div class="menu-header">
      <span class="header-mark"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"><path v-for="(d, i) in icons.sparkle" :key="i" :d="d" /></svg></span>
      <div class="header-text">
        <div class="header-title">设置</div>
        <div class="header-subtitle">个性化你的音乐盒</div>
      </div>
    </div>

    <div class="menu-group">
      <div class="group-title">文件</div>
      <div v-for="item in fileItems" :key="item.label" class="menu-item" role="menuitem" @click="item.action">
        <span class="menu-icon"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"><path v-for="(d, i) in icons[item.icon] || []" :key="i" :d="d" /></svg></span>
        <span class="menu-label">{{ item.label }}</span>
      </div>
      <div class="menu-item" role="menuitem" @click="emit('selectBgImage')">
        <span class="menu-icon"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"><path v-for="(d, i) in icons.image" :key="i" :d="d" /></svg></span>
        <span class="menu-label">背景图片</span>
        <span class="bg-toggle" :class="{ enabled: bgImageEnabled }" role="switch" :aria-checked="bgImageEnabled" @click.stop="emit('toggleBgImageEnabled')"></span>
      </div>
    </div>

    <div class="menu-divider"></div>

    <div class="menu-group">
      <div class="group-title">外观 · 颜色</div>
      <div class="color-grid">
        <label
          v-for="(item, index) in colorItems"
          :key="item.key"
          class="color-cell"
          :class="{ 'span-2': index === colorItems.length - 1 && colorItems.length % 2 === 1 }"
          :title="item.label"
        >
          <span class="color-dot" :style="{ backgroundColor: colorOf(item.key) }"></span>
          <span class="color-name">{{ item.label }}</span>
          <span class="color-hex">{{ colorText(colorOf(item.key)) }}</span>
          <input
            type="color"
            class="hidden-color-input"
            :value="colorInputValue(colorOf(item.key))"
            @input="handleColorChange(item.key, $event)"
          />
        </label>
      </div>
    </div>

    <div class="menu-divider"></div>

    <div class="menu-group">
      <div class="group-title">窗口</div>
      <div v-for="item in windowItems" :key="item.label" class="menu-item" :class="{ active: item.active }" role="menuitem" @click="item.action">
        <span class="menu-icon"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"><path v-for="(d, i) in icons[item.icon] || []" :key="i" :d="d" /></svg></span>
        <span class="menu-label">{{ item.label }}</span>
        <svg v-if="item.active" class="item-check" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path v-for="(d, i) in icons.check" :key="i" :d="d" /></svg>
      </div>
    </div>

    <div class="menu-divider"></div>

    <div class="menu-group">
      <div class="group-title">维护</div>
      <div v-for="item in maintainItems" :key="item.label" class="menu-item" role="menuitem" @click="item.action">
        <span class="menu-icon"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"><path v-for="(d, i) in icons[item.icon] || []" :key="i" :d="d" /></svg></span>
        <span class="menu-label">{{ item.label }}</span>
      </div>
    </div>
  </div>
</template>

<style scoped>
.menu-panel {
  position: absolute;
  top: 38px;
  right: 8px;
  width: 268px;
  max-height: calc(100vh - 52px);
  overflow-y: auto;
  padding: 8px;
  box-sizing: border-box;
  z-index: 1001;
  background: linear-gradient(160deg, rgba(28, 35, 55, 0.96), rgba(11, 15, 27, 0.97));
  backdrop-filter: blur(24px) saturate(140%);
  -webkit-backdrop-filter: blur(24px) saturate(140%);
  border: 1px solid rgba(255, 255, 255, 0.10);
  border-radius: 14px;
  box-shadow: 0 20px 50px rgba(0, 0, 0, 0.55), inset 0 1px 0 rgba(255, 255, 255, 0.06);
  transform-origin: top right;
  animation: menu-in 0.18s cubic-bezier(0.2, 0.8, 0.2, 1);
  user-select: none;
}

.menu-panel::-webkit-scrollbar { width: 6px; }
.menu-panel::-webkit-scrollbar-track { background: transparent; }
.menu-panel::-webkit-scrollbar-thumb {
  background: rgba(255, 255, 255, 0.14);
  border-radius: 3px;
}
.menu-panel::-webkit-scrollbar-thumb:hover { background: rgba(255, 255, 255, 0.26); }

@keyframes menu-in {
  from { opacity: 0; transform: translateY(-6px) scale(0.97); }
  to { opacity: 1; transform: translateY(0) scale(1); }
}

/* 头部 */
.menu-header {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 6px 8px 10px;
}

.header-mark {
  width: 30px;
  height: 30px;
  flex-shrink: 0;
  display: flex;
  align-items: center;
  justify-content: center;
  border-radius: 9px;
  color: #eaf3ff;
  background: linear-gradient(135deg, rgba(116, 185, 255, 0.9), rgba(116, 120, 235, 0.75));
  box-shadow: 0 3px 12px rgba(90, 150, 240, 0.35);
}
.header-mark svg { width: 17px; height: 17px; }

.header-text { display: flex; flex-direction: column; gap: 2px; min-width: 0; }
.header-title { font-size: 13.5px; font-weight: 600; color: rgba(255, 255, 255, 0.92); letter-spacing: 0.5px; }
.header-subtitle { font-size: 10.5px; color: rgba(255, 255, 255, 0.38); letter-spacing: 0.5px; }

/* 分组 */
.menu-group { padding: 0; }
.group-title {
  padding: 6px 10px 5px;
  font-size: 10.5px;
  font-weight: 600;
  letter-spacing: 1.4px;
  color: rgba(255, 255, 255, 0.34);
}

.menu-divider {
  height: 1px;
  margin: 7px 8px;
  background: linear-gradient(90deg, transparent, rgba(255, 255, 255, 0.11) 12%, rgba(255, 255, 255, 0.11) 88%, transparent);
}

/* 菜单项 */
.menu-item {
  position: relative;
  display: flex;
  align-items: center;
  gap: 10px;
  height: 34px;
  padding: 0 10px;
  border-radius: 8px;
  cursor: pointer;
  color: rgba(255, 255, 255, 0.76);
  font-size: 12.5px;
  transition: background 0.18s, color 0.18s, transform 0.18s;
}

.menu-item::before {
  content: '';
  position: absolute;
  left: 0;
  top: 9px;
  bottom: 9px;
  width: 2px;
  border-radius: 2px;
  background: linear-gradient(180deg, #74b9ff, #7478eb);
  opacity: 0;
  transition: opacity 0.18s;
}

.menu-item:hover {
  background: rgba(255, 255, 255, 0.075);
  color: #fff;
  transform: translateX(2px);
}
.menu-item:hover::before { opacity: 0.85; }

.menu-item.active { background: rgba(116, 185, 255, 0.12); color: #fff; }
.menu-item.active::before { opacity: 1; }

.menu-icon {
  width: 18px;
  height: 18px;
  flex-shrink: 0;
  display: flex;
  align-items: center;
  justify-content: center;
  color: rgba(255, 255, 255, 0.42);
  transition: color 0.18s;
}
.menu-icon svg { width: 16px; height: 16px; }
.menu-item:hover .menu-icon, .menu-item.active .menu-icon { color: #8dc4ff; }

.menu-label { flex: 1; min-width: 0; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }

.item-check {
  width: 13px;
  height: 13px;
  flex-shrink: 0;
  color: #8dc4ff;
}

/* 开关 */
.bg-toggle {
  margin-left: auto;
  width: 32px;
  height: 18px;
  flex-shrink: 0;
  position: relative;
  border-radius: 9px;
  background: rgba(255, 255, 255, 0.13);
  border: 1px solid rgba(255, 255, 255, 0.09);
  cursor: pointer;
  transition: background 0.22s, box-shadow 0.22s;
}
.bg-toggle::after {
  content: '';
  position: absolute;
  top: 1.5px;
  left: 1.5px;
  width: 13px;
  height: 13px;
  border-radius: 50%;
  background: rgba(255, 255, 255, 0.72);
  box-shadow: 0 1px 3px rgba(0, 0, 0, 0.4);
  transition: transform 0.22s cubic-bezier(0.2, 0.8, 0.2, 1), background 0.22s;
}
.bg-toggle.enabled {
  background: linear-gradient(135deg, #6aa9ff, #4a78e8);
  box-shadow: 0 0 12px rgba(90, 150, 240, 0.35);
}
.bg-toggle.enabled::after { transform: translateX(14px); background: #fff; }

/* 颜色网格 */
.color-grid {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 6px;
  padding: 2px 4px 4px;
}

.color-cell {
  position: relative;
  display: flex;
  align-items: center;
  gap: 8px;
  height: 34px;
  padding: 0 9px;
  border-radius: 9px;
  background: rgba(255, 255, 255, 0.045);
  border: 1px solid rgba(255, 255, 255, 0.07);
  cursor: pointer;
  overflow: hidden;
  transition: background 0.18s, border-color 0.18s, transform 0.18s;
}
.color-cell.span-2 { grid-column: span 2; }
.color-cell:hover {
  background: rgba(255, 255, 255, 0.10);
  border-color: rgba(255, 255, 255, 0.18);
  transform: translateY(-1px);
}

.color-dot {
  width: 15px;
  height: 15px;
  flex-shrink: 0;
  border-radius: 50%;
  border: 1px solid rgba(255, 255, 255, 0.38);
  box-shadow: 0 0 0 2px rgba(0, 0, 0, 0.22), inset 0 1px 2px rgba(255, 255, 255, 0.28);
}

.color-name {
  font-size: 11.5px;
  color: rgba(255, 255, 255, 0.78);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.color-hex {
  display: none;
  margin-left: auto;
  font-family: 'Consolas', 'SFMono-Regular', monospace;
  font-size: 10px;
  letter-spacing: 0.4px;
  color: rgba(255, 255, 255, 0.36);
}
.color-cell.span-2 .color-hex { display: block; }

.hidden-color-input {
  position: absolute;
  inset: 0;
  width: 100%;
  height: 100%;
  opacity: 0;
  cursor: pointer;
}

@media (prefers-reduced-motion: reduce) {
  .menu-panel { animation: none; }
  .menu-item, .color-cell, .bg-toggle, .bg-toggle::after { transition: none; }
}
</style>
