<script setup lang="ts">
import { reactive, ref, computed, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import {
  NModal,
  NForm,
  NFormItem,
  NInput,
  NInputNumber,
  NButton,
  NSpace,
  useMessage,
} from 'naive-ui'
import IconX from '~icons/lucide/x'
import { useSSHConfigStore } from '../../stores/sshconfig'
import type { SSHConfigEntry } from '../../types'

const props = defineProps<{
  show: boolean
  /** 编辑的条目下标；null 表示新增 */
  editIndex: number | null
  /** 编辑模式下回填的条目快照 */
  entry?: SSHConfigEntry | null
}>()
const emit = defineEmits<{ (e: 'update:show', val: boolean): void }>()

const { t } = useI18n()
const store = useSSHConfigStore()
const message = useMessage()

const isEdit = computed(() => props.editIndex !== null)

const form = reactive<SSHConfigEntry>({ type: 'Host', pattern: '', directives: [] })
const saving = ref(false)

const showModal = computed({
  get: () => props.show,
  set: (v) => emit('update:show', v),
})

watch(
  () => props.show,
  (visible) => {
    if (!visible) return
    if (props.entry) {
      form.type = props.entry.type
      form.pattern = props.entry.pattern
      form.directives = props.entry.directives.map((d) => ({ ...d }))
    } else {
      form.type = 'Host'
      form.pattern = ''
      form.directives = []
    }
  },
)

function getDirective(key: string): string {
  return form.directives.find((d) => d.key.toLowerCase() === key.toLowerCase())?.value || ''
}

function setDirective(key: string, value: string) {
  const idx = form.directives.findIndex((d) => d.key.toLowerCase() === key.toLowerCase())
  if (idx >= 0) {
    if (value) {
      form.directives[idx] = { key, value }
    } else {
      form.directives.splice(idx, 1)
    }
  } else if (value) {
    form.directives.push({ key, value })
  }
}

function removeDirective(key: string) {
  const idx = form.directives.findIndex((d) => d.key.toLowerCase() === key.toLowerCase())
  if (idx >= 0) form.directives.splice(idx, 1)
}

const commonKeys = ['HostName', 'User', 'Port', 'IdentityFile']
const extraDirectives = () => form.directives.filter((d) => !commonKeys.includes(d.key) && d.key !== '#')

function addDirective() {
  form.directives.push({ key: '', value: '' })
}

async function handleSave() {
  if (!form.pattern.trim()) {
    message.warning(t('sshConfig.hostPatternRequired'))
    return
  }
  saving.value = true
  try {
    const entry: SSHConfigEntry = { type: form.type, pattern: form.pattern.trim(), directives: [...form.directives] }
    if (isEdit.value && props.editIndex !== null) {
      await store.updateEntry(props.editIndex, entry)
    } else {
      await store.addEntry(entry)
    }
    message.success(isEdit.value ? t('sshConfig.entryUpdated') : t('sshConfig.entryCreated'))
    showModal.value = false
  } catch (e: any) {
    message.error(e.message || String(e))
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <NModal v-model:show="showModal" preset="card" :title="isEdit ? t('sshConfig.editHost') : t('sshConfig.addHost')" style="width: 480px" :mask-closable="false">
    <NForm label-placement="left" label-width="100">
      <NFormItem :label="t('sshConfig.hostPattern')">
        <NInput v-model:value="form.pattern" :placeholder="t('sshConfig.hostPatternPlaceholder')" :input-props="{ autocapitalize: 'off', autocomplete: 'off', autocorrect: 'off', spellcheck: false }" />
      </NFormItem>
      <NFormItem :label="t('sshConfig.hostName')">
        <NInput :value="getDirective('HostName')" :placeholder="t('sshConfig.hostNamePlaceholder')" :input-props="{ autocapitalize: 'off', autocomplete: 'off', autocorrect: 'off', spellcheck: false }" @update:value="(v: string) => setDirective('HostName', v)" />
      </NFormItem>
      <NFormItem :label="t('sshConfig.user')">
        <NInput :value="getDirective('User')" :placeholder="t('sshConfig.userPlaceholder')" :input-props="{ autocapitalize: 'off', autocomplete: 'off', autocorrect: 'off', spellcheck: false }" @update:value="(v: string) => setDirective('User', v)" />
      </NFormItem>
      <NFormItem :label="t('sshConfig.port')">
        <NInputNumber :value="parseInt(getDirective('Port')) || null" :min="1" :max="65535" placeholder="22" style="width: 100%" @update:value="(v: number | null) => setDirective('Port', v ? String(v) : '')" />
      </NFormItem>
      <NFormItem :label="t('sshConfig.identityFile')">
        <NInput :value="getDirective('IdentityFile')" :placeholder="t('sshConfig.identityFilePlaceholder')" :input-props="{ autocapitalize: 'off', autocomplete: 'off', autocorrect: 'off', spellcheck: false }" @update:value="(v: string) => setDirective('IdentityFile', v)" />
      </NFormItem>

      <!-- 额外指令 -->
      <NFormItem v-for="(dir, i) in extraDirectives()" :key="i" label=" ">
        <div class="flex items-center gap-1 w-full">
          <!-- Naive 的 .n-input{width:100%} 运行时注入会覆盖 UnoCSS 宽度类，宽度须走内联样式 -->
          <NInput v-model:value="dir.key" size="small" :placeholder="t('sshConfig.directiveKey')" :input-props="{ autocapitalize: 'off', autocomplete: 'off', autocorrect: 'off', spellcheck: false }" style="width: 120px; flex-shrink: 0" />
          <NInput v-model:value="dir.value" size="small" :placeholder="t('sshConfig.directiveValue')" :input-props="{ autocapitalize: 'off', autocomplete: 'off', autocorrect: 'off', spellcheck: false }" style="flex: 1 1 0%; min-width: 0" />
          <button class="directive-remove" @click="removeDirective(dir.key)">
            <IconX :width="10" :height="10" />
          </button>
        </div>
      </NFormItem>
      <NFormItem label=" " :show-feedback="false">
        <NButton size="small" dashed @click="addDirective">{{ t('sshConfig.addDirective') }}</NButton>
      </NFormItem>
    </NForm>
    <template #footer>
      <NSpace justify="end">
        <NButton @click="showModal = false">{{ t('common.cancel') }}</NButton>
        <NButton type="primary" :loading="saving" :disabled="!form.pattern.trim()" @click="handleSave">{{ isEdit ? t('common.update') : t('common.save') }}</NButton>
      </NSpace>
    </template>
  </NModal>
</template>

<style scoped>
.directive-remove {
  background: none;
  border: none;
  color: var(--text-secondary);
  cursor: pointer;
  padding: 2px;
  border-radius: 3px;
  display: flex;
  align-items: center;
  transition: color 0.15s;
}
.directive-remove:hover {
  color: var(--color-error);
}
</style>
