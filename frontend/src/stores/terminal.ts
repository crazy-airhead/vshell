import { defineStore } from 'pinia'
import { ref } from 'vue'

export type TabType = 'terminal' | 'editor'
export type EditorMode = 'ssh-config' | 'remote-sftp' | 'local-file'

/** 会话 shell 工作目录（0056 终端目录跟随）。source: osc7=权威, prompt=启发式候选, basename=RHEL 风格括号提示符仅目录名 */
export interface SessionCwd {
  path: string
  source: 'osc7' | 'prompt' | 'basename'
  at: number
}

export interface TerminalTab {
  id: string
  connectionID: string
  title: string
  type?: TabType
  editorContent?: string
  filePath?: string
  dirty?: boolean
  isRemote?: boolean
  editorMode?: EditorMode
  tooltip?: string
  connected?: boolean
}

export const useTerminalStore = defineStore('terminal', () => {
  const tabs = ref<TerminalTab[]>([])
  const activeTabID = ref<string | null>(null)
  /** sessionID → 最近一次探测到的 shell cwd（0056，terminal:cwd 事件写入） */
  const sessionCwds = ref(new Map<string, SessionCwd>())

  function addTab(tab: TerminalTab) {
    tabs.value.push(tab)
    activeTabID.value = tab.id
  }

  function addEditorTab(
    id: string,
    title: string,
    content: string,
    filePath: string,
    opts?: { isRemote?: boolean; editorMode?: EditorMode; tooltip?: string; connectionID?: string },
  ) {
    if (tabs.value.find((t) => t.id === id)) {
      activeTabID.value = id
      return
    }
    addTab({
      id,
      connectionID: opts?.connectionID || '',
      title,
      type: 'editor',
      editorContent: content,
      filePath,
      dirty: false,
      isRemote: opts?.isRemote,
      editorMode: opts?.editorMode,
      tooltip: opts?.tooltip,
    })
  }

  function updateTabContent(id: string, content: string) {
    const tab = tabs.value.find((t) => t.id === id)
    if (tab) {
      tab.editorContent = content
    }
  }

  function markTabDirty(id: string, dirty: boolean) {
    const tab = tabs.value.find((t) => t.id === id)
    if (tab) {
      tab.dirty = dirty
    }
  }

  function removeTab(id: string) {
    const idx = tabs.value.findIndex((t) => t.id === id)
    if (idx >= 0) {
      tabs.value.splice(idx, 1)
    }
    sessionCwds.value.delete(id)
    if (activeTabID.value === id) {
      activeTabID.value = tabs.value.length > 0 ? tabs.value[0].id : null
    }
  }

  function markTabDisconnected(sessionID: string) {
    const tab = tabs.value.find((t) => t.id === sessionID)
    if (tab) {
      tab.connected = false
    }
  }

  function setSessionCwd(sessionID: string, path: string, source: 'osc7' | 'prompt' | 'basename') {
    sessionCwds.value.set(sessionID, { path, source, at: Date.now() })
  }

  function sessionCwd(sessionID: string): SessionCwd | undefined {
    return sessionCwds.value.get(sessionID)
  }

  function closeOtherTabs(id: string) {
    const keep = tabs.value.find((t) => t.id === id)
    const keepCwd = keep ? sessionCwds.value.get(id) : undefined
    tabs.value = keep ? [keep] : []
    sessionCwds.value.clear()
    if (keepCwd) sessionCwds.value.set(id, keepCwd)
    activeTabID.value = id
  }

  function closeAllTabs() {
    tabs.value = []
    sessionCwds.value.clear()
    activeTabID.value = null
  }

  return {
    tabs,
    activeTabID,
    sessionCwds,
    addTab,
    addEditorTab,
    updateTabContent,
    markTabDirty,
    removeTab,
    markTabDisconnected,
    setSessionCwd,
    sessionCwd,
    closeOtherTabs,
    closeAllTabs,
  }
})
