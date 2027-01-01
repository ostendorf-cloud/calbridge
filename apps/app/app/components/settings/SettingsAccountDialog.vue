<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { AccountState } from '#ui/accounts'
const props = defineProps<{ state: AccountState; open?: boolean }>()
const labels = useAccountLabels()
const result = computed(() => props.state.result.secret ?? props.state.result.codes?.join('\n'))
// An open panel hides the rest of the page from assistive technology a few ticks after it mounts.
// A dialog that opens before that is hidden too, so it waits for the next task.
const ready = ref(false)
onMounted(() => setTimeout(() => (ready.value = true)))
</script>
<template>
  <UiDialog :open="ready && (!!result || open)" @update:open="!$event && state.dismiss()">
    <CustomDialogContent class="max-h-[90dvh] overflow-y-auto" :close-label="labels.dismiss">
      <template v-if="result">
        <UiDialogTitle>{{ state.result.secret ? labels.secret : labels.codes }}</UiDialogTitle>
        <UiDialogDescription class="break-all whitespace-pre-wrap">{{ result }}</UiDialogDescription>
        <UiDialogClose as-child
          ><UiButton>{{ labels.dismiss }}</UiButton></UiDialogClose
        >
      </template>
      <slot v-else />
    </CustomDialogContent>
  </UiDialog>
</template>
