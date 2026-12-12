<template>
  <BaseDialog :show="true" :title="title" width="wide" :show-close-button="!saving" @close="close">
    <p v-if="loading" role="status" class="text-sm text-gray-500">{{ t('common.loading') }}</p>
    <template v-else-if="bank">
      <form v-if="editor" id="pelican-bank-editor" class="space-y-4" @submit.prevent="save">
        <label class="block text-sm font-medium">
          {{ t('pelicanTests.bank.prompt') }}
          <textarea v-model="editor.prompt" class="input mt-2 w-full" rows="6" required maxlength="32000"
            :disabled="saving" data-testid="pelican-bank-prompt" :placeholder="t('pelicanTests.bank.placeholder')" />
          <span class="mt-1 block text-xs font-normal text-gray-500 dark:text-gray-400">{{ t('pelicanTests.editor.promptHint') }}</span>
        </label>
        <label class="block text-sm font-medium">
          {{ t('pelicanTests.bank.criteria') }}
          <textarea v-model="editor.criteria" class="input mt-2 w-full" rows="4" :disabled="saving"
            data-testid="pelican-bank-criteria" :placeholder="t('pelicanTests.bank.criteriaHint')" />
        </label>
      </form>
      <div v-else-if="deleting" class="space-y-4 text-sm">
        <p>{{ t('pelicanTests.bank.deleteHint') }}</p>
        <p class="whitespace-pre-wrap break-words rounded-lg bg-gray-50 p-4 dark:bg-dark-800">{{ deleting.prompt }}</p>
      </div>
      <template v-else>
        <p class="text-sm leading-6 text-gray-500 dark:text-gray-400">{{ t('pelicanTests.bank.hint') }}</p>
        <ol class="mt-3 divide-y divide-gray-200 dark:divide-dark-700">
          <li v-for="(entry, index) in bank.questions" :key="entry.id" class="flex gap-3 py-4" data-testid="pelican-bank-item">
            <span class="flex h-7 w-7 shrink-0 items-center justify-center rounded-lg bg-primary-50 text-xs font-semibold text-primary-700 dark:bg-primary-900/30 dark:text-primary-300">{{ index + 1 }}</span>
            <div class="min-w-0 flex-1">
              <p class="whitespace-pre-wrap break-words text-sm leading-6">{{ entry.prompt }}</p>
              <details v-if="entry.criteria.length" class="mt-1.5 text-xs text-gray-500 dark:text-gray-400">
                <summary class="cursor-pointer">{{ t('pelicanTests.bank.review', { count: entry.criteria.length }) }}</summary>
                <ul class="ml-4 mt-2 list-disc space-y-1">
                  <li v-for="line in entry.criteria" :key="line" class="break-words">{{ line }}</li>
                </ul>
              </details>
              <div class="mt-3 flex gap-5 text-sm">
                <button class="inline-flex items-center gap-1 text-primary-600 hover:underline dark:text-primary-400"
                  data-testid="pelican-bank-edit" @click="edit(entry)">
                  <Icon name="edit" size="xs" />{{ t('pelicanTests.plans.edit') }}
                </button>
                <button class="inline-flex items-center gap-1 text-red-600 enabled:hover:underline disabled:cursor-not-allowed disabled:opacity-40 dark:text-red-400"
                  data-testid="pelican-bank-delete" :disabled="bank.questions.length === 1" @click="deleting = entry">
                  <Icon name="trash" size="xs" />{{ t('pelicanTests.plans.delete') }}
                </button>
              </div>
            </div>
          </li>
        </ol>
      </template>
    </template>
    <p v-if="error" role="alert" class="mt-3 text-sm text-red-600 dark:text-red-400">{{ error }}</p>
    <template #footer>
      <div class="flex w-full flex-wrap items-center justify-end gap-3">
        <template v-if="editor || deleting">
          <button class="btn btn-secondary" :disabled="saving" @click="cancel">{{ t('pelicanTests.editor.cancel') }}</button>
          <button v-if="conflict" class="btn btn-primary" @click="load">{{ t('pelicanTests.bank.reload') }}</button>
          <button v-else-if="editor" class="btn btn-primary" form="pelican-bank-editor" type="submit" data-testid="pelican-bank-save"
            :disabled="saving || !editor.prompt.trim()">{{ t(saving ? 'pelicanTests.showcase.saving' : 'pelicanTests.editor.save') }}</button>
          <button v-else class="btn btn-danger" :disabled="saving" data-testid="pelican-bank-confirm-delete" @click="save">
            {{ t('pelicanTests.plans.delete') }}
          </button>
        </template>
        <template v-else-if="bank">
          <span class="mr-auto w-full text-xs text-gray-500 dark:text-gray-400 sm:w-auto" role="status">
            <span v-if="saved" class="mr-2 text-primary-600 dark:text-primary-400">{{ t('common.saved') }}</span>
            {{ t('pelicanTests.bank.count', { count: bank.questions.length }) }}
          </span>
          <button class="btn btn-secondary" @click="close">{{ t('pelicanTests.history.close') }}</button>
          <button class="btn btn-primary inline-flex items-center gap-1" :disabled="bank.questions.length >= 100"
            data-testid="pelican-bank-add" @click="edit()"><Icon name="plus" size="sm" />{{ t('pelicanTests.bank.add') }}</button>
        </template>
        <button v-else-if="!loading" class="btn btn-secondary" @click="load">{{ t('pelicanTests.refresh') }}</button>
      </div>
    </template>
  </BaseDialog>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import BaseDialog from '@/components/common/BaseDialog.vue'
import Icon from '@/components/icons/Icon.vue'
import { pelicanTestsAPI, type PelicanQuestionBank, type PelicanQuestionEntry } from '@/api/admin/pelicanTests'
import { extractApiErrorCode } from '@/utils/apiError'
import { pelicanQuestionRound } from '@/utils/pelicanQuestionRound'

const emit = defineEmits<{ close: [] }>()
const { t } = useI18n()
const bank = ref<PelicanQuestionBank | null>(null)
const editor = ref<{ id: string; prompt: string; criteria: string } | null>(null)
const deleting = ref<PelicanQuestionEntry | null>(null)
const loading = ref(false)
const saving = ref(false)
const saved = ref(false)
const conflict = ref(false)
const error = ref('')
const title = computed(() => {
  if (editor.value) return t(editor.value.id ? 'pelicanTests.bank.edit' : 'pelicanTests.bank.add')
  return t(deleting.value ? 'pelicanTests.bank.delete' : 'pelicanTests.bank.title')
})

function close() {
  if (!saving.value) emit('close')
}

function cancel() {
  editor.value = null
  deleting.value = null
  conflict.value = false
  error.value = ''
}

async function load() {
  cancel()
  bank.value = null
  saved.value = false
  loading.value = true
  try {
    bank.value = await pelicanTestsAPI.getQuestionBank()
  } catch {
    error.value = t('pelicanTests.loadError')
  } finally {
    loading.value = false
  }
}

function edit(entry?: PelicanQuestionEntry) {
  editor.value = { id: entry?.id ?? '', prompt: entry?.prompt ?? '', criteria: entry?.criteria.join('\n') ?? '' }
}

async function save() {
  if (saving.value || conflict.value || !bank.value) return
  let questions = bank.value.questions
  if (editor.value) {
    const { id, prompt, criteria } = editor.value
    const entry = { id, prompt: prompt.trim(), criteria: criteria.split('\n').map(line => line.trim()).filter(Boolean) }
    if (!entry.prompt) return
    questions = id ? questions.map(q => q.id === id ? entry : q) : [...questions, entry]
  } else if (deleting.value && questions.length > 1) {
    questions = questions.filter(q => q.id !== deleting.value?.id)
  } else {
    return
  }
  saving.value = true
  error.value = ''
  try {
    const previous = bank.value.revision
    bank.value = await pelicanTestsAPI.updateQuestionBank({ revision: previous, questions })
    if (bank.value.revision !== previous) pelicanQuestionRound.value = null
    saved.value = true
    cancel()
  } catch (err) {
    const code = extractApiErrorCode(err)
    conflict.value = code === 'PELICAN_BANK_CONFLICT'
    const messages: Record<string, string> = {
      PELICAN_BANK_CONFLICT: 'pelicanTests.bank.conflict',
      DUPLICATE_PELICAN_PROMPT: 'pelicanTests.bank.duplicate',
      INVALID_PELICAN_PROMPT: 'pelicanTests.bank.invalidPrompt',
      INVALID_PELICAN_CRITERIA: 'pelicanTests.bank.invalidCriteria',
    }
    error.value = t(messages[code ?? ''] ?? 'pelicanTests.editor.saveFailed')
  } finally {
    saving.value = false
  }
}

onMounted(load)
</script>
