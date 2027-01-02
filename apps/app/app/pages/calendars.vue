<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import googleLogo from '#ui/assets/providers/google.svg'
import microsoftLogo from '#ui/assets/providers/microsoft.svg'
import { CircleAlert, Plus, Share2 } from '@lucide/vue'
import type { Schemas } from '@calbridge/api-client'

const { t } = useI18n()
const notify = useNotify()
const failureText = useFailureText()
const route = useRoute()
const router = useRouter()
const { query, items } = useSharesQuery()
const grantsQuery = useGrantsQuery()
const providersQuery = useConnectProvidersQuery()
const {
  changeLevel,
  endShare,
  hideShare,
  hideEndedShares,
  setTracked,
  removeGrant,
  connectICloud,
  replaceICloudCredential,
  iCloudBusy,
  updateGrant,
} = useMutations()

useHead({ title: () => t('calendars.title') })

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
const grantsStatus = useViewState(grantsQuery, () => grants.value.length)
const providers = computed(() => providersQuery.data.value ?? [])
const iCloudName = computed(() => providerName('icloud'))
const providerName = (provider: string) => t(`grants.provider.${provider}`)

// The API ends a connect here with `?connected=<provider>` or `?connect_error=<code>`. The page says
// so once and takes the query out of the address, so a reload does not say it again. A failure the
// person can fix at the provider stays on the page with its link, every other result is a toast.
const missingRead = ref<{ provider: Schemas['ConnectProvider']; message: string } | null>(null)
const errorHintId = useId()
const connectHintId = useId()
onMounted(() => {
  const result = connectResult(route.query)
  if (!result) return
  if (result.kind === 'connected') {
    notify.success(t('grants.connected', { provider: providerName(result.provider) }))
  } else {
    const provider = missingReadProvider(result.code)
    if (provider) missingRead.value = { provider, message: connectErrorKey(result.code) }
    else notify.error(t(connectErrorKey(result.code)))
  }
  const { connected: _connected, connect_error: _error, ...rest } = route.query
  void router.replace({ query: rest, hash: route.hash })
})
const connections = useConnectionsQuery()
const targets = computed(() => {
  const names = new Map(grants.value.flatMap((g) => g.calendars.map((c) => [c.id, c.name] as const)))
  return new Map((connections.data.value ?? []).map((c) => [c.id, names.get(c.target_calendar_id) ?? '']))
})
const { who } = useShareText(() => sources.value)
const closed = computed(() => items.value.filter((s) => s.state === 'ended' || s.state === 'expired'))
usePolling(() => {
  if (closed.value.some((s) => s.ending)) return query.refetch()
})
const active = computed(() => items.value.filter((s) => s.state === 'proposed' || s.state === 'accepted'))
const offered = computed(() => active.value.filter((s) => s.side === 'offered'))
const received = computed(() => active.value.filter((s) => s.side === 'received'))

const offerOpen = ref(false)
const confirmOpen = ref(false)
const ending = ref<Schemas['Share'] | null>(null)
const removeOpen = ref(false)
const removing = ref<Schemas['Grant'] | null>(null)

function askToRemove(grant: Schemas['Grant']) {
  removing.value = grant
  removeOpen.value = true
}

const removeText = computed(() => {
  const grant = removing.value
  return grant ? t('grants.removeText', { provider: providerName(grant.provider) }) : ''
})

async function confirmRemove() {
  const grant = removing.value
  if (!grant) return
  try {
    await removeGrant.mutateAsync(grant.id)
    notify.success(t('grants.removed'))
    await focusHeadingIfLost()
  } catch (error) {
    notify.error(failureText(error))
  }
}

async function track(grant: Schemas['Grant'], calendar: Schemas['GrantCalendar'], tracked: boolean) {
  try {
    await keepFocus(() => setTracked.mutateAsync({ grant: grant.id, calendar: calendar.id, tracked }))
  } catch (error) {
    notify.error(failureText(error))
  }
}

const iCloudOpen = ref(false)
const replacingGrant = ref<Schemas['Grant'] | null>(null)

function askToConnectICloud() {
  replacingGrant.value = null
  iCloudOpen.value = true
}

function askToReplace(grant: Schemas['Grant']) {
  replacingGrant.value = grant
  iCloudOpen.value = true
}

// The dialog awaits this and shows the failure itself. The two functions are no mutations, so the
// password is not kept in the mutation cache.
async function sendICloud(input: Schemas['ICloudCredentials']): Promise<Schemas['Grant']> {
  const grant = replacingGrant.value
  return grant ? replaceICloudCredential(grant.id, input) : connectICloud(input)
}

function iCloudConnected() {
  notify.success(t('grants.connected', { provider: iCloudName.value }))
}

function iCloudReplaced() {
  notify.success(t('icloud.replaced'))
}

async function changeInterval(grant: Schemas['Grant'], seconds: number | null) {
  try {
    await keepFocus(() => updateGrant.mutateAsync({ grant: grant.id, poll_interval_seconds: seconds }))
    if (seconds === null) {
      notify.success(t('pollInterval.reset', { email: grant.email }))
      return
    }
    const label = pollIntervalLabel(seconds)
    notify.success(t('pollInterval.changed', { email: grant.email, interval: t(label.key, label.n) }))
  } catch (error) {
    notify.error(failureText(error))
  }
}

const grantsBusy = computed(
  () =>
    setTracked.isLoading.value ||
    removeGrant.isLoading.value ||
    iCloudBusy.value ||
    updateGrant.isLoading.value,
)

function askToEnd(share: Schemas['Share']) {
  ending.value = share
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
const endText = computed(() => {
  const share = ending.value
  if (!share) return ''
  const name = who(share)
  if (withdrawing.value) return t('end.withdrawText', { name })
  if (!share.connected) return t('end.none', { name })
  return t(share.side === 'offered' ? 'end.textOffered' : 'end.textReceived', { name })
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

async function setLevel(id: string, level: Schemas['ShareLevel']) {
  try {
    await keepFocus(() => changeLevel.mutateAsync({ id, level }))
  } catch (error) {
    notify.error(failureText(error))
  }
}
</script>

<template>
  <CustomPageFrame kind="full">
    <div class="flex w-full min-w-0 flex-col gap-8">
      <header class="flex flex-wrap items-center justify-between gap-3">
        <h1 tabindex="-1" class="text-xl font-semibold outline-none">{{ t('calendars.title') }}</h1>
        <div>
          <UiButton @click="offerOpen = true"><Share2 />{{ t('calendars.share') }}</UiButton>
        </div>
      </header>

      <section class="flex flex-col gap-3" aria-labelledby="grants-title">
        <h2 id="grants-title" class="font-semibold">{{ t('grants.title') }}</h2>

        <UiAlert v-if="missingRead" variant="destructive" role="alert">
          <CircleAlert />
          <UiAlertDescription class="flex flex-col items-start gap-3">
            <p>{{ t(missingRead.message) }}</p>
            <template v-if="providers.includes(missingRead.provider)">
              <GoogleConnectHint v-if="missingRead.provider === 'google'" :id="errorHintId" />
              <UiButton variant="outline" size="sm" as-child>
                <a
                  :href="connectStartUrl(missingRead.provider)"
                  :aria-describedby="missingRead.provider === 'google' ? errorHintId : undefined"
                  >{{ t('grants.connectAgain') }}</a
                >
              </UiButton>
            </template>
          </UiAlertDescription>
        </UiAlert>

        <div
          v-if="grantsStatus === 'loading'"
          class="flex flex-col gap-3"
          role="status"
          :aria-label="t('states.loading')"
        >
          <UiSkeleton class="h-14 w-full" />
          <UiSkeleton class="h-14 w-full" />
        </div>

        <UiAlert v-else-if="grantsStatus === 'error'" variant="destructive" role="alert">
          <CircleAlert />
          <UiAlertDescription class="flex flex-wrap items-center gap-3">
            {{ t('states.error') }}
            <UiButton variant="outline" size="sm" @click="grantsQuery.refetch().then(focusHeadingIfLost)">{{
              t('states.retry')
            }}</UiButton>
          </UiAlertDescription>
        </UiAlert>

        <div
          v-else-if="grantsStatus === 'empty'"
          class="flex flex-col items-start gap-3 rounded-md border p-6"
        >
          <h3 class="font-semibold">{{ t('grants.emptyTitle') }}</h3>
          <p class="text-muted-foreground">
            {{ providers.length > 0 ? t('grants.emptyText') : t('grants.noProviders') }}
          </p>
          <div class="flex flex-wrap gap-2">
            <UiButton
              v-for="provider in providers"
              :key="provider"
              class="h-auto min-h-9 max-w-full whitespace-normal"
              as-child
            >
              <a
                :href="connectStartUrl(provider)"
                :aria-describedby="provider === 'google' ? connectHintId : undefined"
                ><img :src="provider === 'google' ? googleLogo : microsoftLogo" alt="" class="size-5" />{{
                  t('grants.connect', { provider: providerName(provider) })
                }}</a
              >
            </UiButton>
            <UiButton :variant="providers.length > 0 ? 'outline' : 'default'" @click="askToConnectICloud">
              <Plus aria-hidden="true" />{{ t('grants.connect', { provider: iCloudName }) }}
            </UiButton>
          </div>
          <GoogleConnectHint
            v-if="providers.includes('google')"
            :id="connectHintId"
            class="text-muted-foreground"
          />
        </div>

        <template v-else>
          <GrantList
            :grants="grants"
            :providers="providers"
            :busy="grantsBusy"
            @track="track"
            @remove="askToRemove"
            @replace="askToReplace"
            @interval="changeInterval"
          />
          <div class="flex flex-wrap gap-2">
            <UiButton
              v-for="provider in providers"
              :key="provider"
              class="h-auto min-h-8 max-w-full py-1 whitespace-normal"
              variant="outline"
              size="sm"
              as-child
            >
              <a
                :href="connectStartUrl(provider)"
                :aria-describedby="provider === 'google' ? connectHintId : undefined"
                ><img :src="provider === 'google' ? googleLogo : microsoftLogo" alt="" class="size-5" />{{
                  t('grants.connect', { provider: providerName(provider) })
                }}</a
              >
            </UiButton>
            <UiButton variant="outline" size="sm" @click="askToConnectICloud">
              <Plus aria-hidden="true" />{{ t('grants.connect', { provider: iCloudName }) }}
            </UiButton>
          </div>
          <GoogleConnectHint
            v-if="providers.includes('google')"
            :id="connectHintId"
            class="text-muted-foreground"
          />
        </template>
      </section>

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

      <section v-else-if="status === 'empty'" class="flex flex-col items-start gap-3 rounded-md border p-6">
        <h2 class="font-semibold">{{ t('calendars.emptyTitle') }}</h2>
        <p class="text-muted-foreground">{{ t('calendars.emptyText') }}</p>
        <UiButton variant="outline" @click="offerOpen = true">{{ t('calendars.share') }}</UiButton>
      </section>

      <template v-else>
        <section class="flex flex-col gap-3" aria-labelledby="offered-title">
          <h2 id="offered-title" class="font-semibold">{{ t('calendars.offered') }}</h2>
          <p v-if="offered.length === 0" class="text-muted-foreground">{{ t('calendars.offeredEmpty') }}</p>
          <ShareList
            v-else
            :shares="offered"
            :sources="sources"
            :tracked-sources="trackedSources"
            offered
            :busy="changeLevel.isLoading.value || endShare.isLoading.value"
            @bind="bind"
            @level="setLevel"
            @end="askToEnd"
          />
        </section>
        <section class="flex flex-col gap-3" aria-labelledby="received-title">
          <h2 id="received-title" class="font-semibold">{{ t('calendars.received') }}</h2>
          <p v-if="received.length === 0" class="text-muted-foreground">{{ t('calendars.receivedEmpty') }}</p>
          <ShareList
            v-else
            :shares="received"
            :targets="targets"
            :offered="false"
            :busy="endShare.isLoading.value"
            @end="askToEnd"
          />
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
      <ConfirmDialog
        v-model:open="hideOpen"
        :title="afterEnd ? t('closed.clear') : hiding ? t('closed.ask') : t('closed.askAll')"
        :description="hideText"
        :confirm-label="afterEnd ? t('closed.clear') : hiding ? t('closed.remove') : t('closed.all')"
        :cancel-label="afterEnd ? t('closed.keep') : t('dialog.cancel')"
        @confirm="confirmHide"
      />
      <OfferShareDialog v-model:open="offerOpen" :sources="sources" />
      <ICloudDialog
        v-model:open="iCloudOpen"
        :grant="replacingGrant"
        :submit="sendICloud"
        @connected="iCloudConnected"
        @replaced="iCloudReplaced"
      />
      <ConfirmDialog
        v-model:open="removeOpen"
        :title="t('grants.removeTitle', { email: removing?.email ?? '' })"
        :description="removeText"
        :confirm-label="t('grants.removeConfirm')"
        :cancel-label="t('dialog.cancel')"
        @confirm="confirmRemove"
      />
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
