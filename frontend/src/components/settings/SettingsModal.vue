<script setup lang="ts">
import { ref, reactive, computed, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import {
  NModal, NTabs, NTabPane, NFormItem, NSlider, NSpace,
  NButton, NSelect, NSwitch, NInputNumber, NPopconfirm, NAlert,
} from 'naive-ui'
import { useSettingsStore } from '../../stores/settings'
import type { ShortcutMap } from '../../stores/settings'
import { MCPGetConfig, MCPSetConfig, MCPRegenerateToken } from '../../../bindings/vshell/internal/app/appservice'
import { writeClipboard } from '../../utils/clipboard'

const props = defineProps<{ show: boolean }>()
const emit = defineEmits<{ (e: 'update:show', val: boolean): void }>()

const { t } = useI18n()
const settings = useSettingsStore()

const showModal = computed({
  get: () => props.show,
  set: (v: boolean) => emit('update:show', v),
})

// --- MCP service (ISSUE-0057) ---
const mcp = reactive({ enabled: false, port: 3773, token: '', url: '', running: false })
const mcpError = ref('')
const mcpLoaded = ref(false)
const urlCopied = ref(false)
const tokenCopied = ref(false)
const configCopied = ref(false)

async function loadMcp() {
  try {
    const cfg = await MCPGetConfig()
    mcp.enabled = cfg.enabled
    mcp.port = cfg.port
    mcp.token = cfg.token
    mcp.url = cfg.url
    mcp.running = cfg.running
    mcpError.value = ''
    mcpLoaded.value = true
  } catch (e) {
    mcpError.value = String(e)
  }
}

watch(() => props.show, (v) => { if (v) void loadMcp() })

async function saveMcp() {
  try {
    await MCPSetConfig(mcp.enabled, mcp.port)
    await loadMcp()
  } catch (e) {
    mcpError.value = String(e)
    await loadMcp()
  }
}

async function regenToken() {
  try {
    await MCPRegenerateToken()
    await loadMcp()
  } catch (e) {
    mcpError.value = String(e)
  }
}

// One-shot client config: URL + token pre-filled, paste straight into the
// AI client's MCP settings (ZCode / Claude Code / Cursor share this shape).
const mcpClientConfig = computed(() => JSON.stringify({
  mcpServers: {
    vshell: {
      type: 'http',
      url: mcp.url,
      headers: { Authorization: `Bearer ${mcp.token}` },
    },
  },
}, null, 2))

async function copyText(text: string, flag: 'url' | 'token' | 'config') {
  if (!(await writeClipboard(text))) return
  const target = flag === 'url' ? urlCopied : flag === 'token' ? tokenCopied : configCopied
  target.value = true
  setTimeout(() => { target.value = false }, 1500)
}

const uiFonts = [
  { label: 'System', value: 'system-ui' },
  { label: 'PingFang SC', value: '"PingFang SC", "Helvetica Neue", sans-serif' },
  { label: 'Microsoft YaHei', value: '"Microsoft YaHei", sans-serif' },
  { label: 'Noto Sans SC', value: '"Noto Sans SC", sans-serif' },
  { label: 'Source Han Sans', value: '"Source Han Sans SC", sans-serif' },
  { label: 'Helvetica', value: 'Helvetica, Arial, sans-serif' },
  { label: 'Arial', value: 'Arial, sans-serif' },
]

const terminalFonts = [
  { label: 'Menlo', value: 'Menlo, Monaco, "Courier New", monospace' },
  { label: 'Monaco', value: 'Monaco, Menlo, "Courier New", monospace' },
  { label: 'Courier New', value: '"Courier New", Courier, monospace' },
  { label: 'Source Code Pro', value: '"Source Code Pro", Menlo, monospace' },
  { label: 'JetBrains Mono', value: '"JetBrains Mono", Menlo, monospace' },
  { label: 'Fira Code', value: '"Fira Code", Menlo, monospace' },
  { label: 'Cascadia Code', value: '"Cascadia Code", Menlo, monospace' },
  { label: 'Noto Sans Mono', value: '"Noto Sans Mono", Menlo, monospace' },
]

const colorSchemes = computed(() => [
  { label: t('settings.schemeDefault'), value: 'default' },
  { label: t('settings.schemeSolarizedDark'), value: 'solarized-dark' },
  { label: t('settings.schemeSolarizedLight'), value: 'solarized-light' },
  { label: t('settings.schemeDracula'), value: 'dracula' },
  { label: t('settings.schemeMonokai'), value: 'monokai' },
  { label: t('settings.schemeOneDark'), value: 'one-dark' },
])

const shortcutActions: { key: keyof ShortcutMap; label: string }[] = [
  { key: 'newConnection', label: 'settings.shortcutNewConnection' },
  { key: 'closeTab', label: 'settings.shortcutCloseTab' },
  { key: 'toggleTheme', label: 'settings.shortcutToggleTheme' },
  { key: 'toggleSidebar', label: 'settings.shortcutToggleSidebar' },
  { key: 'focusTerminal', label: 'settings.shortcutFocusTerminal' },
  { key: 'copy', label: 'settings.shortcutCopy' },
  { key: 'paste', label: 'settings.shortcutPaste' },
]

const capturingKey = ref<keyof ShortcutMap | null>(null)

function startCapture(action: keyof ShortcutMap) {
  capturingKey.value = action
}

function onKeyCapture(e: KeyboardEvent) {
  if (!capturingKey.value) return
  e.preventDefault()
  e.stopPropagation()

  const parts: string[] = []
  if (e.metaKey || e.ctrlKey) parts.push('CommandOrControl')
  if (e.shiftKey) parts.push('Shift')
  if (e.altKey) parts.push('Alt')

  const key = e.key
  if (!['Control', 'Shift', 'Alt', 'Meta'].includes(key)) {
    parts.push(key.length === 1 ? key.toUpperCase() : key)
    settings.setShortcut(capturingKey.value, parts.join('+'))
    capturingKey.value = null
  }
}

function formatCombo(combo: string): string {
  return combo.replace(/CommandOrControl/g, navigator.platform.includes('Mac') ? '⌘' : 'Ctrl')
    .replace(/\+/g, ' + ')
}

function findFontValue(options: { value: string }[], current: string): string {
  return options.find(o => o.value === current)?.value || options[0].value
}
</script>

<template>
  <NModal v-model:show="showModal" preset="card" :title="t('settings.title')" style="width: 520px" :mask-closable="true">
    <NTabs type="line" animated>
      <!-- Interface Tab -->
      <NTabPane :name="t('settings.interface')">
        <NSpace vertical :size="16" style="padding: 8px 0">
          <NFormItem :label="t('settings.uiFontFamily')" label-placement="left" :show-feedback="false">
            <NSelect
              :value="findFontValue(uiFonts, settings.uiFontFamily)"
              :options="uiFonts"
              style="width: 260px"
              @update:value="settings.setUIFontFamily"
            />
          </NFormItem>

          <NFormItem :label="t('settings.uiFontSize')" label-placement="left" :show-feedback="false">
            <NSlider v-model:value="settings.uiFontSize" :min="11" :max="18" :step="1" :marks="{ 11: '11', 13: '13', 16: '16', 18: '18' }" style="flex: 1" @update:value="settings.setUIFontSize" />
            <span class="w-8 text-right" style="font-variant-numeric: tabular-nums">{{ settings.uiFontSize }}</span>
          </NFormItem>
        </NSpace>
      </NTabPane>

      <!-- Terminal Tab -->
      <NTabPane :name="t('settings.terminal')">
        <NSpace vertical :size="16" style="padding: 8px 0">
          <NFormItem :label="t('settings.terminalFontFamily')" label-placement="left" :show-feedback="false">
            <NSelect
              :value="findFontValue(terminalFonts, settings.terminalFontFamily)"
              :options="terminalFonts"
              style="width: 260px"
              @update:value="settings.setTerminalFontFamily"
            />
          </NFormItem>

          <NFormItem :label="t('settings.terminalFontSize')" label-placement="left" :show-feedback="false">
            <NSlider v-model:value="settings.terminalFontSize" :min="10" :max="24" :step="1" :marks="{ 10: '10', 14: '14', 18: '18', 24: '24' }" style="flex: 1" @update:value="settings.setTerminalFontSize" />
            <span class="w-8 text-right" style="font-variant-numeric: tabular-nums">{{ settings.terminalFontSize }}</span>
          </NFormItem>

          <NFormItem :label="t('settings.colorScheme')" label-placement="left" :show-feedback="false">
            <NSelect v-model:value="settings.terminalColorScheme" :options="colorSchemes" style="width: 200px" @update:value="settings.setTerminalColorScheme" />
          </NFormItem>
        </NSpace>
      </NTabPane>

      <!-- Shortcuts Tab -->
      <NTabPane :name="t('settings.shortcuts')">
        <NSpace vertical :size="10" style="padding: 8px 0" @keydown="onKeyCapture">
          <div v-for="s in shortcutActions" :key="s.key" class="flex items-center justify-between">
            <span class="text-[var(--font-size-base)] text-[var(--text-primary)]">{{ t(s.label) }}</span>
            <button
              class="bg-[var(--bg-component)] border border-solid border-[var(--border-color)] text-[var(--text-primary)] text-[var(--font-size-sm)] px-3 py-1 rounded-[4px] cursor-pointer min-w-[120px] text-center font-mono transition-colors duration-150 hover:border-[var(--color-primary)]"
              :class="{ '!border-[var(--color-primary)] text-[var(--text-secondary)] !font-sans': capturingKey === s.key }"
              @click="startCapture(s.key)"
            >
              <template v-if="capturingKey === s.key">{{ t('settings.shortcutCaptureHint') }}</template>
              <template v-else>{{ formatCombo(settings.shortcuts[s.key]) }}</template>
            </button>
          </div>
          <NButton size="tiny" @click="settings.resetShortcuts">{{ t('settings.resetShortcuts') }}</NButton>
        </NSpace>
      </NTabPane>

      <!-- AI Access (MCP) Tab -->
      <NTabPane :name="t('settings.mcp')">
        <NSpace vertical :size="14" style="padding: 8px 0">
          <NFormItem :label="t('settings.mcpEnable')" label-placement="left" :show-feedback="false">
            <NSwitch :value="mcp.enabled" :disabled="!mcpLoaded" @update:value="(v: boolean) => { mcp.enabled = v; void saveMcp() }" />
            <span class="ml-3 flex items-center gap-1.5 text-[var(--font-size-sm)] text-[var(--text-secondary)]">
              <span
                class="inline-block w-2 h-2 rounded-full"
                :style="{ backgroundColor: mcp.running ? 'var(--color-success, #18a058)' : 'var(--border-color)' }"
              />
              {{ mcp.running ? t('settings.mcpRunning') : t('settings.mcpStopped') }}
            </span>
          </NFormItem>

          <div class="text-[var(--font-size-sm)] text-[var(--text-secondary)] leading-relaxed">{{ t('settings.mcpEnableDesc') }}</div>

          <NFormItem :label="t('settings.mcpPort')" label-placement="left" :show-feedback="false">
            <NInputNumber
              :value="mcp.port"
              :min="1024"
              :max="65535"
              :show-button="false"
              :disabled="!mcp.enabled"
              style="width: 120px"
              @update:value="(v: number | null) => { mcp.port = v ?? mcp.port }"
              @blur="void saveMcp()"
            />
          </NFormItem>

          <NFormItem :label="t('settings.mcpEndpoint')" label-placement="left" :show-feedback="false">
            <code class="text-[var(--font-size-sm)] px-2 py-1 rounded-[4px] bg-[var(--bg-component)] border border-solid border-[var(--border-color)] truncate max-w-[220px]">{{ mcp.url }}</code>
            <NButton size="tiny" class="ml-2" @click="copyText(mcp.url, 'url')">
              {{ urlCopied ? t('settings.mcpCopied') : t('settings.mcpCopy') }}
            </NButton>
          </NFormItem>

          <NFormItem :label="t('settings.mcpToken')" label-placement="left" :show-feedback="false">
            <code class="text-[var(--font-size-sm)] px-2 py-1 rounded-[4px] bg-[var(--bg-component)] border border-solid border-[var(--border-color)] truncate max-w-[220px]">{{ mcp.token ? mcp.token.slice(0, 6) + '…' : '—' }}</code>
            <NButton size="tiny" class="ml-2" :disabled="!mcp.token" @click="copyText(mcp.token, 'token')">
              {{ tokenCopied ? t('settings.mcpCopied') : t('settings.mcpCopy') }}
            </NButton>
            <NPopconfirm @positive-click="regenToken">
              <template #trigger>
                <NButton size="tiny" class="ml-1" :disabled="!mcpLoaded">{{ t('settings.mcpRegenerate') }}</NButton>
              </template>
              {{ t('settings.mcpSecurityNote') }}
            </NPopconfirm>
          </NFormItem>

          <div>
            <div class="flex items-center justify-between mb-1.5">
              <span class="text-[var(--font-size-sm)] text-[var(--text-secondary)]">{{ t('settings.mcpClientConfig') }}</span>
              <NButton size="tiny" type="primary" :disabled="!mcp.token" @click="copyText(mcpClientConfig, 'config')">
                {{ configCopied ? t('settings.mcpCopied') : t('settings.mcpCopyConfig') }}
              </NButton>
            </div>
            <pre class="m-0 p-2.5 text-[11px] leading-relaxed font-mono bg-[var(--bg-component)] border border-solid border-[var(--border-color)] rounded-[6px] overflow-auto max-h-[150px] whitespace-pre text-[var(--text-primary)]">{{ mcpClientConfig }}</pre>
          </div>

          <NAlert v-if="mcp.enabled" type="warning" :show-icon="true" :bordered="true">
            {{ t('settings.mcpSecurityNote') }}
            <br>
            {{ t('settings.mcpToolNote') }}
          </NAlert>

          <div v-if="mcpError" class="text-[var(--font-size-sm)]" style="color: #d03050">{{ mcpError }}</div>
        </NSpace>
      </NTabPane>
    </NTabs>
  </NModal>
</template>
