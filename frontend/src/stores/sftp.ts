import { defineStore } from 'pinia'
import { ref, reactive } from 'vue'
import { SFTPReadDir } from '../../bindings/vshell/internal/app/appservice'

export interface SFTPFile {
  name: string
  size: number
  mode: number
  mod_time: number
  is_dir: boolean
}

export interface SFTPPanelState {
  connectionID: string
  currentPath: string
  files: SFTPFile[]
  loading: boolean
  error: string | null
  expandedPaths: string[]
  treeCache: Record<string, SFTPFile[]>
  /** 连接断开时置位：重连成功后据此自动重载面板（ISSUE-0046） */
  stale: boolean
}

function createPanel(connectionID: string): SFTPPanelState {
  return {
    connectionID,
    currentPath: '/',
    files: [],
    loading: false,
    error: null,
    expandedPaths: [],
    treeCache: {},
    stale: false,
  }
}

export const useSFTPStore = defineStore('sftp', () => {
  const panels = ref(new Map<string, SFTPPanelState>())
  const treeVersion = ref(0)

  function getPanel(connectionID: string): SFTPPanelState {
    if (!panels.value.has(connectionID)) {
      panels.value.set(connectionID, createPanel(connectionID))
    }
    return panels.value.get(connectionID)!
  }

  async function readDir(connectionID: string, path: string): Promise<SFTPFile[]> {
    const result = await SFTPReadDir(connectionID, path)
    return (result || []).map((f: any) => ({
      name: f.name || '',
      size: f.size || 0,
      mode: f.mode || 0,
      mod_time: f.mod_time || 0,
      is_dir: f.is_dir || false,
    }))
  }

  async function navigateToDir(connectionID: string, path: string) {
    const panel = getPanel(connectionID)
    panel.loading = true
    panel.error = null
    try {
      const items = await readDir(connectionID, path)
      panel.files = items
      panel.currentPath = path
      panel.treeCache = { ...panel.treeCache, [path]: items }
      treeVersion.value++
    } catch (e: any) {
      panel.error = String(e)
    } finally {
      panel.loading = false
    }
  }

  async function loadTreeDir(connectionID: string, path: string) {
    const panel = getPanel(connectionID)
    if (path in panel.treeCache) return
    try {
      const items = await readDir(connectionID, path)
      panel.treeCache = { ...panel.treeCache, [path]: items }
      treeVersion.value++
    } catch {
      panel.treeCache = { ...panel.treeCache, [path]: [] }
      treeVersion.value++
    }
  }

  function toggleExpandPath(connectionID: string, path: string, expand: boolean) {
    const panel = getPanel(connectionID)
    if (expand) {
      if (!panel.expandedPaths.includes(path)) {
        panel.expandedPaths = [...panel.expandedPaths, path]
      }
    } else {
      panel.expandedPaths = panel.expandedPaths.filter(p => p !== path)
    }
    treeVersion.value++
  }

  function closePanel(connectionID: string) {
    panels.value.delete(connectionID)
  }

  /** 该连接的所有会话断开后标记面板数据过期（terminal:closed 时调用） */
  function markPanelStale(connectionID: string) {
    const panel = panels.value.get(connectionID)
    if (panel) panel.stale = true
  }

  /**
   * 重连成功后自动恢复面板：清掉断线期间的错误与旧连接的目录树缓存，
   * 重新拉取当前目录与根树。仅在面板存在且已过期（stale / 有错误）时动作，
   * 健康连接上的普通建连（复制标签等）不会触发多余刷新。
   */
  async function refreshIfStale(connectionID: string) {
    const panel = panels.value.get(connectionID)
    if (!panel || (!panel.stale && !panel.error)) return
    panel.stale = false
    panel.treeCache = {}
    await navigateToDir(connectionID, panel.currentPath)
    await loadTreeDir(connectionID, '/')
  }

  return {
    panels,
    treeVersion,
    getPanel,
    readDir,
    navigateToDir,
    loadTreeDir,
    toggleExpandPath,
    closePanel,
    markPanelStale,
    refreshIfStale,
  }
})
