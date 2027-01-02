<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { ArrowDown, ArrowUp, ChevronRight, Trash2 } from '@lucide/vue'
import { connectionRuleActions } from '@calbridge/api-client'

// One rule as a row with its condition and its action in words. A click opens its fields in place.
// The parent owns the rule and whether it is open.
const props = defineProps<{ number: number; last: boolean; error?: string }>()
const rule = defineModel<DraftRule>('rule', { required: true })
const open = defineModel<boolean>('open', { required: true })
const emit = defineEmits<{ move: [by: -1 | 1]; remove: [] }>()
const { t } = useI18n()
const id = useId()

const actionOptions = computed(() =>
  connectionRuleActions.map((value) => ({ value, label: t(`connections.action.${value}`) })),
)
const condition = computed(() => {
  const word = rule.value.titleWord.trim()
  const parts = [
    word ? t('connections.condition.word', { word }) : '',
    rule.value.allDay ? t('connections.condition.allDay') : '',
    rule.value.weekend ? t('connections.condition.weekend') : '',
    rule.value.private ? t('connections.condition.private') : '',
  ].filter(Boolean)
  return parts.join(' · ') || t('connections.condition.none')
})
const number = computed(() => ({ number: props.number }))
</script>

<template>
  <div class="border-b">
    <button
      type="button"
      class="flex w-full items-center gap-3 rounded-md py-3 text-left outline-none focus-visible:ring-3 focus-visible:ring-ring"
      :aria-expanded="open"
      :aria-controls="open ? id : undefined"
      @click="open = !open"
    >
      <span class="min-w-0 flex-1">
        <span class="block">{{ condition }}</span>
        <span class="block text-muted-foreground">{{ t(`connections.action.${rule.action}`) }}</span>
      </span>
      <ChevronRight class="size-4 shrink-0" :class="open ? 'rotate-90' : undefined" aria-hidden="true" />
    </button>
    <fieldset v-if="open" :id="id" class="flex min-w-0 flex-col gap-3 pb-4">
      <legend class="sr-only">{{ t('connections.panel.rule', number) }}</legend>
      <TextField
        v-model="rule.titleWord"
        :label="t('connections.panel.titleWord')"
        :hint="t('connections.panel.titleWordHint')"
        :maxlength="100"
      />
      <div class="flex flex-col gap-2">
        <label class="flex items-center gap-2">
          <UiCheckbox :model-value="rule.allDay" @update:model-value="rule.allDay = $event === true" />
          {{ t('connections.panel.onlyAllDay') }}
        </label>
        <label class="flex items-center gap-2">
          <UiCheckbox :model-value="rule.weekend" @update:model-value="rule.weekend = $event === true" />
          {{ t('connections.panel.onlyWeekend') }}
        </label>
        <label class="flex items-center gap-2">
          <UiCheckbox :model-value="rule.private" @update:model-value="rule.private = $event === true" />
          {{ t('connections.panel.onlyPrivate') }}
        </label>
      </div>
      <SelectField
        v-model="rule.action"
        :label="t('connections.panel.action')"
        :options="actionOptions"
        :error="error"
      />
      <div class="flex flex-wrap gap-2">
        <UiButton
          type="button"
          variant="outline"
          size="icon"
          class="max-sm:size-11"
          :disabled="props.number === 1"
          :aria-label="t('connections.panel.moveUp', number)"
          @click="emit('move', -1)"
        >
          <ArrowUp />
        </UiButton>
        <UiButton
          type="button"
          variant="outline"
          size="icon"
          class="max-sm:size-11"
          :disabled="last"
          :aria-label="t('connections.panel.moveDown', number)"
          @click="emit('move', 1)"
        >
          <ArrowDown />
        </UiButton>
        <UiButton
          type="button"
          variant="outline"
          size="icon"
          class="max-sm:size-11"
          :aria-label="t('connections.panel.removeRule', number)"
          @click="emit('remove')"
        >
          <Trash2 />
        </UiButton>
      </div>
    </fieldset>
  </div>
</template>
