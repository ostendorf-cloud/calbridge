<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { ArrowDown, ArrowUp, Plus, Trash2 } from '@lucide/vue'
import { connectionLevels, connectionRuleActions } from '@calbridge/api-client'
import type { Schemas } from '@calbridge/api-client'

// The level, the highest level and the rules of a connection, for the sheet that creates one and
// the sheet that edits one. The parent owns the draft.
const props = withDefaults(
  defineProps<{
    editor: ReturnType<typeof useConnectionDraft>
    showErrors: boolean
    disabled?: boolean
  }>(),
  { disabled: false },
)
const { t } = useI18n()
// The editor stays the same for the life of the sheet.
const editor = props.editor
const { draft, errors } = editor

const levelOptions = computed(() =>
  connectionLevels.map((value) => ({ value, label: t(`connections.level.${value}`) })),
)
const actionOptions = computed(() =>
  connectionRuleActions.map((value) => ({ value, label: t(`connections.action.${value}`) })),
)

function ruleError(key: number): string | undefined {
  return props.showErrors ? errors.value.rules[key] : undefined
}
</script>

<template>
  <fieldset class="flex flex-col gap-4" :disabled="disabled">
    <SelectField
      :model-value="draft.level"
      :label="t('connections.panel.level')"
      :options="levelOptions"
      :hint="t(`connections.levelHelp.${draft.level}`)"
      @update:model-value="editor.setLevel($event as Schemas['ConnectionLevel'])"
    />
    <SelectField
      v-model="draft.maxLevel"
      :label="t('connections.panel.maxLevel')"
      :options="levelOptions"
      :hint="t('connections.panel.maxLevelHint')"
      :error="showErrors ? errors.maxLevel : undefined"
    />

    <div class="flex flex-col gap-1">
      <h3 class="font-semibold">{{ t('connections.panel.rules') }}</h3>
      <p class="text-sm text-muted-foreground">{{ t('connections.panel.rulesHint') }}</p>
    </div>
    <p v-if="draft.rules.length === 0" class="text-sm text-muted-foreground">
      {{ t('connections.panel.rulesEmpty') }}
    </p>
    <ol v-else class="flex flex-col gap-3">
      <li v-for="(rule, index) in draft.rules" :key="rule.key">
        <fieldset class="flex flex-col gap-3 rounded-md border p-3">
          <legend class="px-1 text-sm font-medium">
            {{ t('connections.panel.rule', { number: index + 1 }) }}
          </legend>
          <TextField
            v-model="rule.titleWord"
            :label="t('connections.panel.titleWord')"
            :hint="t('connections.panel.titleWordHint')"
            :maxlength="100"
          />
          <div class="flex flex-col gap-2">
            <label class="flex items-center gap-2 text-sm">
              <UiCheckbox :model-value="rule.allDay" @update:model-value="rule.allDay = $event === true" />
              {{ t('connections.panel.onlyAllDay') }}
            </label>
            <label class="flex items-center gap-2 text-sm">
              <UiCheckbox :model-value="rule.weekend" @update:model-value="rule.weekend = $event === true" />
              {{ t('connections.panel.onlyWeekend') }}
            </label>
            <label class="flex items-center gap-2 text-sm">
              <UiCheckbox :model-value="rule.private" @update:model-value="rule.private = $event === true" />
              {{ t('connections.panel.onlyPrivate') }}
            </label>
          </div>
          <SelectField
            v-model="rule.action"
            :label="t('connections.panel.action')"
            :options="actionOptions"
            :error="ruleError(rule.key)"
          />
          <div class="flex flex-wrap gap-2">
            <UiButton
              type="button"
              variant="outline"
              size="icon"
              :disabled="index === 0"
              :aria-label="t('connections.panel.moveUp', { number: index + 1 })"
              @click="editor.move(rule.key, -1)"
            >
              <ArrowUp />
            </UiButton>
            <UiButton
              type="button"
              variant="outline"
              size="icon"
              :disabled="index === draft.rules.length - 1"
              :aria-label="t('connections.panel.moveDown', { number: index + 1 })"
              @click="editor.move(rule.key, 1)"
            >
              <ArrowDown />
            </UiButton>
            <UiButton
              type="button"
              variant="outline"
              size="icon"
              :aria-label="t('connections.panel.removeRule', { number: index + 1 })"
              @click="editor.remove(rule.key)"
            >
              <Trash2 />
            </UiButton>
          </div>
        </fieldset>
      </li>
    </ol>
    <div>
      <UiButton type="button" variant="outline" @click="editor.addRule()"
        ><Plus />{{ t('connections.panel.addRule') }}</UiButton
      >
    </div>
  </fieldset>
</template>
