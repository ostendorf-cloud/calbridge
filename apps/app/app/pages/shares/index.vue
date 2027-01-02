<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { CircleAlert, Plus } from '@lucide/vue'
import type { Schemas } from '@calbridge/api-client'

const { t } = useI18n()
const notify = useNotify()
const failureText = useFailureText()
const { query, items } = useSharesQuery()
const grantsQuery = useGrantsQuery()
const connections = useConnectionsQuery()
const { changeLevel, endShare, hideShare, hideEndedShares } = useMutations()

useHead({ title: () => t('shares.title') })

const status = useViewState(query, () => items.value.length)
const grants = computed(() => grantsQuery.data.value ?? [])
const trackedSources = computed(() =>
  grants.value.flatMap((g) =>
    g.calendars
      .filter((c) => c.tracked)
      .map((c) => ({ value: c.id, gone: c.gone, label: c.name + ' (' + g.email + ')' })),
  ),
)
const sources = computed(() => trackedSources.value.filter((c) => !c.gone))
const { who } = useShareText(() => sources.value)

const closed = computed(() => items.value.filter((s) => s.state === 'ended' || s.state === 'expired'))
usePolling(() => {
  if (closed.value.some((s) => s.ending)) return query.refetch()
})
const active = computed(() => items.value.filter((s) => s.state === 'proposed' || s.state === 'accepted'))
const offered = computed(() => sharePeople(active.value, 'offered'))
const received = computed(() => sharePeople(active.value, 'received'))

// The calendar a share shows: its source on the side that offers, the target on the other side.
const calendars = computed(() => {
  const own = new Map(
    grants.value.flatMap((grant) =>
      grant.calendars.map(({ id, name, color }) => [id, { name, color, account: grant.email }] as const),
    ),
  )
  const targets = new Map((connections.data.value ?? []).map((c) => [c.id, c.target_calendar_id] as const))
  const shown = new Map<string, ShareCalendar>()
  for (const share of active.value) {
    const id = share.side === 'offered' ? share.source_calendar_id : targets.get(share.connection_id ?? '')
    const calendar = id ? own.get(id) : undefined
    if (calendar) shown.set(share.id, calendar)
  }
  return shown
})

// The open person lives in the address as `?share=<id of one of the shares>`, never as an address or
// a name. When that share ends, the panel stays on another share of the person or closes.
const selected = useQueryParam('share')
const people = computed(() => [...offered.value, ...received.value])
const openKey = ref<string>()
const opened = computed(() => {
  const id = selected.value
  if (id === null) return undefined
  const holds = people.value.find((person) => person.shares.some((share) => share.id === id))
  return holds ?? people.value.find((person) => person.key === openKey.value)
})
// The panel keeps its content while it fades out.
const shown = shallowRef<SharePerson>()
watch(
  [selected, opened, query.status, query.asyncStatus],
  ([id, person, state, loading]) => {
    openKey.value = id === null ? undefined : person?.key
    if (person) shown.value = person
    if (id === null || state !== 'success' || loading === 'loading') return
    if (person) {
      if (!person.shares.some((share) => share.id === id)) selected.value = person.shares[0].id
    } else if (query.hasNextPage.value) void query.loadNextPage()
    else selected.value = null
  },
  { immediate: true },
)

const busy = computed(() => changeLevel.isLoading.value || endShare.isLoading.value)
const offerOpen = ref(false)
const confirmOpen = ref(false)
const ending = ref<Schemas['Share'] | null>(null)
// Taken when the question opens, so that a refresh of the list does not change it.
const endingCalendar = ref<ShareCalendar>()

async function bind(id: string, source: string) {
  try {
    await changeLevel.mutateAsync({ id, source_calendar_id: source })
    // The button is gone once the source is set. The level is the next control of the share.
    await nextTick()
    document.getElementById(`level-${id}`)?.focus()
  } catch (error) {
    notify.error(failureText(error))
  }
}

async function setLevel(id: string, level: Schemas['ShareLevel']) {
  try {
    await keepFocus(() => changeLevel.mutateAsync({ id, level }))
  } catch (error) {
    notify.error(failureText(error))
  }
}

function askToEnd(share: Schemas['Share']) {
  ending.value = share
  endingCalendar.value = calendars.value.get(share.id)
  confirmOpen.value = true
}

const hideOpen = ref(false)
const hiding = ref<Schemas['Share']>()
const afterEnd = ref(false)
function askToHide(share?: Schemas['Share'], after = false) {
  hiding.value = share
  afterEnd.value = after
  hideOpen.value = true
}
const hideText = computed(() => {
  if (afterEnd.value) return t('closed.after')
  const share = hiding.value
  if (!share) return t('closed.many')
  return t(share.accepted_at ? 'closed.one' : 'closed.offer', { name: who(share) })
})
async function confirmHide() {
  try {
    if (hiding.value) await hideShare.mutateAsync(hiding.value.id)
    else await hideEndedShares.mutateAsync()
    await nextTick()
    const focus = document.getElementById('ended-trigger') ?? document.querySelector('h1')
    focus?.focus()
  } catch (error) {
    notify.error(failureText(error))
  }
}
const withdrawing = computed(() => ending.value?.state === 'proposed')
function endConsequence(share: Schemas['Share']): string {
  const name = who(share)
  if (withdrawing.value) return t('end.withdrawText', { name })
  if (!share.connected) return t('end.none', { name })
  return t(share.side === 'offered' ? 'end.textOffered' : 'end.textReceived', { name })
}
const endText = computed(() => {
  const share = ending.value
  if (!share) return ''
  const calendar = endCalendarText(share.side, endingCalendar.value)
  const consequence = endConsequence(share)
  return calendar ? `${consequence} ${t(calendar.key, calendar.params)}` : consequence
})

async function confirmEnd() {
  const share = ending.value
  if (!share) return
  try {
    await endShare.mutateAsync(share.id)
    const current = items.value.find((item) => item.id === share.id)
    if (current?.state !== 'ended') return
    if (current.ending) {
      notify.success(t('end.done'))
      await nextTick()
      focusIfLost(document.getElementById('ended-trigger'))
    } else askToHide(current, true)
  } catch (error) {
    notify.error(failureText(error))
  }
}
</script>

<template>
  <CustomPageFrame kind="full">
    <div class="flex w-full min-w-0 flex-col gap-7">
      <header class="flex flex-wrap items-start justify-between gap-3">
        <div>
          <h1 tabindex="-1" class="text-xl font-semibold outline-none">{{ t('shares.title') }}</h1>
          <p class="text-sm text-muted-foreground">{{ t('shares.intro') }}</p>
        </div>
        <div v-if="status !== 'empty'">
          <UiButton class="max-sm:min-h-11" @click="offerOpen = true"
            ><Plus />{{ t('shares.share') }}</UiButton
          >
        </div>
      </header>

      <div
        v-if="status === 'loading'"
        class="flex flex-col gap-3"
        role="status"
        :aria-label="t('states.loading')"
      >
        <UiSkeleton class="h-14 w-full" />
        <UiSkeleton class="h-14 w-full" />
      </div>

      <UiAlert v-else-if="status === 'error'" variant="destructive" role="alert">
        <CircleAlert />
        <UiAlertDescription class="flex flex-wrap items-center gap-3">
          {{ t('states.error') }}
          <UiButton variant="outline" size="sm" @click="query.refetch().then(focusHeadingIfLost)">{{
            t('states.retry')
          }}</UiButton>
        </UiAlertDescription>
      </UiAlert>

      <section
        v-else-if="status === 'empty'"
        class="flex flex-col items-start gap-3 rounded-xl border p-4.5 text-sm"
      >
        <h2 class="font-semibold">{{ t('shares.emptyTitle') }}</h2>
        <p class="text-muted-foreground">{{ t('shares.emptyText') }}</p>
        <UiButton class="max-sm:min-h-11" @click="offerOpen = true"><Plus />{{ t('shares.share') }}</UiButton>
      </section>

      <template v-else>
        <section class="flex flex-col gap-3" aria-labelledby="offered-title">
          <h2 id="offered-title" class="font-semibold">{{ t('shares.offered') }}</h2>
          <p v-if="offered.length === 0" class="text-sm text-muted-foreground">
            {{ t('shares.offeredEmpty') }}
          </p>
          <ul v-else class="grid grid-cols-[repeat(auto-fill,minmax(min(100%,340px),1fr))] gap-4">
            <li
              v-for="person in offered"
              :key="person.key"
              :data-tile="person.key"
              :data-layout-rows="openOfferOf(person) ? 'offer' : undefined"
            >
              <SharesShareTile
                :person="person"
                :calendars="calendars"
                :busy="busy"
                @open="selected = person.shares[0].id"
                @withdraw="askToEnd"
              />
            </li>
          </ul>
        </section>
        <section class="flex flex-col gap-3" aria-labelledby="received-title">
          <h2 id="received-title" class="font-semibold">{{ t('shares.received') }}</h2>
          <p v-if="received.length === 0" class="text-sm text-muted-foreground">
            {{ t('shares.receivedEmpty') }}
          </p>
          <ul v-else class="grid grid-cols-[repeat(auto-fill,minmax(min(100%,340px),1fr))] gap-4">
            <li v-for="person in received" :key="person.key" :data-tile="person.key">
              <SharesShareTile
                :person="person"
                :calendars="calendars"
                :busy="busy"
                @open="selected = person.shares[0].id"
                @withdraw="askToEnd"
              />
            </li>
          </ul>
        </section>
        <div v-if="query.hasNextPage.value">
          <UiButton
            variant="outline"
            :disabled="query.asyncStatus.value === 'loading'"
            @click="query.loadNextPage()"
          >
            {{ t('states.more') }}
          </UiButton>
        </div>
        <EndedShareList
          v-if="closed.length"
          :shares="closed"
          :sources="trackedSources"
          :busy="hideShare.isLoading.value || hideEndedShares.isLoading.value"
          @hide="askToHide"
        />
      </template>

      <SharesSharePanel
        :open="!!opened"
        :person="opened ?? shown"
        :calendars="calendars"
        :tracked-sources="trackedSources"
        :sources="sources"
        :busy="busy"
        @update:open="selected = null"
        @bind="bind"
        @level="setLevel"
        @end="askToEnd"
      />
      <ConfirmDialog
        v-model:open="hideOpen"
        :title="afterEnd ? t('closed.clear') : hiding ? t('closed.ask') : t('closed.askAll')"
        :description="hideText"
        :confirm-label="afterEnd ? t('closed.clear') : hiding ? t('closed.remove') : t('closed.all')"
        :cancel-label="afterEnd ? t('closed.keep') : t('dialog.cancel')"
        @confirm="confirmHide"
      />
      <OfferShareDialog v-model:open="offerOpen" :sources="sources" />
      <ConfirmDialog
        v-model:open="confirmOpen"
        :title="withdrawing ? t('end.withdrawTitle') : t('end.title')"
        :description="endText"
        :confirm-label="withdrawing ? t('shares.withdraw') : t('end.confirm')"
        :cancel-label="t('dialog.cancel')"
        @confirm="confirmEnd"
      />
    </div>
  </CustomPageFrame>
</template>
