<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { ApiError, shareLevels } from '@calbridge/api-client'
import type { Schemas } from '@calbridge/api-client'

const open = defineModel<boolean>('open', { required: true })
const { t } = useI18n()
const { offerShare } = useMutations()
const notify = useNotify()
const failureText = useFailureText()

defineProps<{ sources: { value: string; label: string }[] }>()
const source = ref('')
const email = ref('')
const level = ref<Schemas['ShareLevel']>('busy')
const emailError = ref<string | undefined>()
const failure = ref<string | null>(null)

const levelOptions = computed(() => shareLevels.map((value) => ({ value, label: t(`share.level.${value}`) })))

watch(open, (isOpen) => {
  if (isOpen) {
    source.value = ''
    email.value = ''
    level.value = 'busy'
    emailError.value = undefined
    failure.value = null
  }
})

async function submit() {
  emailError.value = undefined
  failure.value = null
  if (!email.value.includes('@')) {
    emailError.value = 'errors.field.invalid_format'
    return
  }
  try {
    await offerShare.mutateAsync({
      ...(source.value ? { source_calendar_id: source.value } : {}),
      email: email.value.trim(),
      level: level.value,
    })
    open.value = false
    notify.success(t('offer.sent'))
  } catch (error) {
    if (error instanceof ApiError && error.problem?.errors?.some((e) => e.field === 'email')) {
      emailError.value = 'errors.field.invalid_format'
    } else {
      failure.value = failureText(error)
    }
  }
}
</script>

<template>
  <FormDialog
    v-model:open="open"
    :title="t('offer.title')"
    :description="t('offer.text')"
    :submit-label="t('offer.submit')"
    :busy="offerShare.isLoading.value"
    :failure="failure"
    @submit="submit"
  >
    <TextField
      v-model="email"
      :label="t('offer.email')"
      :hint="t('offer.emailHint')"
      type="email"
      autocomplete="off"
      required
      :error="emailError"
    />
    <SelectField
      v-model="source"
      :label="t('connections.create.source')"
      :options="[{ value: '', label: t('shares.later') }, ...sources]"
      :hint="t('shares.tracked')"
    />
    <SelectField v-model="level" :label="t('offer.level')" :options="levelOptions" required />
  </FormDialog>
</template>
