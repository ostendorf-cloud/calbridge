<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { CircleAlert, CircleCheck, Pause, Play, Trash2 } from '@lucide/vue'
import { ApiError } from '@calbridge/api-client'

// The side sheet that edits the level and the rules of one connection. It is a dialog: the focus
// stays inside, goes to the sheet when it opens and to the control of the connection when it closes.
// On a phone it fills the screen. A failed save keeps the input and offers the save again. Closing
// with unsaved changes asks.
const props = defineProps<{
  connectionId: string | null
  /** The row of the list for this connection: its names, and whether it still exists. */
  row: ConnectionRow | undefined
  /** The connection as the list has it, the newest status. */
  live: Connection | undefined
}>()
const emit = defineEmits<{ close: [] }>()
const { t } = useI18n()
const failureText = useFailureText()
const notify = useNotify()
const { updateConnection, pauseConnection, resumeConnection, deleteConnection } = useMutations()

const query = useConnectionQuery(() => props.connectionId)
const connection = computed(() => query.data.value ?? null)
const editor = useConnectionDraft(connection)
const { dirty, valid } = editor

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
const actionFailure = ref<string | null>(null)
const ending = computed(() => (props.live ?? connection.value)?.state === 'ending')
const busy = computed(() => updateConnection.isLoading.value)
const actions = useTemplateRef('actions')
// The id is already gone from the props when the sheet has closed.
let shown: string | null = null

watch(
  () => props.connectionId,
  (id) => {
    if (id) shown = id
    showErrors.value = false
    saved.value = false
    failure.value = null
    actionFailure.value = null
  },
  { immediate: true },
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

// The control of the connection is not always what opened the panel: a create and an address open it too.
function returnFocus(event: Event) {
  event.preventDefault()
  const control = shown ? connectionControl(shown) : null
  ;(control ?? document.querySelector('h1'))?.focus()
}

async function save() {
  const id = props.connectionId
  if (!id || ending.value) return
  showErrors.value = true
  if (!valid.value) return
  failure.value = null
  try {
    await keepFocus(() => updateConnection.mutateAsync({ id, changes: editor.request() }))
    saved.value = true
    showErrors.value = false
    notify.success(t('connections.panel.saved'))
  } catch (error) {
    failure.value = failureText(error)
  } finally {
    // Save stays disabled after a save that succeeded.
    focusIfLost(actions.value?.querySelector<HTMLElement>('button:enabled') ?? null)
  }
}

// The status comes from the list, which is read again while the page is open. A connection that
// is gone from it was deleted: the panel closes.
watch(
  () => props.row,
  (row, before) => {
    if (!row && before && before.id === props.connectionId) emit('close')
  },
)

const current = computed(() => props.live ?? connection.value)
const paused = computed(() => current.value?.state === 'paused')
const acting = computed(() => pauseConnection.isLoading.value || resumeConnection.isLoading.value)
const deleting = computed(() => deleteConnection.isLoading.value)
const deleteOpen = ref(false)
const keepOpen = ref(false)
// The way out when the copies cannot be removed.
const canKeep = computed(
  () => ending.value && current.value?.keep_copies === false && current.value.status.error !== null,
)

async function act(run: () => Promise<unknown>, done: string) {
  actionFailure.value = null
  try {
    await keepFocus(run)
    notify.success(done)
  } catch (error) {
    // Deleted in another tab: there is nothing left to show.
    if (error instanceof ApiError && error.code === 'not_found') emit('close')
    else actionFailure.value = failureText(error)
  }
}

function togglePause() {
  const id = props.connectionId
  if (!id) return
  if (paused.value) void act(() => resumeConnection.mutateAsync(id), t('connections.panel.resumed'))
  else void act(() => pauseConnection.mutateAsync(id), t('connections.panel.paused'))
}

function remove(copies: 'remove' | 'keep') {
  const id = props.connectionId
  if (!id) return
  void act(() => deleteConnection.mutateAsync({ id, copies }), t('connections.panel.deleteStarted'))
}
</script>

<template>
  <UiSheet v-model:open="open">
    <CustomSheetContent
      :close-label="t('dialog.close')"
      class="w-full overflow-y-auto sm:max-w-xl"
      @interact-outside.prevent
      @close-auto-focus="returnFocus"
    >
      <UiSheetHeader>
        <UiSheetTitle>{{ t('connections.panel.title') }}</UiSheetTitle>
        <UiSheetDescription class="wrap-anywhere">
          {{
            t('connections.panel.description', {
              source: row?.sourceName ?? '',
              target: row?.targetName ?? '',
            })
          }}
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

          <ConnectionsConnectionState v-if="current && row" :connection="current" :row="row" />

          <UiAlert v-if="actionFailure" variant="destructive" role="alert">
            <CircleAlert />
            <UiAlertDescription>{{ actionFailure }}</UiAlertDescription>
          </UiAlert>
          <div v-if="!ending" class="flex flex-col gap-2">
            <div class="flex flex-wrap gap-2">
              <UiButton
                v-if="!connection.share_id"
                type="button"
                variant="outline"
                :disabled="dirty || acting"
                @click="togglePause"
              >
                <Play v-if="paused" /><Pause v-else />
                {{ paused ? t('connections.panel.resume') : t('connections.panel.pause') }}
              </UiButton>
              <UiButton type="button" variant="outline" :disabled="deleting" @click="deleteOpen = true">
                <Trash2 />{{ t('connections.panel.delete') }}
              </UiButton>
            </div>
            <p v-if="dirty" class="text-sm text-muted-foreground">{{ t('connections.panel.saveFirst') }}</p>
          </div>
          <div v-else-if="canKeep && !connection.share_id">
            <UiButton type="button" variant="outline" :disabled="deleting" @click="keepOpen = true">
              {{ t('connections.panel.keepAndDelete') }}
            </UiButton>
          </div>
          <p class="text-sm text-muted-foreground">{{ t('connections.panel.overwriteNote') }}</p>

          <p v-if="connection.share_id">
            {{ t('shares.fixed', { level: t(`connections.level.${connection.level}`) }) }}
          </p>
          <ConnectionsConnectionFields
            v-else
            :editor="editor"
            :show-errors="showErrors"
            :disabled="ending || busy"
          />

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

          <div v-if="!ending && !connection.share_id" ref="actions" class="flex flex-wrap gap-2">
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

  <ConnectionsDeleteConnectionDialog
    v-model:open="deleteOpen"
    :shared="!!current?.share_id"
    @confirm="remove"
  />

  <ConfirmDialog
    v-model:open="keepOpen"
    :title="t('connections.panel.keepAndDelete')"
    :description="t('connections.delete.keepText')"
    :confirm-label="t('connections.panel.keepAndDelete')"
    :cancel-label="t('dialog.cancel')"
    @confirm="remove('keep')"
  />

  <ConfirmDialog
    v-model:open="discardOpen"
    :title="t('connections.panel.discardTitle')"
    :description="t('connections.panel.discardText')"
    :confirm-label="t('connections.panel.discardConfirm')"
    :cancel-label="t('connections.panel.keepEditing')"
    @confirm="discard"
  />
</template>
