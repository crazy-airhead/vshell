import { computed, ref } from 'vue'

/**
 * 路径导航历史栈（0055）：常规导航截断前进分支后压栈，back/forward 移动指针
 * 不压栈。栈深封顶，currentPath 本体仍以 sftp store 的 panel 状态为准。
 */
export function usePathHistory(initial: string, maxSteps = 50) {
  const stack = ref<string[]>([initial])
  const index = ref(0)

  const canBack = computed(() => index.value > 0)
  const canForward = computed(() => index.value < stack.value.length - 1)

  /** 常规导航：同路径不重复压栈 */
  function push(path: string) {
    if (path === stack.value[index.value]) return
    const truncated = stack.value.slice(0, index.value + 1)
    truncated.push(path)
    if (truncated.length > maxSteps) truncated.splice(0, truncated.length - maxSteps)
    stack.value = truncated
    index.value = truncated.length - 1
  }

  /** 回退并返回目标路径（无可回退时返回 null，调用方据此跳过导航） */
  function back(): string | null {
    if (!canBack.value) return null
    index.value--
    return stack.value[index.value]
  }

  function forward(): string | null {
    if (!canForward.value) return null
    index.value++
    return stack.value[index.value]
  }

  return { push, back, forward, canBack, canForward }
}
