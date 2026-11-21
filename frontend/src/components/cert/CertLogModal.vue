<script setup lang="ts">
import { computed, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { NModal, NButton, NSpace } from 'naive-ui'
import { useCertStore } from '../../stores/cert'
import type { CertTask } from '../../types'
import CertLogTabs from './CertLogTabs.vue'

const props = defineProps<{
  show: boolean
  task: CertTask | null
}>()

const emit = defineEmits<{ (e: 'update:show', value: boolean): void }>()

const { t } = useI18n()
const certStore = useCertStore()

const visible = computed({
  get: () => props.show,
  set: (v: boolean) => emit('update:show', v),
})

watch(
  () => props.show,
  (open) => {
    if (open && props.task) {
      certStore.ensureOpLog(props.task.id)
    }
  },
)
</script>

<template>
  <NModal
    v-model:show="visible"
    preset="card"
    :title="task ? t('certs.logTitle', { name: task.primary_domain }) : t('certs.logs')"
    style="width: 680px"
    :mask-closable="true"
  >
    <div class="h-[420px]">
      <CertLogTabs :log-key="task?.id || ''" :connectionID="task?.connection_id || ''" />
    </div>
    <template #footer>
      <NSpace justify="end">
        <NButton @click="visible = false">{{ t('common.cancel') }}</NButton>
      </NSpace>
    </template>
  </NModal>
</template>
