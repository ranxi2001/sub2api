<template>
  <div>
    <label for="site-logo" class="input-label">{{ t('companySites.opening.logoUpload') }}</label>
    <ImageUpload :model-value="error ? '' : logo" mode="image" size="sm" :max-size="300 * 1024"
      :hint="t('companySites.opening.logoHint')" @update:model-value="logo = $event" />
    <input v-if="!uploaded" id="site-logo" v-model.trim="logo" type="url" class="input mt-2"
      :aria-invalid="!!error" :placeholder="t('companySites.opening.logoUrlPlaceholder')" />
    <button v-else-if="error" type="button" class="btn btn-secondary mt-2" @click="logo = ''">{{ t('common.remove') }}</button>
    <p v-if="error" class="input-error-text" aria-live="polite">{{ error }}</p>
  </div>
</template>

<script setup lang="ts">
import { computed, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import ImageUpload from '@/components/common/ImageUpload.vue'
import { validBrandUrl } from './validation'

const logo = defineModel<string>({ required: true })
const invalid = defineModel<boolean>('invalid', { required: true })
const { t } = useI18n()
const uploaded = computed(() => /^data:/i.test(logo.value))
const error = computed(() => invalid.value ? t('companySites.opening.invalidLogo') : '')

watch(logo, (value, _, onCleanup) => {
  if (!uploaded.value) {
    invalid.value = !validBrandUrl(value)
    return
  }
  invalid.value = true
  if (!/^data:image\/(png|jpeg|gif|webp);base64,/i.test(value) || value.split(',')[1].length > 409600) return
  const image = new Image()
  image.onload = () => { invalid.value = image.naturalWidth > 2048 || image.naturalHeight > 2048 }
  onCleanup(() => { image.onload = null })
  image.src = value
}, { immediate: true })
</script>
