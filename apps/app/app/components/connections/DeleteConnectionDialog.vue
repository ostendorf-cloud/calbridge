<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// Asks what happens to the copies before a connection is deleted.
defineProps<{ shared: boolean }>()
const emit = defineEmits<{ confirm: [copies: 'remove' | 'keep'] }>()
const open = defineModel<boolean>('open', { required: true })
const { t } = useI18n()
const id = useId()
const choices = ['remove', 'keep'] as const
const copies = ref<'remove' | 'keep'>('remove')

// Every opening starts with the choice that leaves nothing behind.
watch(open, (value) => {
  if (value) copies.value = 'remove'
})

function confirm() {
  emit('confirm', copies.value)
  open.value = false
}
</script>

<template>
  <UiAlertDialog v-model:open="open">
    <UiAlertDialogContent>
      <UiAlertDialogHeader>
        <UiAlertDialogTitle>{{ t('connections.delete.title') }}</UiAlertDialogTitle>
        <UiAlertDialogDescription>{{
          shared ? t('shares.remove') : t('connections.delete.text')
        }}</UiAlertDialogDescription>
      </UiAlertDialogHeader>
      <UiRadioGroup
        v-if="!shared"
        v-model="copies"
        :aria-label="t('connections.delete.copies')"
        class="gap-3"
      >
        <div v-for="choice in choices" :key="choice" class="flex items-start gap-2">
          <UiRadioGroupItem
            :id="`${id}-${choice}`"
            :value="choice"
            :aria-describedby="`${id}-${choice}-text`"
            class="mt-0.5"
          />
          <div class="flex flex-col gap-1">
            <label :for="`${id}-${choice}`" class="text-sm font-medium">
              {{ t(`connections.delete.${choice}`) }}
            </label>
            <p :id="`${id}-${choice}-text`" class="text-sm text-muted-foreground">
              {{ t(`connections.delete.${choice}Text`) }}
            </p>
          </div>
        </div>
      </UiRadioGroup>
      <UiAlertDialogFooter>
        <UiAlertDialogCancel class="max-sm:min-h-11">{{ t('dialog.cancel') }}</UiAlertDialogCancel>
        <UiButton class="max-sm:min-h-11" variant="destructive" @click="confirm">{{
          t('connections.delete.confirm')
        }}</UiButton>
      </UiAlertDialogFooter>
    </UiAlertDialogContent>
  </UiAlertDialog>
</template>
