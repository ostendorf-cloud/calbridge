<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { Plus } from '@lucide/vue'

// The level and the rules of a connection, for the sheet that creates one and the panel that edits
// one. The parent owns the draft.
const props = withDefaults(
  defineProps<{
    editor: ReturnType<typeof useConnectionDraft>
    showErrors: boolean
    disabled?: boolean
  }>(),
  { disabled: false },
)
const { t } = useI18n()
const id = useId()
// The editor stays the same for the life of the sheet.
const editor = props.editor
const { draft, errors } = editor

const openRules = ref(new Set<number>())
function setOpen(key: number, open: boolean) {
  if (open) openRules.value.add(key)
  else openRules.value.delete(key)
}
function ruleError(key: number): string | undefined {
  return props.showErrors ? errors.value.rules[key] : undefined
}
// A rule with a mistake opens, and stays open when the mistake is gone: a person is still typing in it.
watch(
  () => draft.value.rules.map((rule) => rule.key).filter((key) => ruleError(key) !== undefined),
  (keys) => keys.forEach((key) => openRules.value.add(key)),
)

function addRule() {
  editor.addRule()
  const added = draft.value.rules.at(-1)
  if (added) openRules.value.add(added.key)
}
</script>

<template>
  <fieldset class="flex min-w-0 flex-col gap-5" :disabled="disabled">
    <LevelTiles
      :model-value="draft.level"
      :label="t('connections.panel.level')"
      @update:model-value="editor.setLevel($event)"
    />

    <section :aria-labelledby="`${id}-rules`">
      <div class="flex flex-wrap items-end justify-between gap-2">
        <h3 :id="`${id}-rules`" class="font-semibold">{{ t('connections.panel.rules') }}</h3>
        <UiButton
          type="button"
          variant="outline"
          class="max-sm:min-h-11"
          :aria-label="t('connections.panel.addRuleNamed')"
          @click="addRule"
          ><Plus />{{ t('connections.panel.addRule') }}</UiButton
        >
      </div>
      <p v-if="draft.rules.length === 0" class="pt-2 text-muted-foreground">
        {{ t('connections.panel.rulesEmpty') }}
      </p>
      <ol v-else>
        <li v-for="(rule, index) in draft.rules" :key="rule.key" data-layout-rows="rule">
          <ConnectionsConnectionRule
            :rule="rule"
            :number="index + 1"
            :last="index === draft.rules.length - 1"
            :open="openRules.has(rule.key) || !!ruleError(rule.key)"
            :error="ruleError(rule.key)"
            @update:open="setOpen(rule.key, $event)"
            @move="editor.move(rule.key, $event)"
            @remove="editor.remove(rule.key)"
          />
        </li>
      </ol>
    </section>
  </fieldset>
</template>
