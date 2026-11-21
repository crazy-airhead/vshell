<script setup lang="ts">
import { ref, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { NEmpty, NModal, NCheckbox, NButton, NSpace, NPopconfirm, useMessage } from 'naive-ui'
import IconCheckCircle from '~icons/lucide/check-circle'
import IconXCircle from '~icons/lucide/x-circle'
import IconPencil from '~icons/lucide/pencil'
import IconTrash2 from '~icons/lucide/trash-2'
import { useSSHConfigStore } from '../../stores/sshconfig'
import { useTerminalStore } from '../../stores/terminal'
import { useConnectionStore } from '../../stores/connection'
import { newFormData, AuthType } from '../../stores/connection'
import type { ConnectionFormData } from '../../stores/connection'
import SSHConfigEntryModal from './SSHConfigEntryModal.vue'
import ConnectionFormModal from '../sidebar/ConnectionFormModal.vue'
import type { SSHConfigEntry, SSHConfigImportCandidate } from '../../types'

const { t } = useI18n()
const store = useSSHConfigStore()
const terminalStore = useTerminalStore()
const connectionStore = useConnectionStore()
const message = useMessage()

// Import modal state
const showImportModal = ref(false)
const importCandidates = ref<SSHConfigImportCandidate[]>([])
const selectedPatterns = ref<Set<string>>(new Set())
const importing = ref(false)
const loadingCandidates = ref(false)

// Entry add/edit modal state（editIndex 为 null 表示新增）
const showEntryModal = ref(false)
const editIndex = ref<number | null>(null)
const editingEntry = ref<SSHConfigEntry | null>(null)

// Connection form modal state
const showConnModal = ref(false)
const prefillData = ref<ConnectionFormData | null>(null)

onMounted(() => {
  store.loadEntries()
})

function openEditModal(index: number, entry: SSHConfigEntry) {
  editIndex.value = index
  editingEntry.value = { ...entry, directives: entry.directives.map((d) => ({ ...d })) }
  showEntryModal.value = true
}

function handleAdd() {
  editIndex.value = null
  editingEntry.value = null
  showEntryModal.value = true
}

function handleDelete(index: number) {
  store.deleteEntry(index).catch((e: any) => message.error(e.message || String(e)))
}

async function openImportModal() {
  selectedPatterns.value = new Set()
  loadingCandidates.value = true
  showImportModal.value = true
  try {
    importCandidates.value = await store.getImportCandidates()
  } catch (e: any) {
    message.error(e.message || String(e))
  } finally {
    loadingCandidates.value = false
  }
}

function toggleSelectAll() {
  if (selectedPatterns.value.size === importCandidates.value.length) {
    selectedPatterns.value = new Set()
  } else {
    selectedPatterns.value = new Set(importCandidates.value.map((c) => c.pattern))
  }
}

function togglePattern(pattern: string) {
  const next = new Set(selectedPatterns.value)
  if (next.has(pattern)) {
    next.delete(pattern)
  } else {
    next.add(pattern)
  }
  selectedPatterns.value = next
}

async function handleImport() {
  if (selectedPatterns.value.size === 0) {
    message.warning(t('sshConfig.importNothingSelected'))
    return
  }
  importing.value = true
  try {
    await store.importHosts([...selectedPatterns.value])
    await connectionStore.loadConnections()
    message.success(t('sshConfig.imported', { count: selectedPatterns.value.size }))
    showImportModal.value = false
  } catch (e: any) {
    message.error(e.message || String(e))
  } finally {
    importing.value = false
  }
}

async function handleAddAsConnection() {
  if (selectedPatterns.value.size === 0) {
    message.warning(t('sshConfig.importNothingSelected'))
    return
  }
  const pattern = [...selectedPatterns.value][0]
  try {
    const detail = await store.getHostDetail(pattern)
    if (!detail) {
      message.error(t('sshConfig.importNothingSelected'))
      return
    }
    const form: ConnectionFormData = {
      ...newFormData(),
      name: detail.pattern,
      host: detail.hostname || detail.pattern,
      port: detail.port,
      username: detail.user || 'root',
      authType: detail.private_key ? AuthType.AuthPrivateKey : AuthType.AuthPassword,
      privateKey: detail.private_key || '',
    }
    prefillData.value = form
    showConnModal.value = true
    showImportModal.value = false
  } catch (e: any) {
    message.error(e.message || String(e))
  }
}

function isAllSelected() {
  return importCandidates.value.length > 0 && selectedPatterns.value.size === importCandidates.value.length
}

async function handleEditRaw() {
  const EDITOR_TAB_ID = 'ssh-config-raw'
  try {
    const content = await store.readRaw()
    terminalStore.addEditorTab(EDITOR_TAB_ID, '~/.ssh/config', content, '~/.ssh/config')
  } catch (e: any) {
    message.error(e.message || String(e))
  }
}

function displayMeta(entry: SSHConfigEntry): string {
  const parts: string[] = []
  const h = entry.directives.find((d) => d.key === 'HostName')?.value
  const u = entry.directives.find((d) => d.key === 'User')?.value
  const p = entry.directives.find((d) => d.key === 'Port')?.value
  if (u) parts.push(u)
  if (h) parts.push('@' + h)
  if (p && p !== '22') parts.push(':' + p)
  return parts.length ? parts.join('') : ''
}

/* 壳层头部动作（AppShell #actions，设计语言 §4.3） */
defineExpose({
  refresh: () => store.loadEntries(),
  handleEditRaw,
  handleAdd,
  openImportModal,
})
</script>

<template>
  <div class="flex flex-col h-full overflow-hidden bg-[var(--bg-island)]">
    <div class="flex-1 overflow-y-auto py-1">
      <div v-if="store.entries.length === 0 && !store.loading" class="px-3 py-10 flex-center">
        <NEmpty :description="t('sshConfig.noEntries')" />
      </div>

      <div
        v-for="(entry, index) in store.entries"
        :key="index"
        class="group flex items-center justify-between px-3 py-2 transition-colors duration-150 hover:bg-[var(--hover-overlay)]"
      >
        <div class="flex-1 min-w-0">
          <div class="flex items-center gap-[6px]">
            <span class="text-[10px] py-[1px] px-[5px] rounded-[3px] bg-[var(--color-primary)] text-white font-semibold leading-[1.4] shrink-0">Host</span>
            <span class="text-[var(--font-size-base)] text-[var(--text-primary)] font-medium whitespace-nowrap overflow-hidden text-ellipsis">{{ entry.pattern }}</span>
          </div>
          <div v-if="displayMeta(entry)" class="text-[11px] text-[var(--text-secondary)] mt-[2px] ml-[40px] whitespace-nowrap overflow-hidden text-ellipsis">{{ displayMeta(entry) }}</div>
        </div>
        <div class="flex gap-[2px] shrink-0 opacity-0 group-hover:opacity-100 transition-opacity duration-150">
          <button class="entry-action-btn" @click.stop="openEditModal(index, entry)" :title="t('common.edit')">
            <IconPencil :width="12" :height="12" />
          </button>
          <NPopconfirm @positive-click="handleDelete(index)">
            <template #trigger>
              <button class="entry-action-btn entry-action-danger" @click.stop :title="t('common.delete')">
                <IconTrash2 :width="12" :height="12" />
              </button>
            </template>
            {{ t('sshConfig.deleteConfirm', { name: entry.pattern }) }}
          </NPopconfirm>
        </div>
      </div>
    </div>

    <!-- Entry Add/Edit Modal -->
    <SSHConfigEntryModal v-model:show="showEntryModal" :edit-index="editIndex" :entry="editingEntry" />

    <!-- Import Modal -->
    <NModal v-model:show="showImportModal" preset="card" :title="t('sshConfig.importHosts')" style="width: 640px" :mask-closable="false">
      <p class="text-[var(--text-secondary)] mb-3 text-sm">{{ t('sshConfig.importHostsDesc') }}</p>

      <div v-if="loadingCandidates" class="py-8 flex-center">
        <span class="text-[var(--text-secondary)]">{{ t('common.refresh') }}...</span>
      </div>

      <div v-else-if="importCandidates.length === 0" class="py-8 flex-center">
        <NEmpty :description="t('sshConfig.noEntries')" />
      </div>

      <template v-else>
        <div class="mb-2 flex items-center gap-2">
          <NButton size="small" text @click="toggleSelectAll">
            {{ isAllSelected() ? t('sshConfig.importDeselectAll') : t('sshConfig.importSelectAll') }}
          </NButton>
          <span class="text-xs text-[var(--text-secondary)]">{{ selectedPatterns.size }} / {{ importCandidates.length }}</span>
        </div>

        <div class="max-h-80 overflow-y-auto">
          <div
            v-for="candidate in importCandidates"
            :key="candidate.pattern"
            class="flex items-center gap-3 py-2 px-1 border-b border-[var(--border-color)] last:border-b-0 cursor-pointer hover:bg-[var(--hover-overlay)]"
            @click="togglePattern(candidate.pattern)"
          >
            <NCheckbox :checked="selectedPatterns.has(candidate.pattern)" @click.stop="togglePattern(candidate.pattern)" />
            <div class="flex-1 min-w-0">
              <div class="text-sm font-medium text-[var(--text-primary)] truncate">{{ candidate.pattern }}</div>
              <div class="text-xs text-[var(--text-secondary)] flex flex-wrap gap-x-3 gap-y-0.5 mt-0.5">
                <span v-if="candidate.hostname">{{ candidate.hostname }}:{{ candidate.port }}</span>
                <span v-else>{{ candidate.pattern }}:{{ candidate.port }}</span>
                <span v-if="candidate.user">{{ candidate.user }}</span>
                <span v-if="candidate.identity_file" class="flex items-center gap-1">
                  <IconCheckCircle v-if="candidate.has_key" :width="12" :height="12" class="text-green-500" />
                  <IconXCircle v-else :width="12" :height="12" class="text-red-400" />
                  {{ candidate.identity_file }}
                </span>
              </div>
            </div>
          </div>
        </div>
      </template>

      <template #footer>
        <NSpace justify="end">
          <NButton @click="showImportModal = false">{{ t('common.cancel') }}</NButton>
          <NButton :disabled="selectedPatterns.size === 0" @click="handleAddAsConnection">
            {{ t('sshConfig.importAsConnection') }}
          </NButton>
          <NButton type="primary" :loading="importing" :disabled="selectedPatterns.size === 0" @click="handleImport">
            {{ t('sshConfig.directImport') }} ({{ selectedPatterns.size }})
          </NButton>
        </NSpace>
      </template>
    </NModal>

    <ConnectionFormModal v-model:show="showConnModal" :prefill-data="prefillData" />
  </div>
</template>

<style scoped>
.entry-action-btn {
  background: none;
  border: none;
  color: var(--text-secondary);
  cursor: pointer;
  padding: 4px 6px;
  border-radius: 3px;
  display: flex;
  align-items: center;
  justify-content: center;
  transition: color 0.15s, background 0.15s;
}
.entry-action-btn:hover {
  color: var(--text-primary);
  background: var(--hover-overlay);
}
.entry-action-danger:hover {
  color: var(--color-error);
}
</style>
