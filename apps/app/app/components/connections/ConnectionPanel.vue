<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { CircleAlert, CircleCheck, Trash2 } from '@lucide/vue'
import { ApiError } from '@calbridge/api-client'

// The panel that edits the level and the rules of one connection, pauses it and deletes it. On closing
// the focus goes to the control of the connection. A failed save keeps the input and offers the save
// again. Closing with unsaved changes asks.
const props = defineProps<{
  connectionId: string | null
  /** The row of the list for this connection: its names, and whether it still exists. */
  row: ConnectionRow | undefined
  /** The connection as the list has it, the newest status. */
  live: Connection | undefined
  /** The time the page was read last, for "2 minutes ago". */
  now: number
}>()
const emit = defineEmits<{ close: [] }>()
const { t } = useI18n()
const { formatAgo } = useFormat()
const activeId = useId()
const failureText = useFailureText()
const notify = useNotify()
const { updateConnection, pauseConnection, resumeConnection, deleteConnection } = useMutations()

const query = useConnectionQuery(() => props.connectionId)
const connection = computed(() => query.data.value ?? null)
const editor = useConnectionDraft(connection)
const { draft, errors, dirty, valid } = editor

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
// The head keeps its text while the panel fades out.
const lastRow = shallowRef(props.row)
watch(
  () => [props.row, props.connectionId] as const,
  ([row, id]) => {
    if (id) lastRow.value = row
  },
)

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
const title = computed(() =>
  lastRow.value
    ? t('connections.panel.route', { source: lastRow.value.sourceName, target: lastRow.value.targetName })
    : t('connections.panel.title'),
)
const subtitle = computed(() => {
  const row = lastRow.value
  if (!row) return undefined
  if (!row.lastSyncedAt) return t('connections.list.neverSynced')
  return t(
    'connections.panel.synced',
    { count: row.copiesSynced, time: formatAgo(row.lastSyncedAt, props.now) },
    row.copiesSynced,
  )
})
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
  <SidePanel
    v-model:open="open"
    :title="title"
    :subtitle="subtitle"
    :menu-label="t('panel.more')"
    @close-auto-focus="returnFocus($event, () => (shown ? connectionControl(shown) : null))"
  >
    <template v-if="connection && (!ending || (canKeep && !connection.share_id))" #menu>
      <UiDropdownMenuItem
        v-if="!ending"
        variant="destructive"
        :disabled="deleting"
        @select="deleteOpen = true"
      >
        <Trash2 aria-hidden="true" />{{ t('connections.panel.delete') }}
      </UiDropdownMenuItem>
      <UiDropdownMenuItem v-else :disabled="deleting" @select="keepOpen = true">
        {{ t('connections.panel.keepAndDelete') }}
      </UiDropdownMenuItem>
    </template>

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

    <form v-else class="flex flex-col gap-4.5" novalidate @submit.prevent="save">
      <ConnectionsConnectionEnds v-if="row" :row="row" boxed />
      <ConnectionsConnectionState v-if="current && row" :connection="current" :row="row" />

      <UiAlert v-if="actionFailure" variant="destructive" role="alert">
        <CircleAlert />
        <UiAlertDescription>{{ actionFailure }}</UiAlertDescription>
      </UiAlert>

      <div v-if="!ending && !connection.share_id" class="flex items-center gap-3 border-b pb-3">
        <div class="min-w-0 flex-1">
          <label :for="activeId">{{ t('connections.panel.active') }}</label>
          <p :id="`${activeId}-hint`" class="text-muted-foreground">
            {{ dirty ? t('connections.panel.saveFirst') : t('connections.panel.activeHint') }}
          </p>
        </div>
        <UiSwitch
          :id="activeId"
          :model-value="!paused"
          :disabled="dirty || acting"
          :aria-describedby="`${activeId}-hint`"
          @update:model-value="togglePause"
        />
      </div>

      <p v-if="connection.share_id">
        {{ t('shares.fixed', { level: t(`share.level.${connection.level}`) }) }}
      </p>
      <ConnectionsConnectionFields
        v-else
        :editor="editor"
        :show-errors="showErrors"
        :disabled="ending || busy"
      />
      <ConnectionsMoreSettings
        :max-level="connection.share_id ? undefined : draft.maxLevel"
        :error="showErrors ? errors.maxLevel : undefined"
        :disabled="ending || busy"
        :status="current?.status"
        @update:max-level="draft.maxLevel = $event ?? draft.maxLevel"
      />

      <UiAlert v-if="failure" variant="destructive" role="alert">
        <CircleAlert />
        <UiAlertDescription class="flex flex-col gap-2">
          <span>{{ t('connections.panel.saveFailed') }}</span>
          <span>{{ failure }}</span>
          <UiButton type="button" variant="outline" size="sm" class="w-fit" :disabled="busy" @click="save">
            {{ t('connections.panel.retry') }}
          </UiButton>
        </UiAlertDescription>
      </UiAlert>
      <p v-if="saved" class="flex items-center gap-2" role="status">
        <CircleCheck class="size-4" aria-hidden="true" />
        {{ t('connections.panel.saved') }}
      </p>

      <div v-if="!ending && !connection.share_id" ref="actions" class="flex flex-wrap justify-end gap-2.5">
        <UiButton type="button" variant="outline" class="max-sm:min-h-11" @click="askToClose">{{
          t('connections.panel.cancel')
        }}</UiButton>
        <UiButton type="submit" class="max-sm:min-h-11" :disabled="busy || !dirty">
          {{ busy ? t('connections.panel.saving') : t('connections.panel.save') }}
        </UiButton>
      </div>
    </form>
  </SidePanel>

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
