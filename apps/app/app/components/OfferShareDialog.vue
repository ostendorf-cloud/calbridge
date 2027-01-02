<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { shareLevels } from '@calbridge/api-client'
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
const form = useTemplateRef<{ focusInvalid: () => void }>('form')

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
  if (!isEmailAddress(email.value.trim())) {
    emailError.value = 'errors.email'
    form.value?.focusInvalid()
    return
  }
  try {
    const offer = await offerShare.mutateAsync({
      ...(source.value ? { source_calendar_id: source.value } : {}),
      email: email.value.trim(),
      level: level.value,
    })
    open.value = false
    // An API before this field leaves it out.
    if (offer.email_sent === false) notify.error(t('offer.emailFailed'))
    else notify.success(t('offer.sent'))
  } catch (error) {
    emailError.value = emailMessageKey(describeFailure(error).fields.email)
    if (emailError.value) {
      form.value?.focusInvalid()
    } else {
      failure.value = failureText(error)
    }
  }
}
</script>

<template>
  <FormDialog
    ref="form"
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
