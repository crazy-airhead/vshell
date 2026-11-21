<script setup lang="ts">
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NButton, NTabs, NTabPane, NTooltip, useMessage } from 'naive-ui'
import IconCopy from '~icons/lucide/copy'
import IconRefreshCw from '~icons/lucide/refresh-cw'
import { useCertStore } from '../../stores/cert'
import { writeClipboard } from '../../utils/clipboard'
import CertLogView from './CertLogView.vue'

// Tabbed log panel shared by the wizard and the task log modal: the live
// operation log of the running op plus the server-side acme.sh.log tail.
const props = defineProps<{ logKey: string; connectionID: string }>()

const { t } = useI18n()
const message = useMessage()
const certStore = useCertStore()

const tab = ref('op')
const serverLog = ref('')
const loadingServerLog = ref(false)

async function loadServerLog() {
  if (!props.connectionID) return
  loadingServerLog.value = true
  try {
    serverLog.value = await certStore.readServerLog(props.connectionID)
  } catch (e) {
    serverLog.value = String(e)
  } finally {
    loadingServerLog.value = false
  }
}

// Fetch the server log lazily, the first time the tab is opened.
watch(tab, (v) => {
  if (v === 'server' && !serverLog.value && !loadingServerLog.value) loadServerLog()
})

async function copyServerLog() {
  if (await writeClipboard(serverLog.value)) {
    message.success(t('certs.copyDone'))
  } else {
    message.error(t('certs.copyFailed'))
  }
}
</script>

<template>
  <div class="h-full flex flex-col min-h-0">
    <NTabs v-model:value="tab" type="line" size="small" class="h-full" pane-class="!h-[calc(100%-36px)]">
      <NTabPane name="op" :tab="t('certs.logs')">
        <div class="h-full">
          <CertLogView :log-key="logKey" />
        </div>
      </NTabPane>
      <NTabPane name="server" :tab="t('certs.serverLog')">
        <div class="h-full flex flex-col min-h-0">
          <div class="flex justify-end gap-1 pb-1.5">
            <NTooltip>
              <template #trigger>
                <NButton size="tiny" quaternary :loading="loadingServerLog" @click="loadServerLog">
                  <template #icon><IconRefreshCw :width="14" :height="14" /></template>
                </NButton>
              </template>
              {{ t('common.refresh') }}
            </NTooltip>
            <NTooltip>
              <template #trigger>
                <NButton size="tiny" quaternary :disabled="!serverLog" @click="copyServerLog">
                  <template #icon><IconCopy :width="14" :height="14" /></template>
                </NButton>
              </template>
              {{ t('certs.copyLog') }}
            </NTooltip>
          </div>
          <div
            class="flex-1 min-h-0 overflow-y-auto rounded-[var(--radius-s)] bg-[var(--bg-component)] border border-[var(--border-color)] px-2 py-1.5"
          >
            <pre
              class="font-mono text-[11px] leading-[1.5] text-[var(--text-primary)] whitespace-pre-wrap break-all m-0"
            >{{ serverLog || t('certs.logEmpty') }}</pre>
          </div>
        </div>
      </NTabPane>
    </NTabs>
  </div>
</template>
