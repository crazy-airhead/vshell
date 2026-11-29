import { onUnmounted, ref } from 'vue'
import type { DropdownOption } from 'naive-ui'

/**
 * 右键菜单共享状态：NDropdown trigger="manual" + x/y 定位（XTerminal 同款模式）。
 *
 * 模板挂一个菜单实例：
 *   <NDropdown trigger="manual" :show :x :y :options placement="bottom-start"
 *     @select="onCtxSelect" @clickoutside="close" />
 * 行上：@contextmenu.prevent.stop="open($event, buildRowMenu(item))"
 *
 * 点外部关闭不依赖 @clickoutside：naive-ui 的 clickoutside 由 evtd 在
 * document 级监听 mousedown/mouseup 对合成，而 SFTP 文件行的 pointerdown
 * 被拖拽体系（useDragTransfer）preventDefault + 指针捕获，兼容性鼠标事件
 * 被抑制——在行上点击时关闭信号永不产生。改为菜单打开期间在 document
 * 捕获阶段监听 pointerdown（先于行 handler），目标不在菜单内即关；Esc 同步支持。
 */
export function useContextMenu() {
  const show = ref(false)
  const x = ref(0)
  const y = ref(0)
  const options = ref<DropdownOption[]>([])

  let dismissBound = false

  function onDocPointerDown(e: PointerEvent) {
    const target = e.target
    if (target instanceof Element && target.closest('.n-dropdown-menu')) return
    close()
  }

  function onDocKeydown(e: KeyboardEvent) {
    if (e.key === 'Escape') close()
  }

  function bindDismiss() {
    if (dismissBound) return
    dismissBound = true
    document.addEventListener('pointerdown', onDocPointerDown, true)
    document.addEventListener('keydown', onDocKeydown, true)
  }

  function unbindDismiss() {
    if (!dismissBound) return
    dismissBound = false
    document.removeEventListener('pointerdown', onDocPointerDown, true)
    document.removeEventListener('keydown', onDocKeydown, true)
  }

  function open(e: MouseEvent, opts: DropdownOption[]) {
    options.value = opts
    x.value = e.clientX
    y.value = e.clientY
    show.value = true
    bindDismiss()
  }

  function close() {
    show.value = false
    unbindDismiss()
  }

  onUnmounted(close)

  return { show, x, y, options, open, close }
}
