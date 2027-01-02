<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { Ellipsis } from '@lucide/vue'

// The panel at the side that shows one tile in full. It is a dialog: the focus stays inside, and the
// caller decides where it goes on closing. On a phone it fills the screen. Keep it mounted and before
// the dialogs it opens: each one is added to the end of the page when it is mounted, and the last one
// lies on top.
const props = withDefaults(
  defineProps<{
    title: string
    subtitle?: string
    /** The name of the button with the three dots. */
    menuLabel?: string
    /** A click beside the panel does nothing. */
    persistent?: boolean
  }>(),
  { subtitle: undefined, menuLabel: undefined, persistent: false },
)
const open = defineModel<boolean>('open', { required: true })
const emit = defineEmits<{ closeAutoFocus: [event: Event] }>()
const { t } = useI18n()

// A click on a message in the corner is not a click beside the panel.
function outside(event: Event) {
  const target = (event as CustomEvent<{ originalEvent?: Event }>).detail?.originalEvent?.target
  const inToast = target instanceof Element && target.closest('[data-sonner-toaster]') !== null
  if (props.persistent || inToast) event.preventDefault()
}
</script>

<template>
  <UiSheet v-model:open="open">
    <CustomSheetContent
      :close-label="t('dialog.close')"
      v-bind="subtitle ? {} : { 'aria-describedby': null }"
      class="w-full gap-4.5 overflow-y-auto bg-card p-6 text-sm wrap-anywhere text-card-foreground motion-reduce:animate-none! motion-reduce:transition-none max-sm:px-4 max-sm:py-5 sm:w-130 sm:max-w-130 [&_[data-slot=dialog-close]]:top-7.5 [&_[data-slot=dialog-close]]:right-6 max-sm:[&_[data-slot=dialog-close]]:top-6.5 max-sm:[&_[data-slot=dialog-close]]:right-4"
      @interact-outside="outside"
      @close-auto-focus="emit('closeAutoFocus', $event)"
    >
      <UiSheetHeader
        class="min-h-11 shrink-0 flex-row flex-wrap items-center gap-3 p-0"
        :class="$slots.menu ? 'pr-21' : 'pr-10'"
      >
        <slot name="mark" />
        <div class="min-w-0 flex-1 basis-32">
          <UiSheetTitle class="text-base">{{ title }}</UiSheetTitle>
          <UiSheetDescription v-if="subtitle">{{ subtitle }}</UiSheetDescription>
        </div>
      </UiSheetHeader>
      <div v-if="$slots.menu" class="absolute top-7.5 right-16 max-sm:top-6.5 max-sm:right-14">
        <UiDropdownMenu>
          <UiDropdownMenuTrigger as-child>
            <UiButton variant="ghost" size="icon-sm" :aria-label="menuLabel"><Ellipsis /></UiButton>
          </UiDropdownMenuTrigger>
          <UiDropdownMenuContent align="end"><slot name="menu" /></UiDropdownMenuContent>
        </UiDropdownMenu>
      </div>
      <slot />
    </CustomSheetContent>
  </UiSheet>
</template>
