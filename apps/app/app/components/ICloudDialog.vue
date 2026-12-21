<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { ApiError } from '@calbridge/api-client'
import type { Schemas } from '@calbridge/api-client'

// Connects an iCloud account, or with a `grant` replaces its app-specific password. The parent
// sends the request through `submit`, so this component calls no API. The password lives in this
// component only: it is cleared after a success, after a failure and when the dialog closes.
const props = withDefaults(
  defineProps<{
    grant?: Schemas['Grant'] | null
    submit: (input: Schemas['ICloudCredentials']) => Promise<Schemas['Grant']>
  }>(),
  { grant: null },
)
const emit = defineEmits<{ connected: [grant: Schemas['Grant']]; replaced: [grant: Schemas['Grant']] }>()
const open = defineModel<boolean>('open', { required: true })
const { t } = useI18n()

const maxPasswordLength = 128
const replacing = computed(() => props.grant !== null)

const appleId = ref('')
const password = ref('')
const interval = ref(String(defaultPollSeconds))
const appleIdError = ref<string | undefined>()
const passwordError = ref<string | undefined>()
const failure = ref<string | null>(null)
const busy = ref(false)
const form = useTemplateRef<{ focusInvalid: () => void }>('form')

const intervalOptions = computed(() =>
  pollIntervalChoices(defaultPollSeconds).map((choice) => ({
    value: choice.value,
    label: choice.label ? t(choice.label.key, choice.label.n) : '',
  })),
)

function clearErrors() {
  appleIdError.value = undefined
  passwordError.value = undefined
  failure.value = null
}

watch(
  open,
  (isOpen) => {
    password.value = ''
    clearErrors()
    if (isOpen) {
      appleId.value = props.grant?.email ?? ''
      interval.value = String(defaultPollSeconds)
    }
  },
  { immediate: true },
)

// The same checks as the API, so a mistake shows before the request.
function check(): boolean {
  clearErrors()
  const id = appleId.value.trim()
  if (id === '') appleIdError.value = 'errors.field.required'
  else if (!/^[^\s@]+@[^\s@]+$/.test(id) || id.length > 254)
    appleIdError.value = 'errors.field.invalid_format'
  if (password.value === '') passwordError.value = 'errors.field.required'
  else if (password.value.length > maxPasswordLength) passwordError.value = 'errors.field.too_long'
  return appleIdError.value === undefined && passwordError.value === undefined
}

// Two answers need the words of iCloud, not the generic ones.
function failureKey(failed: ReturnType<typeof describeFailure>): string {
  if (failed.code === 'provider_unavailable') return 'icloud.errors.provider_unavailable'
  if (failed.code === 'rate_limited') return 'icloud.errors.rate_limited'
  return failed.messageKey
}

async function send() {
  if (!check()) {
    form.value?.focusInvalid()
    return
  }
  const input: Schemas['ICloudCredentials'] = { apple_id: appleId.value.trim(), app_password: password.value }
  if (!replacing.value) input.poll_interval_seconds = Number(interval.value)
  busy.value = true
  try {
    const grant = await props.submit(input)
    password.value = ''
    open.value = false
    if (replacing.value) emit('replaced', grant)
    else emit('connected', grant)
  } catch (error) {
    password.value = ''
    const failed = describeFailure(error)
    appleIdError.value = failed.fields.apple_id
    passwordError.value = failed.fields.app_password
    failure.value = t(error instanceof ApiError ? failureKey(failed) : failed.messageKey)
    form.value?.focusInvalid()
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <FormDialog
    ref="form"
    v-model:open="open"
    :title="replacing ? t('icloud.replaceTitle') : t('icloud.connectTitle')"
    :description="replacing ? t('icloud.replaceText') : t('icloud.connectText')"
    :submit-label="replacing ? t('icloud.replaceSubmit') : t('icloud.connectSubmit')"
    :busy="busy"
    :failure="failure"
    @submit="send"
  >
    <ul class="list-disc space-y-1 pl-5 text-sm text-muted-foreground">
      <li>{{ t('icloud.twoFactor') }}</li>
      <li>{{ t('icloud.create') }}</li>
      <li>{{ t('icloud.revoked') }}</li>
    </ul>
    <p class="text-sm">
      <a :href="t('icloud.helpUrl')" target="_blank" rel="noopener noreferrer" class="underline">{{
        t('icloud.help')
      }}</a>
    </p>
    <TextField
      v-model="appleId"
      :label="t('icloud.appleId')"
      :hint="replacing ? t('icloud.appleIdFixed') : undefined"
      type="email"
      autocomplete="username"
      :maxlength="254"
      :readonly="replacing"
      required
      :error="appleIdError"
    />
    <TextField
      v-model="password"
      :label="t('icloud.password')"
      :hint="t('icloud.passwordHint')"
      type="password"
      autocomplete="new-password"
      :spellcheck="false"
      required
      :error="passwordError"
    />
    <SelectField
      v-if="!replacing"
      v-model="interval"
      :label="t('icloud.interval')"
      :hint="t('pollInterval.hint')"
      :options="intervalOptions"
    />
  </FormDialog>
</template>
