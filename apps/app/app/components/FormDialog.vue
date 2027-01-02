<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { CircleAlert } from '@lucide/vue'

// A dialog with a form: title, text, the message of a failed request, the fields and the buttons.
// The parent owns the values and sends the request. Input stays when the request fails.
const props = withDefaults(
  defineProps<{
    title: string
    description?: string
    submitLabel: string
    busy?: boolean
    failure?: string | null
    wide?: boolean
  }>(),
  { description: undefined, busy: false, failure: null, wide: false },
)
const emit = defineEmits<{ submit: [] }>()
const open = defineModel<boolean>('open', { required: true })
const { t } = useI18n()
const formId = useId()

// A failure moves the focus to the first field that is wrong. Without one it goes to a field that was
// emptied, or back to the button, because the button was disabled during the request and lost it.
watch(
  () => props.failure,
  async (failure) => {
    await nextTick()
    const form = document.getElementById(formId)
    const invalid = form?.querySelector<HTMLElement>('[aria-invalid="true"]')
    if (invalid) return invalid.focus()
    if (!failure) return
    const empty = [...(form?.querySelectorAll('input') ?? [])].find((input) => input.value === '')
    focusIfLost(empty ?? document.querySelector<HTMLElement>(`button[form="${formId}"]`))
  },
)

/** The parent calls it after it set errors on fields. */
function focusInvalid() {
  void nextTick(() => document.querySelector<HTMLElement>(`[id="${formId}"] [aria-invalid="true"]`)?.focus())
}
defineExpose({ focusInvalid })
</script>

<template>
  <UiDialog v-model:open="open">
    <CustomDialogContent
      :close-label="t('dialog.close')"
      class="max-h-dvh overflow-y-auto"
      :class="wide ? 'sm:max-w-3xl' : 'sm:max-w-xl'"
    >
      <UiDialogHeader>
        <UiDialogTitle>{{ title }}</UiDialogTitle>
        <UiDialogDescription>{{ description ?? title }}</UiDialogDescription>
      </UiDialogHeader>
      <form :id="formId" novalidate class="flex flex-col gap-4" @submit.prevent="emit('submit')">
        <UiAlert v-if="failure" variant="destructive" role="alert">
          <CircleAlert />
          <UiAlertDescription>{{ failure }}</UiAlertDescription>
        </UiAlert>
        <slot />
      </form>
      <CustomDialogFooter :close-label="t('dialog.cancel')">
        <UiButton type="submit" :form="formId" :disabled="busy">{{ submitLabel }}</UiButton>
      </CustomDialogFooter>
    </CustomDialogContent>
  </UiDialog>
</template>
