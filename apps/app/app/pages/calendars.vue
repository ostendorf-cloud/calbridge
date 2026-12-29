<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { CircleAlert, Plus, Share2 } from '@lucide/vue'
import type { Schemas } from '@calbridge/api-client'

const { t } = useI18n()
const notify = useNotify()
const failureText = useFailureText()
const { $settings } = useNuxtApp()
const route = useRoute()
const router = useRouter()
const { query, items } = useSharesQuery()
const grantsQuery = useGrantsQuery()
const providersQuery = useConnectProvidersQuery()
const {
  changeLevel,
  endShare,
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
const sources = computed(() =>
  grants.value.flatMap((g) =>
    g.calendars.filter((c) => c.tracked).map((c) => ({ value: c.id, label: c.name + ' (' + g.email + ')' })),
  ),
)
async function bind(id: string, source: string) {
  try {
    await changeLevel.mutateAsync({ id, source_calendar_id: source })
  } catch (error) {
    notify.error(failureText(error))
  }
}
const grantsStatus = useViewState(grantsQuery, () => grants.value.length)
const providers = computed(() => providersQuery.data.value ?? [])
const iCloudName = computed(() => providerName('icloud'))
const connectLink = (provider: string) => connectStartUrl($settings.api_url, provider)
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
const offered = computed(() => items.value.filter((s) => s.side === 'offered'))
const received = computed(() => items.value.filter((s) => s.side === 'received'))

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
  } catch (error) {
    notify.error(failureText(error))
  }
}

async function track(grant: Schemas['Grant'], calendar: Schemas['GrantCalendar'], tracked: boolean) {
  try {
    await setTracked.mutateAsync({ grant: grant.id, calendar: calendar.id, tracked })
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

async function changeInterval(grant: Schemas['Grant'], seconds: number) {
  try {
    await updateGrant.mutateAsync({ grant: grant.id, poll_interval_seconds: seconds })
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

const endText = computed(() => {
  const share = ending.value
  if (!share) return ''
  return t(share.side === 'offered' ? 'end.textOffered' : 'end.textReceived', {
    name: (share.side === 'offered' ? share.to_email : share.other_name) || t('shares.unnamed'),
  })
})

async function confirmEnd() {
  const share = ending.value
  if (!share) return
  try {
    await endShare.mutateAsync(share.id)
    notify.success(t('end.done'))
  } catch (error) {
    notify.error(failureText(error))
  }
}

async function setLevel(id: string, level: Schemas['ShareLevel']) {
  try {
    await changeLevel.mutateAsync({ id, level })
  } catch (error) {
    notify.error(failureText(error))
  }
}
</script>

<template>
  <div class="mx-auto flex w-full max-w-3xl flex-col gap-8">
    <header class="flex flex-wrap items-center justify-between gap-3">
      <h1 tabindex="-1" class="text-xl font-semibold outline-none">{{ t('calendars.title') }}</h1>
      <UiButton @click="offerOpen = true"><Share2 />{{ t('calendars.share') }}</UiButton>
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
                :href="connectLink(missingRead.provider)"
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
          <UiButton variant="outline" size="sm" @click="grantsQuery.refetch()">{{
            t('states.retry')
          }}</UiButton>
        </UiAlertDescription>
      </UiAlert>

      <div v-else-if="grantsStatus === 'empty'" class="flex flex-col items-start gap-3 rounded-md border p-6">
        <h3 class="font-semibold">{{ t('grants.emptyTitle') }}</h3>
        <p class="text-muted-foreground">
          {{ providers.length > 0 ? t('grants.emptyText') : t('grants.noProviders') }}
        </p>
        <div class="flex flex-wrap gap-2">
          <UiButton v-for="provider in providers" :key="provider" as-child>
            <a
              :href="connectLink(provider)"
              :aria-describedby="provider === 'google' ? connectHintId : undefined"
              ><Plus aria-hidden="true" />{{ t('grants.connect', { provider: providerName(provider) }) }}</a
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
          <UiButton v-for="provider in providers" :key="provider" variant="outline" size="sm" as-child>
            <a
              :href="connectLink(provider)"
              :aria-describedby="provider === 'google' ? connectHintId : undefined"
              ><Plus aria-hidden="true" />{{ t('grants.connect', { provider: providerName(provider) }) }}</a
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
        <UiButton variant="outline" size="sm" @click="query.refetch()">{{ t('states.retry') }}</UiButton>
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
    </template>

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
      :title="t('end.title')"
      :description="endText"
      :confirm-label="t('end.confirm')"
      :cancel-label="t('dialog.cancel')"
      @confirm="confirmEnd"
    />
  </div>
</template>
