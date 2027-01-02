<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { CircleAlert } from '@lucide/vue'

// The side sheet that creates a connection. A failed create keeps the input. Closing with input
// asks first.
const props = defineProps<{ grants: Grant[] }>()
const open = defineModel<boolean>('open', { required: true })
const emit = defineEmits<{ created: [connectionId: string] }>()
const { t, locale } = useI18n()
const localePath = useLocalePath()
const failureText = useFailureText()
const notify = useNotify()
const { createConnection } = useMutations()

const editor = useConnectionDraft(null)
const { draft, valid, errors } = editor
const source = ref('')
const target = ref('')
const showErrors = ref(false)
const failure = ref<string | null>(null)
const fieldErrors = ref<Record<string, string>>({})
const discardOpen = ref(false)
const busy = computed(() => createConnection.isLoading.value)

const calendars = computed(() =>
  props.grants.flatMap((grant) =>
    grant.calendars
      .filter((c) => !c.gone)
      .map((calendar) => ({
        value: calendar.id,
        label: `${calendar.name} (${grant.email})`,
        writable: calendar.writable,
      })),
  ),
)
const none = computed(() => ({ value: '', label: t('connections.create.choose') }))
const { items, query } = useSharesQuery()
const { formatDate } = useFormat()
const eligible = computed(() =>
  items.value.filter(
    (s) => s.side === 'received' && s.state === 'accepted' && s.bound && !s.source_gone && !s.connected,
  ),
)
const shared = computed(() => eligible.value.find((s) => 'share-' + s.id === source.value))
const sourceOptions = computed(() => {
  const occurrences = new Map<string, number>()
  const shares = eligible.value.map((s) => {
    const label = t('shares.from', {
      name: s.other_name,
      level: t(`share.level.${s.level}`),
      date: formatDate(s.accepted_at ?? s.created_at, 'medium'),
    })
    const position = (occurrences.get(label) ?? 0) + 1
    occurrences.set(label, position)
    return {
      value: 'share-' + s.id,
      label: position === 1 ? label : `${label} (${position.toLocaleString(locale.value)})`,
    }
  })
  return [none.value, ...calendars.value, ...shares]
})
watch(
  () => [query.hasNextPage.value, query.asyncStatus.value, open.value],
  () => {
    if (
      open.value &&
      query.hasNextPage.value &&
      query.asyncStatus.value !== 'loading' &&
      query.status.value !== 'error'
    )
      void query.loadNextPage()
  },
  { immediate: true },
)
watch(eligible, () => {
  if (source.value.startsWith('share-') && !shared.value) source.value = ''
})
const writable = computed(() => calendars.value.filter((c) => c.writable))
const targets = computed(() => writable.value.filter((c) => c.value !== source.value))
const targetOptions = computed(() => [none.value, ...targets.value])

watch(source, (value) => {
  if (value === target.value) target.value = ''
})

watch(open, (value) => {
  if (!value) return
  source.value = ''
  target.value = ''
  draft.value = { level: 'busy', maxLevel: 'busy', rules: [] }
  showErrors.value = false
  failure.value = null
  fieldErrors.value = {}
})

const dirty = computed(
  () =>
    source.value !== '' ||
    target.value !== '' ||
    draft.value.level !== 'busy' ||
    draft.value.maxLevel !== 'busy' ||
    draft.value.rules.length > 0,
)

function setOpen(value: boolean) {
  if (value) open.value = true
  else if (dirty.value) discardOpen.value = true
  else open.value = false
}

function fieldError(field: string, value: string): string | undefined {
  if (showErrors.value && value === '') return 'errors.field.required'
  return fieldErrors.value[field]
}

async function create() {
  showErrors.value = true
  if (
    source.value === '' ||
    target.value === '' ||
    (!shared.value && (!valid.value || errors.value.maxLevel))
  )
    return
  failure.value = null
  fieldErrors.value = {}
  try {
    const connection = await keepFocus(() =>
      createConnection.mutateAsync(
        shared.value
          ? { share_id: shared.value.id, target_calendar_id: target.value }
          : {
              source_calendar_id: source.value,
              target_calendar_id: target.value,
              ...editor.request(),
              level: draft.value.level,
            },
      ),
    )
    open.value = false
    notify.success(t('connections.create.created'))
    emit('created', connection.id)
  } catch (error) {
    failure.value = failureText(error)
    fieldErrors.value = describeFailure(error).fields
  }
}
</script>

<template>
  <UiSheet :open="open" @update:open="setOpen">
    <CustomSheetContent
      :close-label="t('dialog.close')"
      class="w-full overflow-y-auto sm:max-w-xl"
      @interact-outside.prevent
    >
      <UiSheetHeader>
        <UiSheetTitle>{{ t('connections.create.title') }}</UiSheetTitle>
        <UiSheetDescription>{{ t('connections.create.description') }}</UiSheetDescription>
      </UiSheetHeader>

      <form class="flex flex-col gap-5 px-4 pb-4" novalidate @submit.prevent="create">
        <SelectField
          v-model="source"
          :label="t('connections.create.source')"
          :options="sourceOptions"
          :error="fieldError('source_calendar_id', source)"
          required
        />
        <UiButton v-if="query.status.value === 'error'" type="button" @click="query.refetch()">{{
          t('states.retry')
        }}</UiButton>
        <UiAlert v-if="writable.length === 0">
          <CircleAlert />
          <UiAlertDescription class="flex flex-col gap-2">
            <span>{{ t('connections.create.noWritable') }}</span>
            <NuxtLink :to="localePath('/calendars')" class="underline">{{ t('nav.calendars') }}</NuxtLink>
          </UiAlertDescription>
        </UiAlert>
        <SelectField
          v-else
          v-model="target"
          :label="t('connections.create.target')"
          :options="targetOptions"
          :hint="targets.length === 0 ? t('connections.create.onlySource') : undefined"
          :error="fieldError('target_calendar_id', target)"
          required
        />
        <p v-if="shared">{{ t('shares.fixed', { level: t(`connections.level.${shared.level}`) }) }}</p>
        <ConnectionsConnectionFields v-else :editor="editor" :show-errors="showErrors" :disabled="busy" />
        <p class="text-sm text-muted-foreground">{{ t('connections.panel.overwriteNote') }}</p>
        <p class="text-sm text-muted-foreground">{{ t('connections.create.firstRun') }}</p>

        <UiAlert v-if="failure" variant="destructive" role="alert">
          <CircleAlert />
          <UiAlertDescription class="flex flex-col gap-2">
            <span>{{ t('connections.create.failed') }}</span>
            <span>{{ failure }}</span>
          </UiAlertDescription>
        </UiAlert>

        <div class="flex flex-wrap gap-2">
          <UiButton type="submit" :disabled="busy || writable.length === 0">
            {{ busy ? t('connections.create.creating') : t('connections.create.submit') }}
          </UiButton>
          <UiButton type="button" variant="outline" @click="setOpen(false)">
            {{ t('dialog.cancel') }}
          </UiButton>
        </div>
      </form>
    </CustomSheetContent>
  </UiSheet>

  <ConfirmDialog
    v-model:open="discardOpen"
    :title="t('connections.create.discardTitle')"
    :description="t('connections.create.discardText')"
    :confirm-label="t('connections.panel.discardConfirm')"
    :cancel-label="t('connections.panel.keepEditing')"
    @confirm="open = false"
  />
</template>
