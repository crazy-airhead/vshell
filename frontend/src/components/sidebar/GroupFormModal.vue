<script setup lang="ts">
import { ref, computed, watch, nextTick } from 'vue'
import { useI18n } from 'vue-i18n'
import { NModal, NForm, NFormItem, NInput, NButton, NSpace, useMessage } from 'naive-ui'
import type { InputInst } from 'naive-ui'
import { useConnectionStore } from '../../stores/connection'
import type { Group } from '../../types'

const props = defineProps<{
  show: boolean
  /** 编辑的分组；null 表示新建 */
  editGroup?: Group | null
  /** 新建模式下的父分组 ID（null 为顶层） */
  parentID?: string | null
}>()
const emit = defineEmits<{ (e: 'update:show', val: boolean): void }>()

const { t } = useI18n()
const store = useConnectionStore()
const message = useMessage()

const isEdit = computed(() => !!props.editGroup)

const name = ref('')
const saving = ref(false)
const nameInputRef = ref<InputInst | null>(null)

const showModal = computed({
  get: () => props.show,
  set: (v) => emit('update:show', v),
})

watch(
  () => props.show,
  (visible) => {
    if (!visible) return
    name.value = props.editGroup ? props.editGroup.name : ''
    // 弹出即聚焦输入框，保留原内联输入「即开即输」的键盘习惯（Esc 关闭由 NModal 提供）
    nextTick(() => nameInputRef.value?.focus())
  },
)

async function handleSave() {
  const trimmed = name.value.trim()
  if (!trimmed) {
    message.warning(t('group.nameRequired'))
    return
  }
  saving.value = true
  try {
    if (props.editGroup) {
      await store.updateGroup(props.editGroup.id, trimmed)
    } else {
      await store.createGroup(trimmed, props.parentID ?? null)
    }
    showModal.value = false
  } catch (e: any) {
    message.error(t('connection.failed', { error: e }))
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <NModal
    v-model:show="showModal"
    preset="card"
    :title="isEdit ? t('group.renameGroup') : t('group.newGroup')"
    style="width: 360px"
    :mask-closable="false"
  >
    <NForm label-placement="left" label-width="90">
      <NFormItem :label="t('group.nameLabel')">
        <NInput
          ref="nameInputRef"
          v-model:value="name"
          :placeholder="isEdit ? t('group.renamePlaceholder') : t('group.namePlaceholder')"
          :input-props="{ autocapitalize: 'off', autocomplete: 'off', autocorrect: 'off', spellcheck: false }"
          @keydown.enter="handleSave"
        />
      </NFormItem>
    </NForm>
    <template #footer>
      <NSpace justify="end">
        <NButton @click="showModal = false">{{ t('common.cancel') }}</NButton>
        <NButton type="primary" :loading="saving" :disabled="!name.trim()" @click="handleSave">
          {{ isEdit ? t('common.update') : t('common.save') }}
        </NButton>
      </NSpace>
    </template>
  </NModal>
</template>
