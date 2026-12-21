<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { ArrowDown, ArrowUp, CircleAlert, CircleCheck, Plus, Trash2 } from '@lucide/vue'
import { connectionLevels, connectionRuleActions } from '@calbridge/api-client'
import type { Schemas } from '@calbridge/api-client'

// The side sheet that edits the level and the rules of one connection. It is a dialog: the focus
// stays inside, goes to the sheet when it opens and back to what opened it. On a phone it fills the
// screen. A failed save keeps the input and offers the save again. Closing with unsaved changes asks.
const props = defineProps<{
  connectionId: string | null
  sourceName: string
  targetName: string
}>()
const emit = defineEmits<{ close: [] }>()
const { t } = useI18n()
const failureText = useFailureText()
const notify = useNotify()
const { updateConnection } = useMutations()

const query = useConnectionQuery(() => props.connectionId)
const connection = computed(() => query.data.value ?? null)
const editor = useConnectionDraft(connection)
const { draft, dirty, errors, valid } = editor

const open = computed({
  get: () => props.connectionId !== null,
  set: (value) => {
    if (!value) askToClose()
  },
})
const discardOpen = ref(false)
const showErrors = ref(false)
const saved = ref(false)
const failure = ref<string | null>(null)
const ending = computed(() => connection.value?.state === 'ending')
const busy = computed(() => updateConnection.isLoading.value)

watch(
  () => props.connectionId,
  () => {
    showErrors.value = false
    saved.value = false
    failure.value = null
  },
)

// An edit after a save starts a new change: the note of the last save goes.
watch(dirty, (value) => {
  if (value) saved.value = false
})

function askToClose() {
  if (dirty.value) discardOpen.value = true
  else emit('close')
}

function discard() {
  editor.reset()
  emit('close')
}

const levelOptions = computed(() =>
  connectionLevels.map((value) => ({ value, label: t(`connections.level.${value}`) })),
)
const actionOptions = computed(() =>
  connectionRuleActions.map((value) => ({ value, label: t(`connections.action.${value}`) })),
)

async function save() {
  if (!props.connectionId || ending.value) return
  showErrors.value = true
  if (!valid.value) return
  failure.value = null
  try {
    await updateConnection.mutateAsync({ id: props.connectionId, changes: editor.request() })
    saved.value = true
    showErrors.value = false
    notify.success(t('connections.panel.saved'))
  } catch (error) {
    failure.value = failureText(error)
  }
}

function ruleError(key: number): string | undefined {
  return showErrors.value ? errors.value.rules[key] : undefined
}
</script>

<template>
  <UiSheet v-model:open="open">
    <CustomSheetContent
      :close-label="t('dialog.close')"
      class="w-full overflow-y-auto sm:max-w-xl"
      @interact-outside.prevent
    >
      <UiSheetHeader>
        <UiSheetTitle>{{ t('connections.panel.title') }}</UiSheetTitle>
        <UiSheetDescription>
          {{ t('connections.panel.description', { source: sourceName, target: targetName }) }}
        </UiSheetDescription>
      </UiSheetHeader>

      <div class="flex flex-col gap-5 px-4 pb-4">
        <div
          v-if="query.status.value === 'pending'"
          class="flex flex-col gap-3"
          role="status"
          :aria-label="t('states.loading')"
        >
          <UiSkeleton class="h-10 w-full" />
          <UiSkeleton class="h-24 w-full" />
        </div>

        <UiAlert v-else-if="!connection" variant="destructive" role="alert">
          <CircleAlert />
          <UiAlertDescription class="flex flex-wrap items-center gap-3">
            {{ t('connections.panel.loadFailed') }}
            <UiButton variant="outline" size="sm" @click="query.refetch()">{{ t('states.retry') }}</UiButton>
          </UiAlertDescription>
        </UiAlert>

        <form v-else class="flex flex-col gap-5" novalidate @submit.prevent="save">
          <UiAlert v-if="ending">
            <CircleAlert />
            <UiAlertDescription>{{ t('connections.panel.endingNote') }}</UiAlertDescription>
          </UiAlert>
          <p class="text-sm text-muted-foreground">{{ t('connections.panel.overwriteNote') }}</p>

          <fieldset class="flex flex-col gap-4" :disabled="ending || busy">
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
                      <UiCheckbox
                        :model-value="rule.allDay"
                        @update:model-value="rule.allDay = $event === true"
                      />
                      {{ t('connections.panel.onlyAllDay') }}
                    </label>
                    <label class="flex items-center gap-2 text-sm">
                      <UiCheckbox
                        :model-value="rule.weekend"
                        @update:model-value="rule.weekend = $event === true"
                      />
                      {{ t('connections.panel.onlyWeekend') }}
                    </label>
                    <label class="flex items-center gap-2 text-sm">
                      <UiCheckbox
                        :model-value="rule.private"
                        @update:model-value="rule.private = $event === true"
                      />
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

          <UiAlert v-if="failure" variant="destructive" role="alert">
            <CircleAlert />
            <UiAlertDescription class="flex flex-col gap-2">
              <span>{{ t('connections.panel.saveFailed') }}</span>
              <span>{{ failure }}</span>
              <UiButton
                type="button"
                variant="outline"
                size="sm"
                class="w-fit"
                :disabled="busy"
                @click="save"
              >
                {{ t('connections.panel.retry') }}
              </UiButton>
            </UiAlertDescription>
          </UiAlert>
          <p v-if="saved" class="flex items-center gap-2 text-sm" role="status">
            <CircleCheck class="size-4" aria-hidden="true" />
            {{ t('connections.panel.saved') }}
          </p>

          <div v-if="!ending" class="flex flex-wrap gap-2">
            <UiButton type="submit" :disabled="busy || !dirty">
              {{ busy ? t('connections.panel.saving') : t('connections.panel.save') }}
            </UiButton>
            <UiButton type="button" variant="outline" @click="askToClose">{{
              t('connections.panel.cancel')
            }}</UiButton>
          </div>
        </form>
      </div>
    </CustomSheetContent>
  </UiSheet>

  <ConfirmDialog
    v-model:open="discardOpen"
    :title="t('connections.panel.discardTitle')"
    :description="t('connections.panel.discardText')"
    :confirm-label="t('connections.panel.discardConfirm')"
    :cancel-label="t('connections.panel.keepEditing')"
    @confirm="discard"
  />
</template>
