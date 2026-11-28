import { ref } from 'vue'
import type { DropdownOption } from 'naive-ui'

/**
 * 右键菜单共享状态：NDropdown trigger="manual" + x/y 定位（XTerminal 同款模式）。
 *
 * 模板挂一个菜单实例：
 *   <NDropdown trigger="manual" :show :x :y :options placement="bottom-start"
 *     @select="onCtxSelect" @clickoutside="close" />
 * 行上：@contextmenu.prevent.stop="open($event, buildRowMenu(item))"
 */
export function useContextMenu() {
  const show = ref(false)
  const x = ref(0)
  const y = ref(0)
  const options = ref<DropdownOption[]>([])

  function open(e: MouseEvent, opts: DropdownOption[]) {
    options.value = opts
    x.value = e.clientX
    y.value = e.clientY
    show.value = true
  }

  function close() {
    show.value = false
  }

  return { show, x, y, options, open, close }
}
