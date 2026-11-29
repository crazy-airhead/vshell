<script setup lang="ts">
import { ref, computed, watch, onMounted, onUnmounted, nextTick } from 'vue'
import { useI18n } from 'vue-i18n'
import { NTree, NButton, NDropdown, useDialog, useMessage } from 'naive-ui'
import type { DropdownOption, TreeOption } from 'naive-ui'
import { Events } from '@wailsio/runtime'
import IconRefreshCw from '~icons/lucide/refresh-cw'
import IconDownload from '~icons/lucide/download'
import IconUpload from '~icons/lucide/upload'
import IconTrash2 from '~icons/lucide/trash-2'
import IconFolder from '~icons/lucide/folder'
import IconFile from '~icons/lucide/file'
import IconFolderOpen from '~icons/lucide/folder-open'
import IconX from '~icons/lucide/x'
import IconChevronLeft from '~icons/lucide/chevron-left'
import IconChevronRight from '~icons/lucide/chevron-right'
import IconArrowUp from '~icons/lucide/arrow-up'
import IconPencil from '~icons/lucide/pencil'
import IconFolderPlus from '~icons/lucide/folder-plus'
import IconLocateFixed from '~icons/lucide/locate-fixed'
import { useSFTPStore } from '../../stores/sftp'
import { useTransferStore } from '../../stores/transfers'
import { useTerminalStore } from '../../stores/terminal'
import type { SessionCwd } from '../../stores/terminal'
import { useConnectionStore } from '../../stores/connection'
import { useSettingsStore } from '../../stores/settings'
import { useLayoutStore } from '../../stores/layout'
import type { SFTPFile } from '../../stores/sftp'
import type { TransferProgress } from '../../stores/transfers'
import { SFTPUpload, SFTPDownload, SFTPDelete, SFTPReadFileContent, SFTPCancelTransfers, SFTPRename, SFTPMkdir, SFTPStat, SFTPGetwd, GetHomeDir, ListLocalDir, DeleteLocalFile, RenameLocalFile, CreateLocalDir, ReadLocalFileContent, OpenInFileManager } from '../../../bindings/vshell/internal/app/appservice'
import { useDragSource, useDropTarget } from '../../composables/useDragTransfer'
import { useContextMenu } from '../../composables/useContextMenu'
import { usePathHistory } from '../../composables/usePathHistory'
import { writeClipboard } from '../../utils/clipboard'
import { isEditableFile } from '../../utils/fileType'
import DraggableDivider from '../common/DraggableDivider.vue'

const props = defineProps<{ connectionID: string }>()
const { t } = useI18n()
const sftpStore = useSFTPStore()
const transferStore = useTransferStore()
const terminalStore = useTerminalStore()
const connectionStore = useConnectionStore()
const settingsStore = useSettingsStore()
const layoutStore = useLayoutStore()
const dialog = useDialog()
const message = useMessage()

// ===========================
// Remote side state & methods
// ===========================
const treeData = ref<TreeOption[]>([])
const expandedKeys = ref<string[]>([])
const treeWidth = ref(170)
const editingRemotePath = ref(false)
const editRemotePath = ref('')
const loadingRemoteFile = ref(false)
const selectedRemote = ref(new Set<string>())
const remoteSortKey = ref<'name' | 'size' | 'time'>('name')
const remoteSortAsc = ref(true)
// 下载目标目录跟随本地侧当前目录（本地加载后由 navigateLocalTo 写入）
const localTargetDir = ref('')
// 0055 路径历史（组件常挂载，显隐切换不丢状态）
const remoteHist = usePathHistory('/')
// 0055 面包屑中段折叠
const remoteShowFullCrumbs = ref(false)
// 0052 行内重命名 / 新建目录（互斥，共用 renameValue 与输入框 ref）
const renamingRemote = ref<string | null>(null) // 完整远端路径
const creatingRemoteFolder = ref(false)
const renameValue = ref('')
let renameCancelled = false
let renameInputEl: HTMLInputElement | null = null
let remotePathEditEl: HTMLInputElement | null = null

const sortedRemoteFiles = computed(() => {
  const p = sftpStore.getPanel(props.connectionID)
  const files = [...p.files]
  const key = remoteSortKey.value
  const asc = remoteSortAsc.value
  files.sort((a: SFTPFile, b: SFTPFile) => {
    if (a.is_dir !== b.is_dir) return a.is_dir ? -1 : 1
    let cmp = 0
    if (key === 'name') cmp = a.name.localeCompare(b.name)
    else if (key === 'size') cmp = a.size - b.size
    else cmp = a.mod_time - b.mod_time
    return asc ? cmp : -cmp
  })
  return files
})

function toggleRemoteSort(key: 'name' | 'size' | 'time') {
  if (remoteSortKey.value === key) remoteSortAsc.value = !remoteSortAsc.value
  else { remoteSortKey.value = key; remoteSortAsc.value = true }
}

// Remote drag source
const { onRowPointerDown: onRemoteRowPointerDown, cleanup: cleanupRemoteDrag } = useDragSource({
  source: 'remote',
  getSelectedPaths: () => selectedRemote.value,
  getFilePath: (file: SFTPFile) => remoteFilePath(file.name),
  getFileLabel: (file: SFTPFile) => file.name,
})

// Remote drop target (accepts local→remote uploads)
const { targetRef: remoteDropRef, isDragOver: remoteIsDragOver, register: registerRemoteDrop, unregister: unregisterRemoteDrop } = useDropTarget({
  acceptedSource: 'local',
  onDrop: (paths: string[]) => handleUploadDrop(paths),
})

// Remote path
const remotePathParts = computed(() => {
  const p = sftpStore.getPanel(props.connectionID)
  const parts = p.currentPath.split('/').filter(Boolean)
  return parts.map((name, i) => ({
    name,
    path: '/' + parts.slice(0, i + 1).join('/'),
  }))
})

// 0055 长路径中段折叠：>5 段时显示 首段 + … + 末 3 段，点 … 展开
const remoteCrumbs = computed(() => {
  const parts = remotePathParts.value
  if (remoteShowFullCrumbs.value || parts.length <= 5) return parts
  return [...parts.slice(0, 1), ...parts.slice(-3)]
})
const remoteCollapsedCount = computed(() => {
  if (remoteShowFullCrumbs.value || remotePathParts.value.length <= 5) return 0
  return remotePathParts.value.length - 4
})
const remoteParentPath = computed(() => {
  const parts = remotePathParts.value
  if (parts.length === 0) return null
  return parts.length === 1 ? '/' : parts[parts.length - 2].path
})

function navigateRemoteTo(dirPath: string, opts: { pushHistory?: boolean } = {}) {
  const { pushHistory = true } = opts
  selectedRemote.value = new Set()
  if (pushHistory) remoteHist.push(dirPath)
  remoteShowFullCrumbs.value = false
  sftpStore.navigateToDir(props.connectionID, dirPath)
  rebuildTree()
}

function remoteNavBack() {
  const target = remoteHist.back()
  if (target) navigateRemoteTo(target, { pushHistory: false })
}

function remoteNavForward() {
  const target = remoteHist.forward()
  if (target) navigateRemoteTo(target, { pushHistory: false })
}

function remoteNavUp() {
  if (remoteParentPath.value) navigateRemoteTo(remoteParentPath.value)
}

function setRemotePathEditEl(el: any) {
  remotePathEditEl = el
}

function startRemoteEdit() {
  editRemotePath.value = sftpStore.getPanel(props.connectionID).currentPath
  editingRemotePath.value = true
  nextTick(() => remotePathEditEl?.focus())
}

function commitRemoteEdit() {
  editingRemotePath.value = false
  navigateRemoteTo(editRemotePath.value)
}

// Remote tree
function buildTreeNodes(parentPath: string, cache: Record<string, SFTPFile[]>): TreeOption[] {
  const items = cache[parentPath]
  if (!items) return []
  return items.filter((f) => f.is_dir).map((f) => {
    const fullPath = parentPath === '/' ? `/${f.name}` : `${parentPath}/${f.name}`
    return {
      key: fullPath,
      label: f.name,
      children: fullPath in cache ? buildTreeNodes(fullPath, cache) : undefined,
      isLeaf: false,
    }
  })
}

function rebuildTree() {
  const p = sftpStore.getPanel(props.connectionID)
  treeData.value = buildTreeNodes('/', p.treeCache)
}

async function handleLoad(node: TreeOption) {
  const path = node.key as string
  await sftpStore.loadTreeDir(props.connectionID, path)
  const p = sftpStore.getPanel(props.connectionID)
  node.children = buildTreeNodes(path, p.treeCache)
}

function handleTreeSelect(keys: string[]) {
  if (keys.length === 0) return
  navigateRemoteTo(keys[0])
}

// Remote file list
function remoteFilePath(name: string): string {
  const p = sftpStore.getPanel(props.connectionID)
  return p.currentPath === '/' ? `/${name}` : `${p.currentPath}/${name}`
}

// 0054 shift 范围选（Finder 语义：锚点到此处整体替换）；Ctrl/⌘ 切换；单击重选
let remoteAnchorIndex = -1

function toggleRemoteSelect(file: SFTPFile, e: MouseEvent) {
  const list = sortedRemoteFiles.value
  const idx = list.findIndex(f => f.name === file.name)
  const fp = remoteFilePath(file.name)
  if (e.shiftKey && remoteAnchorIndex >= 0 && idx >= 0) {
    const [a, b] = idx < remoteAnchorIndex ? [idx, remoteAnchorIndex] : [remoteAnchorIndex, idx]
    const next = new Set<string>()
    for (let i = a; i <= b; i++) next.add(remoteFilePath(list[i].name))
    selectedRemote.value = next
    return
  }
  if (idx >= 0) remoteAnchorIndex = idx
  if (e.ctrlKey || e.metaKey) {
    const next = new Set(selectedRemote.value)
    if (next.has(fp)) next.delete(fp)
    else next.add(fp)
    selectedRemote.value = next
  } else {
    selectedRemote.value = new Set([fp])
  }
}

function selectAllRemote() {
  selectedRemote.value = new Set(sortedRemoteFiles.value.map(f => remoteFilePath(f.name)))
}

function onRemoteListKeydown(e: KeyboardEvent) {
  if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'a') {
    e.preventDefault()
    selectAllRemote()
  } else if (e.key === 'Escape') {
    selectedRemote.value = new Set()
  }
}

function onRemoteListClick(e: MouseEvent) {
  // 只有点在列表空白处（表格行之外）才清空选择
  if (e.target === e.currentTarget) selectedRemote.value = new Set()
}

let lastRemoteClickTime = 0
let lastRemoteClickName = ''

function checkRemoteDblClick(file: SFTPFile): boolean {
  const now = Date.now()
  if (now - lastRemoteClickTime < 400 && lastRemoteClickName === file.name) {
    lastRemoteClickTime = 0
    lastRemoteClickName = ''
    return true
  }
  lastRemoteClickTime = now
  lastRemoteClickName = file.name
  return false
}

function clearRemoteDblClick() {
  lastRemoteClickTime = 0
  lastRemoteClickName = ''
}

function isMultiSelectClick(e: MouseEvent): boolean {
  return e.metaKey || e.ctrlKey || e.shiftKey || e.altKey
}

function handleRemoteNameClick(file: SFTPFile, e: MouseEvent) {
  if (isMultiSelectClick(e)) {
    // 修饰键点击（多选）永不构成双击，⌘+同行两击=toggle on/off
    clearRemoteDblClick()
    toggleRemoteSelect(file, e)
    return
  }
  if (checkRemoteDblClick(file)) {
    if (file.is_dir) navigateToRemoteDir(file)
    else handleRemoteRowDblClick(file)
    return
  }
  toggleRemoteSelect(file, e)
}

function handleRemoteRowClick(file: SFTPFile, e: MouseEvent) {
  if (isMultiSelectClick(e)) {
    clearRemoteDblClick()
    toggleRemoteSelect(file, e)
    return
  }
  if (checkRemoteDblClick(file)) {
    if (file.is_dir) navigateToRemoteDir(file)
    else handleRemoteRowDblClick(file)
    return
  }
  toggleRemoteSelect(file, e)
}

function navigateToRemoteDir(file: SFTPFile) {
  const newPath = remoteFilePath(file.name)
  if (!expandedKeys.value.includes(sftpStore.getPanel(props.connectionID).currentPath)) {
    expandedKeys.value = [...expandedKeys.value, sftpStore.getPanel(props.connectionID).currentPath]
  }
  navigateRemoteTo(newPath)
}

async function handleRemoteRowDblClick(file: SFTPFile) {
  if (file.is_dir) return
  if (!isEditableFile(file.name, file.size)) {
    message.warning(t('sftp.fileTooLarge', { name: file.name, size: (file.size / 1024 / 1024).toFixed(1) }))
    return
  }

  const fullPath = remoteFilePath(file.name)
  const tabId = `editor-remote:${props.connectionID}:${fullPath}`

  if (terminalStore.tabs.find(t => t.id === tabId)) {
    terminalStore.activeTabID = tabId
    return
  }

  loadingRemoteFile.value = true
  try {
    const content = await SFTPReadFileContent(props.connectionID, fullPath)
    const conn = connectionStore.connections.find(c => c.id === props.connectionID)
    const username = conn?.username || 'user'
    const host = conn?.host || 'unknown'
    terminalStore.addEditorTab(tabId, file.name, content, fullPath, {
      isRemote: true,
      editorMode: 'remote-sftp',
      tooltip: `${username}@${host}:${fullPath}`,
      connectionID: props.connectionID,
    })
  } catch (e: any) {
    message.error(t('sftp.openFileFailed', { name: file.name, error: e instanceof Error ? e.message : String(e) }))
  } finally {
    loadingRemoteFile.value = false
  }
}

function handleDeleteRemote() {
  if (selectedRemote.value.size === 0) return
  const names = Array.from(selectedRemote.value).map(p => p.split('/').pop() || p)
  dialog.warning({
    title: t('sftp.deleteTitle'),
    content: t('sftp.deleteContent', { name: names.length === 1 ? names[0] : `${names.length} items` }),
    positiveText: t('common.delete'),
    negativeText: t('common.cancel'),
    onPositiveClick: async () => {
      for (const remotePath of selectedRemote.value) {
        try { await SFTPDelete(props.connectionID, remotePath) } catch { /* handled via event */ }
      }
      setTimeout(refreshRemote, 300)
    },
  })
}

async function refreshRemote() {
  const p = sftpStore.getPanel(props.connectionID)
  p.treeCache = {}
  selectedRemote.value = new Set()
  remoteAnchorIndex = -1
  await sftpStore.navigateToDir(props.connectionID, p.currentPath)
  await sftpStore.loadTreeDir(props.connectionID, '/')
  rebuildTree()
}

// ---------- 0052 行内重命名 / 新建目录（远端） ----------
function setRenameInputEl(el: any) {
  renameInputEl = el
}

function focusRenameInput(selectLen = 0) {
  nextTick(() => {
    if (!renameInputEl) return
    renameInputEl.focus()
    if (selectLen > 0) renameInputEl.setSelectionRange(0, selectLen)
    else renameInputEl.select()
  })
}

function startRenameEdit(value: string) {
  // 重命名与新建目录互斥，共用同一输入框
  creatingRemoteFolder.value = false
  creatingLocalFolder.value = false
  renamingRemote.value = null
  renamingLocal.value = null
  renameCancelled = false
  renameValue.value = value
}

function basenameSelectLen(name: string): number {
  // Finder 式预选主名（不含扩展名）；以 . 开头的隐藏文件全选
  const dot = name.lastIndexOf('.')
  if (dot <= 0) return name.length
  return dot
}

function startRemoteRename(file: SFTPFile) {
  startRenameEdit(file.name)
  renamingRemote.value = remoteFilePath(file.name)
  focusRenameInput(basenameSelectLen(file.name))
}

function startRemoteMkdir() {
  startRenameEdit(t('sftp.newFolder'))
  creatingRemoteFolder.value = true
  focusRenameInput()
}

async function commitRemoteRename() {
  if (!renamingRemote.value) return
  const oldPath = renamingRemote.value
  const oldName = oldPath.split('/').pop() || ''
  const newName = renameValue.value.trim()
  const wasCancelled = renameCancelled
  renamingRemote.value = null
  renameCancelled = false
  if (wasCancelled || !newName || newName.includes('/') || newName === oldName) return
  const p = sftpStore.getPanel(props.connectionID)
  const newPath = p.currentPath === '/' ? `/${newName}` : `${p.currentPath}/${newName}`
  try {
    const existing = await SFTPStat(props.connectionID, newPath).catch(() => null)
    if (existing) {
      message.error(t('sftp.nameExists', { name: newName }))
      return
    }
    await SFTPRename(props.connectionID, oldPath, newPath)
    message.success(t('sftp.renamed', { name: newName }))
    refreshRemote()
  } catch (e: any) {
    message.error(t('sftp.renameFailed', { error: e instanceof Error ? e.message : String(e) }))
  }
}

function onRemoteRenameBlur() {
  if (renamingRemote.value && !renameCancelled) commitRemoteRename()
}

function cancelRemoteRename() {
  renameCancelled = true
  renamingRemote.value = null
}

async function commitRemoteMkdir() {
  if (!creatingRemoteFolder.value) return
  creatingRemoteFolder.value = false
  const name = renameValue.value.trim()
  const wasCancelled = renameCancelled
  renameCancelled = false
  if (wasCancelled || !name || name.includes('/')) return
  const p = sftpStore.getPanel(props.connectionID)
  const dirPath = p.currentPath === '/' ? `/${name}` : `${p.currentPath}/${name}`
  try {
    const existing = await SFTPStat(props.connectionID, dirPath).catch(() => null)
    if (existing) {
      message.error(t('sftp.nameExists', { name }))
      return
    }
    await SFTPMkdir(props.connectionID, dirPath)
    message.success(t('sftp.folderCreated', { name }))
    refreshRemote()
  } catch (e: any) {
    message.error(t('sftp.newFolderFailed', { error: e instanceof Error ? e.message : String(e) }))
  }
}

function onRemoteMkdirBlur() {
  if (creatingRemoteFolder.value && !renameCancelled) commitRemoteMkdir()
}

function cancelRemoteMkdir() {
  renameCancelled = true
  creatingRemoteFolder.value = false
}

// ===========================
// Local side state & methods
// ===========================
const showHidden = ref(false)
const localCurrentPath = ref('')
const localAllFiles = ref<LocalEntry[]>([])
const localLoading = ref(true)
const localLoadingDir = ref(false)
const localLoadingFile = ref(false)
const localEditing = ref(false)
const localEditPath = ref('')
const localSelected = ref(new Set<string>())
const localSortKey = ref<'name' | 'size' | 'time'>('name')
const localSortAsc = ref(true)
const localHist = usePathHistory('')
const localShowFullCrumbs = ref(false)
const renamingLocal = ref<string | null>(null)
const creatingLocalFolder = ref(false)
let localRenameCancelled = false
let localPathEditEl: HTMLInputElement | null = null

interface LocalEntry {
  name: string
  path: string
  size: number
  is_dir: boolean
  mod_time: number
}

const localFiles = computed(() => {
  const raw = showHidden.value ? localAllFiles.value : localAllFiles.value.filter(f => !f.name.startsWith('.'))
  const key = localSortKey.value
  const asc = localSortAsc.value
  return [...raw].sort((a, b) => {
    if (a.is_dir !== b.is_dir) return a.is_dir ? -1 : 1
    let cmp = 0
    if (key === 'name') cmp = a.name.localeCompare(b.name)
    else if (key === 'size') cmp = a.size - b.size
    else cmp = a.mod_time - b.mod_time
    return asc ? cmp : -cmp
  })
})

const localPathParts = computed(() => {
  const parts = localCurrentPath.value.split('/').filter(Boolean)
  return parts.map((name, i) => ({
    name,
    path: '/' + parts.slice(0, i + 1).join('/'),
  }))
})

const localCrumbs = computed(() => {
  const parts = localPathParts.value
  if (localShowFullCrumbs.value || parts.length <= 5) return parts
  return [...parts.slice(0, 1), ...parts.slice(-3)]
})
const localCollapsedCount = computed(() => {
  if (localShowFullCrumbs.value || localPathParts.value.length <= 5) return 0
  return localPathParts.value.length - 4
})
const localParentPath = computed(() => {
  const parts = localPathParts.value
  if (parts.length === 0) return null
  return parts.length === 1 ? '/' : parts[parts.length - 2].path
})

function toggleLocalSort(key: 'name' | 'size' | 'time') {
  if (localSortKey.value === key) localSortAsc.value = !localSortAsc.value
  else { localSortKey.value = key; localSortAsc.value = true }
}

// Local drag source
const { onRowPointerDown: onLocalRowPointerDown, cleanup: cleanupLocalDrag } = useDragSource({
  source: 'local',
  getSelectedPaths: () => localSelected.value,
  getFilePath: (entry: LocalEntry) => entry.path,
  getFileLabel: (entry: LocalEntry) => entry.name,
})

// Local drop target (accepts remote→local downloads)
const { targetRef: localDropRef, isDragOver: localIsDragOver, register: registerLocalDrop, unregister: unregisterLocalDrop } = useDropTarget({
  acceptedSource: 'remote',
  onDrop: (paths: string[]) => handleLocalDrop(paths),
})

const localDirCache = ref<Record<string, LocalEntry[]>>({})

async function loadLocalDir(dirPath: string): Promise<LocalEntry[]> {
  if (localDirCache.value[dirPath]) return localDirCache.value[dirPath]
  try {
    const result = await ListLocalDir(dirPath)
    const entries: LocalEntry[] = (result || []).map((e: any) => ({
      name: e.name || '',
      path: e.path || '',
      size: e.size || 0,
      is_dir: e.is_dir || false,
      mod_time: e.mod_time || 0,
    }))
    localDirCache.value[dirPath] = entries
    return entries
  } catch {
    localDirCache.value[dirPath] = []
    return []
  }
}

async function navigateLocalTo(dirPath: string, opts: { pushHistory?: boolean } = {}) {
  const { pushHistory = true } = opts
  localLoadingDir.value = true
  localSelected.value = new Set()
  try {
    localAllFiles.value = await loadLocalDir(dirPath)
    localCurrentPath.value = dirPath
    localTargetDir.value = dirPath
    if (pushHistory) localHist.push(dirPath)
    localShowFullCrumbs.value = false
  } finally {
    localLoadingDir.value = false
  }
}

function localNavBack() {
  const target = localHist.back()
  if (target) navigateLocalTo(target, { pushHistory: false })
}

function localNavForward() {
  const target = localHist.forward()
  if (target) navigateLocalTo(target, { pushHistory: false })
}

function localNavUp() {
  if (localParentPath.value) navigateLocalTo(localParentPath.value)
}

function setLocalPathEditEl(el: any) {
  localPathEditEl = el
}

function startLocalEdit() {
  localEditPath.value = localCurrentPath.value
  localEditing.value = true
  nextTick(() => localPathEditEl?.focus())
}

function commitLocalEdit() {
  localEditing.value = false
  navigateLocalTo(localEditPath.value)
}

let lastLocalClickTime = 0
let lastLocalClickName = ''

function checkLocalDblClick(entry: LocalEntry): boolean {
  const now = Date.now()
  if (now - lastLocalClickTime < 400 && lastLocalClickName === entry.name) {
    lastLocalClickTime = 0
    lastLocalClickName = ''
    return true
  }
  lastLocalClickTime = now
  lastLocalClickName = entry.name
  return false
}

function clearLocalDblClick() {
  lastLocalClickTime = 0
  lastLocalClickName = ''
}

function handleLocalNameClick(entry: LocalEntry, e: MouseEvent) {
  if (isMultiSelectClick(e)) {
    clearLocalDblClick()
    toggleLocalSelect(entry, e)
    return
  }
  if (checkLocalDblClick(entry)) {
    if (entry.is_dir) navigateLocalTo(entry.path)
    else handleLocalRowDblClick(entry)
    return
  }
  toggleLocalSelect(entry, e)
}

function handleLocalRowClick(entry: LocalEntry, e: MouseEvent) {
  if (isMultiSelectClick(e)) {
    clearLocalDblClick()
    toggleLocalSelect(entry, e)
    return
  }
  if (checkLocalDblClick(entry)) {
    if (entry.is_dir) navigateLocalTo(entry.path)
    else handleLocalRowDblClick(entry)
    return
  }
  toggleLocalSelect(entry, e)
}

// 0054 shift 范围选（远端侧同款语义）
let localAnchorIndex = -1

function toggleLocalSelect(entry: LocalEntry, e: MouseEvent) {
  const list = localFiles.value
  const idx = list.findIndex(f => f.name === entry.name)
  if (e.shiftKey && localAnchorIndex >= 0 && idx >= 0) {
    const [a, b] = idx < localAnchorIndex ? [idx, localAnchorIndex] : [localAnchorIndex, idx]
    const next = new Set<string>()
    for (let i = a; i <= b; i++) next.add(list[i].path)
    localSelected.value = next
    return
  }
  if (idx >= 0) localAnchorIndex = idx
  if (e.ctrlKey || e.metaKey) {
    const next = new Set(localSelected.value)
    if (next.has(entry.path)) next.delete(entry.path)
    else next.add(entry.path)
    localSelected.value = next
  } else {
    localSelected.value = new Set([entry.path])
  }
}

function selectAllLocal() {
  localSelected.value = new Set(localFiles.value.map(f => f.path))
}

function onLocalListKeydown(e: KeyboardEvent) {
  if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'a') {
    e.preventDefault()
    selectAllLocal()
  } else if (e.key === 'Escape') {
    localSelected.value = new Set()
  }
}

function onLocalListClick(e: MouseEvent) {
  if (e.target === e.currentTarget) localSelected.value = new Set()
}

function handleLocalUploadClick() {
  if (localSelected.value.size === 0) return
  handleUploadDrop(Array.from(localSelected.value))
}

function handleOpenInFileManager() {
  if (!localCurrentPath.value) return
  OpenInFileManager(localCurrentPath.value).catch(() => {})
}

function handleDeleteLocal() {
  if (localSelected.value.size === 0) return
  const names = Array.from(localSelected.value).map(p => p.split('/').pop() || p)
  dialog.warning({
    title: t('sftp.deleteTitle'),
    content: t('sftp.deleteContent', { name: names.length === 1 ? names[0] : `${names.length} items` }),
    positiveText: t('common.delete'),
    negativeText: t('common.cancel'),
    onPositiveClick: async () => {
      for (const p of localSelected.value) {
        try { await DeleteLocalFile(p) } catch { /* ignore */ }
      }
      localSelected.value = new Set()
      refreshLocal()
    },
  })
}

async function handleLocalRowDblClick(entry: LocalEntry) {
  if (entry.is_dir) return
  if (!isEditableFile(entry.name, entry.size)) return

  const tabId = `editor-local:${entry.path}`

  if (terminalStore.tabs.find(t => t.id === tabId)) {
    terminalStore.activeTabID = tabId
    return
  }

  localLoadingFile.value = true
  try {
    const content = await ReadLocalFileContent(entry.path)
    terminalStore.addEditorTab(tabId, entry.name, content, entry.path, {
      isRemote: false,
      editorMode: 'local-file',
      tooltip: entry.path,
    })
  } catch (e: any) {
    console.error('Failed to open local file:', e)
  } finally {
    localLoadingFile.value = false
  }
}

async function refreshLocal() {
  localDirCache.value = {}
  localAnchorIndex = -1
  navigateLocalTo(localCurrentPath.value)
}

// ---------- 0052 行内重命名 / 新建目录（本地） ----------
function startLocalRename(entry: LocalEntry) {
  startRenameEdit(entry.name)
  renamingLocal.value = entry.path
  focusRenameInput(basenameSelectLen(entry.name))
}

function startLocalMkdir() {
  startRenameEdit(t('sftp.newFolder'))
  creatingLocalFolder.value = true
  focusRenameInput()
}

async function commitLocalRename() {
  if (!renamingLocal.value) return
  const oldPath = renamingLocal.value
  const oldName = oldPath.split('/').pop() || ''
  const newName = renameValue.value.trim()
  const wasCancelled = localRenameCancelled
  renamingLocal.value = null
  localRenameCancelled = false
  if (wasCancelled || !newName || newName.includes('/') || newName === oldName) return
  const parent = localCurrentPath.value
  const newPath = parent === '/' ? `/${newName}` : `${parent}/${newName}`
  try {
    await RenameLocalFile(oldPath, newPath)
    message.success(t('sftp.renamed', { name: newName }))
    refreshLocal()
  } catch (e: any) {
    message.error(t('sftp.renameFailed', { error: e instanceof Error ? e.message : String(e) }))
  }
}

function onLocalRenameBlur() {
  if (renamingLocal.value && !localRenameCancelled) commitLocalRename()
}

function cancelLocalRename() {
  localRenameCancelled = true
  renamingLocal.value = null
}

async function commitLocalMkdir() {
  if (!creatingLocalFolder.value) return
  creatingLocalFolder.value = false
  const name = renameValue.value.trim()
  const wasCancelled = localRenameCancelled
  localRenameCancelled = false
  if (wasCancelled || !name || name.includes('/')) return
  const parent = localCurrentPath.value
  const dirPath = parent === '/' ? `/${name}` : `${parent}/${name}`
  try {
    await CreateLocalDir(dirPath)
    message.success(t('sftp.folderCreated', { name }))
    refreshLocal()
  } catch (e: any) {
    message.error(t('sftp.newFolderFailed', { error: e instanceof Error ? e.message : String(e) }))
  }
}

function onLocalMkdirBlur() {
  if (creatingLocalFolder.value && !localRenameCancelled) commitLocalMkdir()
}

function cancelLocalMkdir() {
  localRenameCancelled = true
  creatingLocalFolder.value = false
}

// ===========================
// 0053 右键菜单（远端 + 本地共用一个 NDropdown）
// ===========================
const { show: ctxShow, x: ctxX, y: ctxY, options: ctxOptions, open: openCtx, close: closeCtx } = useContextMenu()
let ctxRemoteFile: SFTPFile | null = null
let ctxLocalEntry: LocalEntry | null = null

function onRemoteRowContext(file: SFTPFile, e: MouseEvent) {
  const fp = remoteFilePath(file.name)
  if (!selectedRemote.value.has(fp)) {
    selectedRemote.value = new Set([fp])
    const idx = sortedRemoteFiles.value.findIndex(f => f.name === file.name)
    if (idx >= 0) remoteAnchorIndex = idx
  }
  ctxRemoteFile = file
  const multi = selectedRemote.value.size > 1
  const opts: DropdownOption[] = [file.is_dir
    ? { label: t('sftp.ctxOpen'), key: 'remote:open' }
    : { label: t('sftp.ctxOpenInEditor'), key: 'remote:open-editor' }]
  opts.push({ label: t('sftp.download'), key: 'remote:download' })
  if (!multi) opts.push({ label: t('sftp.rename'), key: 'remote:rename' })
  opts.push(
    { label: t('sftp.delete'), key: 'remote:delete' },
    { label: t('sftp.ctxCopyPath'), key: 'remote:copypath' },
    { type: 'divider', key: 'r-sep1' },
    { label: t('sftp.ctxSelectAll'), key: 'remote:selectall' },
    { label: t('sftp.ctxRefresh'), key: 'remote:refresh' },
  )
  openCtx(e, opts)
}

function onRemoteEmptyContext(e: MouseEvent) {
  ctxRemoteFile = null
  openCtx(e, [
    { label: t('sftp.newFolder'), key: 'remote:mkdir' },
    { label: t('sftp.ctxSelectAll'), key: 'remote:selectall' },
    { label: t('sftp.ctxRefresh'), key: 'remote:refresh' },
  ])
}

function onLocalRowContext(entry: LocalEntry, e: MouseEvent) {
  if (!localSelected.value.has(entry.path)) {
    localSelected.value = new Set([entry.path])
    const idx = localFiles.value.findIndex(f => f.name === entry.name)
    if (idx >= 0) localAnchorIndex = idx
  }
  ctxLocalEntry = entry
  const multi = localSelected.value.size > 1
  const opts: DropdownOption[] = [entry.is_dir
    ? { label: t('sftp.ctxOpen'), key: 'local:open' }
    : { label: t('sftp.ctxOpenInEditor'), key: 'local:open-editor' }]
  opts.push({ label: t('sftp.upload'), key: 'local:upload' })
  if (!multi) opts.push({ label: t('sftp.rename'), key: 'local:rename' })
  opts.push(
    { label: t('sftp.delete'), key: 'local:delete' },
    { label: t('sftp.ctxCopyPath'), key: 'local:copypath' },
    { label: t('sftp.openInFileManager'), key: 'local:openinfm' },
    { type: 'divider', key: 'l-sep1' },
    { label: t('sftp.ctxSelectAll'), key: 'local:selectall' },
    { label: t('sftp.ctxRefresh'), key: 'local:refresh' },
  )
  openCtx(e, opts)
}

function onLocalEmptyContext(e: MouseEvent) {
  ctxLocalEntry = null
  openCtx(e, [
    { label: t('sftp.newFolder'), key: 'local:mkdir' },
    { label: t('sftp.ctxSelectAll'), key: 'local:selectall' },
    { label: t('sftp.ctxRefresh'), key: 'local:refresh' },
  ])
}

async function onCtxSelect(key: string) {
  closeCtx()
  const [side, action] = key.split(':')
  if (side === 'remote') {
    switch (action) {
      case 'open': if (ctxRemoteFile) navigateToRemoteDir(ctxRemoteFile); break
      case 'open-editor': if (ctxRemoteFile) handleRemoteRowDblClick(ctxRemoteFile); break
      case 'download': handleDownload(); break
      case 'rename': if (ctxRemoteFile) startRemoteRename(ctxRemoteFile); break
      case 'delete': handleDeleteRemote(); break
      case 'mkdir': startRemoteMkdir(); break
      case 'copypath': {
        const paths = selectedRemote.value.size > 1 && ctxRemoteFile
          ? Array.from(selectedRemote.value).join('\n')
          : ctxRemoteFile ? remoteFilePath(ctxRemoteFile.name) : ''
        if (paths && await writeClipboard(paths)) message.success(t('sftp.pathCopied'))
        break
      }
      case 'selectall': selectAllRemote(); break
      case 'refresh': refreshRemote(); break
    }
  } else if (side === 'local') {
    switch (action) {
      case 'open': if (ctxLocalEntry) navigateLocalTo(ctxLocalEntry.path); break
      case 'open-editor': if (ctxLocalEntry) handleLocalRowDblClick(ctxLocalEntry); break
      case 'upload': handleLocalUploadClick(); break
      case 'rename': if (ctxLocalEntry) startLocalRename(ctxLocalEntry); break
      case 'delete': handleDeleteLocal(); break
      case 'mkdir': startLocalMkdir(); break
      case 'copypath': {
        const paths = localSelected.value.size > 1 && ctxLocalEntry
          ? Array.from(localSelected.value).join('\n')
          : ctxLocalEntry?.path || ''
        if (paths && await writeClipboard(paths)) message.success(t('sftp.pathCopied'))
        break
      }
      case 'openinfm': handleOpenInFileManager(); break
      case 'selectall': selectAllLocal(); break
      case 'refresh': refreshLocal(); break
    }
  }
}

// ===========================
// 0056 终端 cwd 自动跟随（OSC7/提示符 → terminal:cwd → SFTP 远端侧）
// ===========================
const activeSessionCwd = computed<SessionCwd | undefined>(() => {
  const tabs = terminalStore.tabs
  const active = tabs.find(t =>
    t.connectionID === props.connectionID &&
    t.type !== 'editor' &&
    t.id === terminalStore.activeTabID)
  if (active) return terminalStore.sessionCwd(active.id)
  // 活动标签不是该连接的终端（编辑器/别的连接）：退而取该连接最近上报 cwd 的会话
  let best: SessionCwd | undefined
  for (const tb of tabs) {
    if (tb.connectionID !== props.connectionID || tb.type === 'editor') continue
    const c = terminalStore.sessionCwd(tb.id)
    if (c && (!best || c.at > best.at)) best = c
  }
  return best
})

let followTimer: number | null = null

// 远端 home：SFTP 协议不展开 "~"，prompt 候选里的 ~/x 必须先展开成绝对路径
// 再 Stat 校验（第 2 轮实机验收修复——否则 home 及其子目录提示符永远不跟随）
const remoteHome = ref('')
let remoteHomeLoading = false

async function ensureRemoteHome(): Promise<string> {
  if (remoteHome.value) return remoteHome.value
  if (remoteHomeLoading) return ''
  remoteHomeLoading = true
  try {
    remoteHome.value = await SFTPGetwd(props.connectionID)
  } catch { /* 取不到则保持原样，候选照常走 Stat 校验 */ }
  remoteHomeLoading = false
  return remoteHome.value
}

function expandTildePath(path: string, home: string): string {
  if (!home) return path
  if (path === '~') return home
  if (path.startsWith('~/')) return home + path.slice(1)
  return path
}

function followCwd(cwd: SessionCwd | undefined) {
  if (!cwd) return
  if (!settingsStore.sftpFollowTerminal) return
  if (layoutStore.bottomTool !== 'sftp') return // 面板不可见不跳，打开时会补一次
  const fromPath = sftpStore.getPanel(props.connectionID).currentPath
  if (followTimer) clearTimeout(followTimer)
  if (cwd.source === 'basename') {
    // RHEL 风格提示符只有目录名：按常见 cd 落点依次探测
    followTimer = window.setTimeout(() => {
      followTimer = null
      resolveBasenameCwd(cwd.path, fromPath)
    }, 400)
    return
  }
  if (cwd.path === fromPath) return
  // prompt 候选做 400ms 合并 + SFTPStat 存在性校验；osc7 权威，仅校验存在
  const delay = cwd.source === 'osc7' ? 0 : 400
  followTimer = window.setTimeout(async () => {
    followTimer = null
    try {
      const home = cwd.path.startsWith('~') ? await ensureRemoteHome() : ''
      const target = expandTildePath(cwd.path, home)
      const info = await SFTPStat(props.connectionID, target)
      if (!info?.is_dir) return
      // 等待期间用户手动导航过则不跟（以目录是否仍等于调度时的值为准）
      if (sftpStore.getPanel(props.connectionID).currentPath !== fromPath) return
      navigateRemoteTo(target)
    } catch { /* 候选路径不存在 → 丢弃 */ }
  }, delay)
}

/**
 * RHEL 风格 `[user@host docker]#` 只显示目录名，无绝对路径。按典型 cd 落点
 * 依次探测（都过 SFTPStat）：① 当前目录的子目录（cd app 相对跳，最常见）
 * ② 顶层（cd /docker 绝对跳）③ 父级的兄弟（cd ../x）。首个存在的目录即跟随。
 */
async function resolveBasenameCwd(base: string, fromPath: string) {
  const segs = fromPath.split('/').filter(Boolean)
  if (segs[segs.length - 1] === base) return // 面板已在该目录
  const parent = segs.length > 1 ? '/' + segs.slice(0, -1).join('/') : '/'
  const candidates = [
    fromPath === '/' ? '/' + base : fromPath + '/' + base,
    '/' + base,
    parent === '/' ? '/' + base : parent + '/' + base,
  ]
  const seen = new Set<string>()
  for (const cand of candidates) {
    if (seen.has(cand)) continue
    seen.add(cand)
    try {
      const info = await SFTPStat(props.connectionID, cand)
      if (!info?.is_dir) continue
      if (sftpStore.getPanel(props.connectionID).currentPath !== fromPath) return
      navigateRemoteTo(cand)
      return
    } catch { /* 候选不存在 → 试下一个 */ }
  }
}

watch(activeSessionCwd, (cwd) => followCwd(cwd))
watch(() => layoutStore.bottomTool, (tool) => {
  if (tool === 'sftp') followCwd(activeSessionCwd.value)
}, { immediate: true })

function toggleFollowTerminal() {
  settingsStore.setSftpFollowTerminal(!settingsStore.sftpFollowTerminal)
  if (settingsStore.sftpFollowTerminal) followCwd(activeSessionCwd.value)
}

// ===========================
// Transfer (shared)
// ===========================
function handleDownload() {
  if (selectedRemote.value.size === 0) return
  for (const remotePath of selectedRemote.value) {
    const fileName = remotePath.split('/').pop() || remotePath
    const localPath = localTargetDir.value ? `${localTargetDir.value}/${fileName}` : fileName
    SFTPDownload(props.connectionID, remotePath, localPath).catch(console.error)
  }
}

function handleUploadDrop(localPaths: string[]) {
  const p = sftpStore.getPanel(props.connectionID)
  for (const localPath of localPaths) {
    const fileName = localPath.split('/').pop() || localPath
    const remotePath = p.currentPath === '/' ? `/${fileName}` : `${p.currentPath}/${fileName}`
    SFTPUpload(props.connectionID, localPath, remotePath).catch(console.error)
  }
}

function handleLocalDrop(paths: string[]) {
  for (const remotePath of paths) {
    const fileName = remotePath.split('/').pop() || remotePath
    const localPath = localTargetDir.value ? `${localTargetDir.value}/${fileName}` : fileName
    SFTPDownload(props.connectionID, remotePath, localPath).catch(console.error)
  }
}

// Wails native file drop from OS file browser
function handleNativeFileDrop(ev: any) {
  const data = ev?.data
  if (!data?.files || !data?.targetId) return
  if (data.targetId !== 'remote-drop-zone-' + props.connectionID) return
  const paths: string[] = data.files as string[]
  if (paths.length > 0) handleUploadDrop(paths)
}

// ===========================
// Formatting utilities
// ===========================
function formatSize(bytes: number): string {
  if (bytes === 0) return '-'
  if (bytes < 1024) return bytes + 'B'
  if (bytes < 1024 * 1024) return (bytes / 1024).toFixed(1) + 'K'
  if (bytes < 1024 * 1024 * 1024) return (bytes / (1024 * 1024)).toFixed(1) + 'M'
  return (bytes / (1024 * 1024 * 1024)).toFixed(1) + 'G'
}

function formatTime(ts: number): string {
  if (!ts) return '-'
  return new Date(ts * 1000).toLocaleDateString()
}

function formatSpeed(kbps: number): string {
  if (kbps < 1024) return kbps.toFixed(0) + ' KB/s'
  return (kbps / 1024).toFixed(1) + ' MB/s'
}

const hasActiveTransfers = computed(() => allTransfers.value.some(tr => !tr.done))

async function handleCancelAll() {
  try {
    await SFTPCancelTransfers()
  } catch (e) {
    console.error('Failed to cancel transfers:', e)
  }
}

const allTransfers = computed(() => transferStore.transfers)

function transferSummary(transfers: TransferProgress[]) {
  if (transfers.length === 0) return { path: '', percent: 0, speed: 0 }
  let totalBytes = 0
  let transferred = 0
  let speed = 0
  let currentPath = ''
  for (const t of transfers) {
    totalBytes += t.total_bytes
    transferred += t.transferred
    if (!t.done) {
      speed += t.speed_kbps
      currentPath = t.file_name
    }
  }
  if (!currentPath) currentPath = transfers[transfers.length - 1].file_name
  const percent = totalBytes > 0 ? (transferred / totalBytes) * 100 : 0
  return { path: currentPath, percent: Math.min(100, percent), speed }
}

// ===========================
// Lifecycle
// ===========================
onMounted(async () => {
  registerRemoteDrop()
  registerLocalDrop()

  Events.On('sftp:progress', (ev: any) => {
    const d = ev?.data
    if (d) transferStore.addOrUpdateTransfer(d as TransferProgress)
  })
  Events.On('sftp:transfer-done', (ev: any) => {
    const d = ev?.data
    if (d?.direction === 'upload' || d?.direction === 'delete') {
      refreshRemote()
    } else {
      refreshLocal()
    }
  })
  Events.On('sftp:download:error', (ev: any) => {
    message.error(t('sftp.downloadFailed', { error: ev?.data || '' }))
  })
  Events.On('sftp:upload:error', (ev: any) => {
    message.error(t('sftp.uploadFailed', { error: ev?.data || '' }))
  })
  Events.On('native:file-drop', handleNativeFileDrop)

  // Load local home dir
  try {
    const home = await GetHomeDir()
    await navigateLocalTo(home)
  } catch {
    try { await navigateLocalTo('/') } catch { /* empty */ }
  } finally {
    localLoading.value = false
  }
})

onUnmounted(() => {
  Events.Off('sftp:progress')
  Events.Off('sftp:transfer-done')
  Events.Off('sftp:download:error')
  Events.Off('sftp:upload:error')
  Events.Off('native:file-drop')
  if (followTimer) clearTimeout(followTimer)
  cleanupRemoteDrag()
  cleanupLocalDrag()
  unregisterRemoteDrop()
  unregisterLocalDrop()
})

watch(() => sftpStore.treeVersion, rebuildTree, { immediate: true })
</script>

<template>
  <div class="flex flex-col h-full bg-[var(--bg-island)] text-[var(--text-primary)] text-[var(--font-size-sm)]">
    <div class="flex-1 flex overflow-hidden min-h-0">
      <!-- Remote side -->
      <div class="flex flex-col min-w-0 thin-border-r" :style="{ flex: 6 }">
        <div class="flex items-center px-2 py-1 gap-1 shrink-0 toolbar-wrapper">
          <template v-if="!editingRemotePath">
            <NButton size="tiny" quaternary :disabled="!remoteHist.canBack.value" :title="t('sftp.navBack')" @click="remoteNavBack"><IconChevronLeft :width="14" :height="14" /></NButton>
            <NButton size="tiny" quaternary :disabled="!remoteHist.canForward.value" :title="t('sftp.navForward')" @click="remoteNavForward"><IconChevronRight :width="14" :height="14" /></NButton>
            <NButton size="tiny" quaternary :disabled="!remoteParentPath" :title="t('sftp.navUp')" @click="remoteNavUp"><IconArrowUp :width="14" :height="14" /></NButton>
            <span class="flex-1 overflow-hidden whitespace-nowrap text-[var(--font-size-sm)] select-none cursor-default" @dblclick="startRemoteEdit">
              <span class="crumb" @click="navigateRemoteTo('/')">/</span>
              <template v-for="p in remoteCrumbs" :key="p.path">
                <span class="crumb" @click="navigateRemoteTo(p.path)">{{ p.name }}</span>
                <span class="text-[var(--text-secondary)]">/</span>
              </template>
              <span v-if="remoteCollapsedCount > 0" class="crumb" @click.stop="remoteShowFullCrumbs = true">…</span>
            </span>
            <NButton size="tiny" quaternary :title="t('sftp.editPath')" @click="startRemoteEdit"><IconPencil :width="13" :height="13" /></NButton>
          </template>
          <input v-else :ref="setRemotePathEditEl" v-model="editRemotePath" class="flex-1 bg-[var(--bg-component)] border border-solid border-[var(--border-color)] rounded-[3px] text-[var(--text-primary)] text-[var(--font-size-sm)] font-mono px-[6px] py-[2px] outline-none"
            @keyup.enter="commitRemoteEdit" @keyup.escape="editingRemotePath = false" @blur="commitRemoteEdit" />
          <span v-if="selectedRemote.size > 0" class="select-count" @click="selectedRemote = new Set()">{{ t('sftp.selectedCount', { n: selectedRemote.size }) }}</span>
          <NButton size="tiny" quaternary :type="settingsStore.sftpFollowTerminal ? 'primary' : 'default'" :title="t('sftp.followTerminal')" @click="toggleFollowTerminal"><IconLocateFixed :width="14" :height="14" /></NButton>
          <NButton size="tiny" quaternary @click="refreshRemote" :title="t('sftp.ctxRefresh')"><IconRefreshCw :width="14" :height="14" /></NButton>
          <NButton size="tiny" quaternary @click="startRemoteMkdir" :title="t('sftp.newFolder')"><IconFolderPlus :width="14" :height="14" /></NButton>
          <NButton size="tiny" quaternary :type="selectedRemote.size > 0 ? 'primary' : 'default'" @click="handleDownload" :title="t('sftp.download')">
            <IconDownload :width="14" :height="14" />
          </NButton>
          <NButton size="tiny" quaternary :type="selectedRemote.size > 0 ? 'primary' : 'default'" @click="handleDeleteRemote" :title="t('sftp.delete')">
            <IconTrash2 :width="14" :height="14" />
          </NButton>
          <div v-if="sftpStore.getPanel(props.connectionID).loading || loadingRemoteFile" class="loading-bar"></div>
        </div>

        <div class="flex-1 flex overflow-hidden min-h-0">
          <div class="h-full overflow-auto thin-border-r sftp-tree shrink-0" :style="{ width: treeWidth + 'px' }">
            <NTree v-if="treeData.length > 0" :data="treeData" :expanded-keys="expandedKeys" :on-load="handleLoad"
              selectable block-line
              @update:expanded-keys="(keys: string[]) => expandedKeys = keys"
              @update:selected-keys="handleTreeSelect" />
            <div v-else-if="!sftpStore.getPanel(props.connectionID).loading" class="h-full flex-center text-[var(--text-secondary)] text-[var(--font-size-sm)] px-2 text-center">{{ t('sftp.treeEmpty') }}</div>
          </div>

          <DraggableDivider direction="vertical" :model-value="treeWidth" :min="120" :max="500"
            @update:model-value="(v: number) => treeWidth = v" />

          <div class="flex-1 min-w-0 h-full overflow-y-auto outline-none" ref="remoteDropRef" tabindex="0"
            :id="'remote-drop-zone-' + props.connectionID" data-file-drop-target :class="{ 'drag-over': remoteIsDragOver }"
            @keydown="onRemoteListKeydown" @click="onRemoteListClick" @contextmenu.prevent="onRemoteEmptyContext">
            <div v-if="sftpStore.getPanel(props.connectionID).error" class="h-full flex-center text-[var(--color-error)] px-4">{{ sftpStore.getPanel(props.connectionID).error }}</div>
            <table v-else-if="!sftpStore.getPanel(props.connectionID).loading" class="w-full border-collapse file-table">
              <thead>
                <tr>
                  <th class="text-left py-1 px-2 text-[var(--text-secondary)] font-medium text-[var(--font-size-sm)] select-none cursor-pointer hover:text-[var(--text-primary)] max-w-[300px]" @click="toggleRemoteSort('name')">{{ t('sftp.name') }} <span class="ml-[2px] text-[10px]" v-if="remoteSortKey === 'name'">{{ remoteSortAsc ? '↑' : '↓' }}</span></th>
                  <th class="text-right py-1 px-2 text-[var(--text-secondary)] font-medium text-[var(--font-size-sm)] select-none cursor-pointer hover:text-[var(--text-primary)] w-[70px]" @click="toggleRemoteSort('size')">{{ t('sftp.size') }} <span class="ml-[2px] text-[10px]" v-if="remoteSortKey === 'size'">{{ remoteSortAsc ? '↑' : '↓' }}</span></th>
                  <th class="text-left py-1 px-2 text-[var(--text-secondary)] font-medium text-[var(--font-size-sm)] select-none cursor-pointer hover:text-[var(--text-primary)] w-[100px]" @click="toggleRemoteSort('time')">{{ t('sftp.modified') }} <span class="ml-[2px] text-[10px]" v-if="remoteSortKey === 'time'">{{ remoteSortAsc ? '↑' : '↓' }}</span></th>
                </tr>
              </thead>
              <tbody>
                <tr v-if="creatingRemoteFolder" class="file-row">
                  <td colspan="3" class="py-[3px] px-2">
                    <span class="dir-name">
                      <IconFolder :width="14" :height="14" class="mr-1 inline-block align-[-2px]" />
                      <input :ref="setRenameInputEl" v-model="renameValue" class="rename-input"
                        @click.stop @dblclick.stop
                        @keyup.enter="commitRemoteMkdir" @keyup.escape="cancelRemoteMkdir" @blur="onRemoteMkdirBlur" />
                    </span>
                  </td>
                </tr>
                <tr v-for="f in sortedRemoteFiles" :key="f.name"
                  class="file-row"
                  :class="{ 'dir-row': f.is_dir, selected: selectedRemote.has(remoteFilePath(f.name)) }"
                  @pointerdown="onRemoteRowPointerDown($event, f)"
                  @click="handleRemoteRowClick(f, $event)"
                  @contextmenu.prevent.stop="onRemoteRowContext(f, $event)"
                >
                  <td class="py-[3px] px-2 whitespace-nowrap overflow-hidden text-ellipsis max-w-[300px]">
                    <input v-if="renamingRemote === remoteFilePath(f.name)" :ref="setRenameInputEl" v-model="renameValue" class="rename-input"
                      @click.stop @dblclick.stop
                      @keyup.enter="commitRemoteRename" @keyup.escape="cancelRemoteRename" @blur="onRemoteRenameBlur" />
                    <span v-else class="dir-name" @click.stop="handleRemoteNameClick(f, $event)">
                      <component :is="f.is_dir ? IconFolder : IconFile" :width="14" :height="14" class="mr-1 inline-block align-[-2px]" />{{ f.name }}
                    </span>
                  </td>
                  <td class="py-[3px] px-2 whitespace-nowrap text-right w-[70px]">{{ f.is_dir ? '-' : formatSize(f.size) }}</td>
                  <td class="py-[3px] px-2 whitespace-nowrap w-[100px]">{{ formatTime(f.mod_time) }}</td>
                </tr>
                <tr v-if="sftpStore.getPanel(props.connectionID).files.length === 0">
                  <td colspan="3" class="text-center text-[var(--text-secondary)] p-4">{{ t('sftp.emptyDir') }}</td>
                </tr>
              </tbody>
            </table>
          </div>
        </div>
      </div>

      <!-- Local side -->
      <div class="min-w-0 flex flex-col" :style="{ flex: 4 }">
        <div class="flex items-center px-2 py-1 gap-1 shrink-0 toolbar-wrapper">
          <template v-if="!localEditing">
            <NButton size="tiny" quaternary :disabled="!localHist.canBack.value" :title="t('sftp.navBack')" @click="localNavBack"><IconChevronLeft :width="14" :height="14" /></NButton>
            <NButton size="tiny" quaternary :disabled="!localHist.canForward.value" :title="t('sftp.navForward')" @click="localNavForward"><IconChevronRight :width="14" :height="14" /></NButton>
            <NButton size="tiny" quaternary :disabled="!localParentPath" :title="t('sftp.navUp')" @click="localNavUp"><IconArrowUp :width="14" :height="14" /></NButton>
            <span class="flex-1 overflow-hidden whitespace-nowrap text-[var(--font-size-sm)] select-none cursor-default" @dblclick="startLocalEdit">
              <span class="crumb" @click="navigateLocalTo('/')">/</span>
              <template v-for="p in localCrumbs" :key="p.path">
                <span class="crumb" @click="navigateLocalTo(p.path)">{{ p.name }}</span>
                <span class="text-[var(--text-secondary)]">/</span>
              </template>
              <span v-if="localCollapsedCount > 0" class="crumb" @click.stop="localShowFullCrumbs = true">…</span>
            </span>
            <NButton size="tiny" quaternary :title="t('sftp.editPath')" @click="startLocalEdit"><IconPencil :width="13" :height="13" /></NButton>
          </template>
          <input v-else :ref="setLocalPathEditEl" v-model="localEditPath" class="flex-1 bg-[var(--bg-component)] border border-solid border-[var(--border-color)] rounded-[3px] text-[var(--text-primary)] text-[var(--font-size-sm)] font-mono px-[6px] py-[2px] outline-none"
            @keyup.enter="commitLocalEdit" @keyup.escape="localEditing = false" @blur="commitLocalEdit" />
          <span v-if="localSelected.size > 0" class="select-count" @click="localSelected = new Set()">{{ t('sftp.selectedCount', { n: localSelected.size }) }}</span>
          <NButton size="tiny" quaternary @click="refreshLocal" :title="t('sftp.ctxRefresh')"><IconRefreshCw :width="14" :height="14" /></NButton>
          <NButton size="tiny" quaternary @click="handleOpenInFileManager" :title="t('sftp.openInFileManager')"><IconFolderOpen :width="14" :height="14" /></NButton>
          <NButton size="tiny" quaternary :type="showHidden ? 'primary' : 'default'" @click="showHidden = !showHidden">.*</NButton>
          <NButton size="tiny" quaternary @click="startLocalMkdir" :title="t('sftp.newFolder')"><IconFolderPlus :width="14" :height="14" /></NButton>
          <NButton size="tiny" quaternary :type="localSelected.size > 0 ? 'primary' : 'default'" @click="handleLocalUploadClick" :title="t('sftp.upload')">
            <IconUpload :width="14" :height="14" />
          </NButton>
          <NButton size="tiny" quaternary :type="localSelected.size > 0 ? 'primary' : 'default'" @click="handleDeleteLocal" :title="t('sftp.delete')">
            <IconTrash2 :width="14" :height="14" />
          </NButton>
          <div v-if="localLoading || localLoadingDir || localLoadingFile" class="loading-bar"></div>
        </div>

        <div class="flex-1 flex overflow-hidden min-h-0">
          <div class="flex-1 overflow-y-auto outline-none" ref="localDropRef" tabindex="0"
            :class="{ 'drag-over': localIsDragOver }"
            @keydown="onLocalListKeydown" @click="onLocalListClick" @contextmenu.prevent="onLocalEmptyContext">
            <table class="w-full border-collapse file-table">
            <thead>
              <tr>
                <th class="text-left py-1 px-2 text-[var(--text-secondary)] font-medium text-[var(--font-size-sm)] select-none cursor-pointer hover:text-[var(--text-primary)] max-w-[160px]" @click="toggleLocalSort('name')">{{ t('sftp.name') }} <span class="ml-[2px] text-[10px]" v-if="localSortKey === 'name'">{{ localSortAsc ? '↑' : '↓' }}</span></th>
                <th class="text-right py-1 px-2 text-[var(--text-secondary)] font-medium text-[var(--font-size-sm)] select-none cursor-pointer hover:text-[var(--text-primary)] w-[60px]" @click="toggleLocalSort('size')">{{ t('sftp.size') }} <span class="ml-[2px] text-[10px]" v-if="localSortKey === 'size'">{{ localSortAsc ? '↑' : '↓' }}</span></th>
                <th class="text-left py-1 px-2 text-[var(--text-secondary)] font-medium text-[var(--font-size-sm)] select-none cursor-pointer hover:text-[var(--text-primary)] w-[85px] text-[11px]" @click="toggleLocalSort('time')">{{ t('sftp.modified') }} <span class="ml-[2px] text-[10px]" v-if="localSortKey === 'time'">{{ localSortAsc ? '↑' : '↓' }}</span></th>
              </tr>
            </thead>
            <tbody>
              <tr v-if="creatingLocalFolder" class="file-row">
                <td colspan="3" class="py-[3px] px-2">
                  <span class="dir-name">
                    <IconFolder :width="14" :height="14" class="mr-1 inline-block align-[-2px]" />
                    <input :ref="setRenameInputEl" v-model="renameValue" class="rename-input"
                      @click.stop @dblclick.stop
                      @keyup.enter="commitLocalMkdir" @keyup.escape="cancelLocalMkdir" @blur="onLocalMkdirBlur" />
                  </span>
                </td>
              </tr>
              <tr v-for="f in localFiles" :key="f.name"
                class="file-row"
                :class="{ 'dir-row': f.is_dir, selected: localSelected.has(f.path) }"
                @pointerdown="onLocalRowPointerDown($event, f)"
                @click="handleLocalRowClick(f, $event)"
                @contextmenu.prevent.stop="onLocalRowContext(f, $event)"
              >
                <td class="py-[3px] px-2 whitespace-nowrap overflow-hidden text-ellipsis max-w-[160px]">
                  <input v-if="renamingLocal === f.path" :ref="setRenameInputEl" v-model="renameValue" class="rename-input"
                    @click.stop @dblclick.stop
                    @keyup.enter="commitLocalRename" @keyup.escape="cancelLocalRename" @blur="onLocalRenameBlur" />
                  <span v-else class="dir-name" @click.stop="handleLocalNameClick(f, $event)">
                    <component :is="f.is_dir ? IconFolder : IconFile" :width="14" :height="14" class="mr-1 inline-block align-[-2px]" />
                    {{ f.name }}
                  </span>
                </td>
                <td class="py-[3px] px-2 whitespace-nowrap text-right w-[60px]">{{ f.is_dir ? '-' : formatSize(f.size) }}</td>
                <td class="py-[3px] px-2 whitespace-nowrap w-[85px] text-[11px]">{{ formatTime(f.mod_time) }}</td>
              </tr>
              <tr v-if="localFiles.length === 0">
                <td colspan="3" class="text-center text-[var(--text-secondary)] p-4">{{ t('sftp.emptyDir') }}</td>
              </tr>
            </tbody>
          </table>
        </div>
        </div>
      </div>
    </div>

    <!-- Unified transfer status bar (always visible) -->
    <div class="status-bar">
      <template v-if="hasActiveTransfers">
        <div class="status-bg"><div class="status-fill" :style="{ width: transferSummary(allTransfers).percent + '%' }"></div></div>
        <span class="status-path">{{ transferSummary(allTransfers).path }}</span>
        <span class="status-speed">{{ transferSummary(allTransfers).speed > 0 ? formatSpeed(transferSummary(allTransfers).speed) : '' }}</span>
      </template>
      <div class="status-actions" v-if="hasActiveTransfers">
        <NButton size="tiny" quaternary @click="handleCancelAll" :title="t('sftp.cancelAll')">
          <IconX :width="14" :height="14" />
        </NButton>
      </div>
    </div>

    <!-- 0053 右键菜单（远端/本地共用实例） -->
    <NDropdown trigger="manual" :show="ctxShow" :x="ctxX" :y="ctxY" :options="ctxOptions"
      placement="bottom-start" @select="onCtxSelect" @clickoutside="closeCtx" />
  </div>
</template>

<style scoped>
.toolbar-wrapper {
  position: relative;
  overflow: hidden;
  border-bottom: 1px solid var(--border-color);
}
.thin-border-r { border-right: 1px solid var(--border-color); }

.crumb {
  color: var(--text-secondary);
  cursor: pointer;
}
.crumb:hover {
  color: var(--text-primary);
  text-decoration: underline;
}

/* 0052 行内改名 / 新建目录输入框 */
.rename-input {
  background: var(--bg-component);
  border: 1px solid var(--border-input);
  border-radius: 3px;
  color: var(--text-primary);
  font-size: var(--font-size-sm);
  padding: 0 4px;
  outline: none;
  width: 220px;
  max-width: 100%;
}

/* 0054 选中数 chip */
.select-count {
  flex-shrink: 0;
  font-size: 10px;
  line-height: 16px;
  height: 16px;
  padding: 0 6px;
  border-radius: 8px;
  background: var(--selection);
  color: var(--text-primary);
  white-space: nowrap;
  cursor: pointer;
  user-select: none;
}

/* File tree: allow horizontal scroll so deep/long names don't wrap */
.sftp-tree :deep(.n-tree) {
  width: max-content;
  min-width: 100%;
}
.sftp-tree :deep(.n-tree-node) {
  white-space: nowrap;
}
.sftp-tree :deep(.n-tree-node-content) {
  white-space: nowrap;
}
.sftp-tree :deep(.n-tree-node-content__text) {
  white-space: nowrap;
  max-width: none;
}

.loading-bar {
  position: absolute;
  bottom: -1px;
  left: 0;
  height: 2px;
  width: 100%;
  background: linear-gradient(90deg, transparent, var(--color-primary), transparent);
  animation: loading-slide 0.8s ease-in-out infinite;
}
.loading-bar::after {
  content: '';
  position: absolute;
  top: 0;
  left: -100%;
  width: 100%;
  height: 100%;
  background: linear-gradient(90deg, transparent, var(--color-primary), transparent);
  animation: loading-slide 1.6s ease-in-out 0.4s infinite;
}

@keyframes loading-slide {
  0% { transform: translateX(-100%); }
  100% { transform: translateX(100%); }
}

.file-row { cursor: default; }
.file-row.dir-row .dir-name { cursor: default; }
.file-row:hover { background: var(--hover-overlay); }
.file-row.selected { background: var(--selection); }

.drag-over, :global(.file-drop-target-active) {
  outline: 2px dashed var(--color-primary);
  outline-offset: -2px;
  background: var(--selection) !important;
}

.status-bar {
  position: relative;
  height: 22px;
  flex-shrink: 0;
  display: flex;
  align-items: center;
  justify-content: space-between;
  border-top: 1px solid var(--border-color);
  padding: 0 8px;
  font-size: 11px;
}
.status-bg {
  position: absolute;
  inset: 0;
  background: var(--stat-bar-track);
  overflow: hidden;
}
.status-fill {
  height: 100%;
  background: var(--selection);
  transition: width 0.15s ease;
}
.status-path {
  position: relative;
  z-index: 1;
  flex: 1;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  color: var(--text-primary);
}
.status-speed {
  position: relative;
  z-index: 1;
  flex-shrink: 0;
  margin-left: 8px;
  color: var(--text-primary);
  font-variant-numeric: tabular-nums;
}
.status-actions {
  position: relative;
  z-index: 1;
  display: flex;
  align-items: center;
  gap: 2px;
  flex-shrink: 0;
  margin-left: 8px;
}
</style>
