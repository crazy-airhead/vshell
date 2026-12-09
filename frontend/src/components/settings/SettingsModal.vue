<script setup lang="ts">
import { ref, reactive, computed, watch, type Component } from 'vue'
import { useI18n } from 'vue-i18n'
import {
  NModal, NFormItem, NSlider, NSpace,
  NButton, NSelect, NSwitch, NInputNumber, NPopconfirm, NAlert,
} from 'naive-ui'
import IconPalette from '~icons/lucide/palette'
import IconSquareTerminal from '~icons/lucide/square-terminal'
import IconKeyboard from '~icons/lucide/keyboard'
import IconBot from '~icons/lucide/bot'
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

// --- Category nav (ISSUE-0058): macOS-style left nav + fixed-size pane,
// so switching pages never resizes the modal (design language §9.1). ---
type SettingsTab = 'interface' | 'terminal' | 'shortcuts' | 'mcp'
const activeTab = ref<SettingsTab>('interface')
const categories: { key: SettingsTab; label: string; icon: Component }[] = [
  { key: 'interface', label: 'settings.interface', icon: IconPalette },
  { key: 'terminal', label: 'settings.terminal', icon: IconSquareTerminal },
  { key: 'shortcuts', label: 'settings.shortcuts', icon: IconKeyboard },
  { key: 'mcp', label: 'settings.mcp', icon: IconBot },
]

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
  <NModal v-model:show="showModal" preset="card" :title="t('settings.title')" style="width: 680px" :mask-closable="true">
    <div class="settings-body">
      <!-- Category nav: same visual grammar as the connection tree
           (14px icon at 70% + 4px gap), selection on --selection. -->
      <nav class="settings-nav" :aria-label="t('settings.title')">
        <button
          v-for="c in categories"
          :key="c.key"
          type="button"
          class="settings-nav-item"
          :class="{ active: activeTab === c.key }"
          :aria-current="activeTab === c.key ? 'page' : undefined"
          @click="activeTab = c.key"
        >
          <component :is="c.icon" class="settings-nav-icon" width="14" height="14" />
          <span class="truncate">{{ t(c.label) }}</span>
        </button>
      </nav>

      <!-- Fixed-height pane: pages taller than the pane scroll internally. -->
      <div class="settings-pane">
        <!-- Interface -->
        <NSpace v-show="activeTab === 'interface'" vertical :size="16">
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

        <!-- Terminal -->
        <NSpace v-show="activeTab === 'terminal'" vertical :size="16">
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
            <NSelect v-model:value="settings.terminalColorScheme" :options="colorSchemes" style="width: 260px" @update:value="settings.setTerminalColorScheme" />
          </NFormItem>
        </NSpace>

        <!-- Shortcuts -->
        <NSpace v-show="activeTab === 'shortcuts'" vertical :size="10" @keydown="onKeyCapture">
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

        <!-- AI Access (MCP) -->
        <NSpace v-show="activeTab === 'mcp'" vertical :size="14">
          <NFormItem :label="t('settings.mcpEnable')" label-placement="left" :show-feedback="false">
            <NSwitch :value="mcp.enabled" :disabled="!mcpLoaded" @update:value="(v: boolean) => { mcp.enabled = v; void saveMcp() }" />
            <span class="ml-3 flex items-center gap-1.5 text-[var(--font-size-sm)] text-[var(--text-secondary)]">
              <span
                class="inline-block w-2 h-2 rounded-full"
                :style="{ backgroundColor: mcp.running ? 'var(--color-success)' : 'var(--border-color)' }"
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
            <pre class="m-0 p-2.5 text-[var(--font-size-sm)] leading-relaxed font-mono bg-[var(--bg-component)] border border-solid border-[var(--border-color)] rounded-[6px] overflow-auto max-h-[150px] whitespace-pre text-[var(--text-primary)]">{{ mcpClientConfig }}</pre>
          </div>

          <NAlert v-if="mcp.enabled" type="warning" :show-icon="true" :bordered="true">
            {{ t('settings.mcpSecurityNote') }}
            <br>
            {{ t('settings.mcpToolNote') }}
          </NAlert>

          <div v-if="mcpError" class="text-[var(--font-size-sm)] text-[var(--color-error)]">{{ mcpError }}</div>
        </NSpace>
      </div>
    </div>
  </NModal>
</template>

<style scoped>
/* Fixed body size: switching pages swaps only the right pane (§9.1). */
.settings-body {
  display: flex;
  height: 460px;
}

.settings-nav {
  flex: none;
  width: 160px;
  display: flex;
  flex-direction: column;
  gap: var(--space-1);
  padding-right: var(--space-6);
  border-right: 1px solid var(--border-color);
}

.settings-nav-item {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  height: var(--control-h);
  padding: 0 var(--space-3);
  border: none;
  border-radius: var(--radius-s);
  background: transparent;
  color: var(--text-primary);
  font: inherit;
  font-size: var(--font-size-base);
  text-align: left;
  cursor: pointer;
  transition: background-color 150ms;
}

.settings-nav-icon {
  flex: none;
  opacity: 0.7;
}

.settings-nav-item:hover { background: var(--hover-gray); }
.settings-nav-item.active { background: var(--selection); }

.settings-pane {
  flex: 1;
  min-width: 0;
  padding-left: var(--space-6);
  overflow-y: auto;
}
</style>
