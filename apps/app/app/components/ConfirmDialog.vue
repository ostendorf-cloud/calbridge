<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// A dialog that asks before something that cannot be taken back, and names what is lost.
// It closes itself when the person chooses. The parent sends the request.
withDefaults(
  defineProps<{
    title: string
    description: string
    confirmLabel: string
    cancelLabel: string
    destructive?: boolean
    busy?: boolean
  }>(),
  { destructive: true, busy: false },
)
const emit = defineEmits<{ confirm: [] }>()
const open = defineModel<boolean>('open', { required: true })

// The parent hears the choice before the dialog closes, so that it still knows what the choice is about.
function confirm() {
  emit('confirm')
  open.value = false
}
</script>

<template>
  <UiAlertDialog v-model:open="open">
    <UiAlertDialogContent>
      <UiAlertDialogHeader>
        <UiAlertDialogTitle>{{ title }}</UiAlertDialogTitle>
        <UiAlertDialogDescription class="wrap-anywhere">{{ description }}</UiAlertDialogDescription>
      </UiAlertDialogHeader>
      <UiAlertDialogFooter>
        <UiAlertDialogCancel class="max-sm:min-h-11">{{ cancelLabel }}</UiAlertDialogCancel>
        <UiButton
          class="max-sm:min-h-11"
          :variant="destructive ? 'destructive' : 'default'"
          :disabled="busy"
          @click="confirm"
        >
          {{ confirmLabel }}
        </UiButton>
      </UiAlertDialogFooter>
    </UiAlertDialogContent>
  </UiAlertDialog>
</template>
