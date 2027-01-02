<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { CircleAlert } from '@lucide/vue'
import type { Schemas } from '@calbridge/api-client'

const { t } = useI18n()
const notify = useNotify()
const failureText = useFailureText()
const route = useRoute()
const router = useRouter()
const grantsQuery = useGrantsQuery()
const providersQuery = useConnectProvidersQuery()
const connections = useConnectionsQuery()
const { query: sharesQuery, items: shareItems } = useSharesQuery()
const { setTracked, removeGrant, connectICloud, replaceICloudCredential, iCloudBusy, updateGrant } =
  useMutations()

useHead({ title: () => t('calendars.title') })

const grants = computed(() => grantsQuery.data.value ?? [])
const grantsStatus = useViewState(grantsQuery, () => grants.value.length)
const providers = computed(() => providersQuery.data.value ?? [])
const iCloudName = computed(() => providerName('icloud'))
const providerName = (provider: string) => t(`grants.provider.${provider}`)

// The API ends a connect here with `?connected=<provider>` or `?connect_error=<code>`. The page says
// so once and takes the query out of the address, so a reload does not say it again. A failure the
// person can fix at the provider stays on the page with its link, every other result is a toast.
const missingRead = ref<{ provider: Schemas['ConnectProvider']; message: string } | null>(null)
const errorHintId = useId()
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

// The open account lives in the address: `?account=<id>`.
const account = useQueryParam('account')
const opened = computed(() => grants.value.find((grant) => grant.id === account.value))
watch(
  () => account.value !== null && grantsQuery.status.value === 'success' && !opened.value,
  (gone) => {
    if (gone) account.value = null
  },
  { immediate: true },
)

// The panel keeps its content while it fades out.
const shown = shallowRef<Schemas['Grant']>()
watchEffect(() => {
  if (opened.value) shown.value = opened.value
})

// The use of a calendar counts every share, so it waits for the last page.
watch(
  () => [opened.value, sharesQuery.hasNextPage.value, sharesQuery.asyncStatus.value],
  () => {
    if (
      opened.value &&
      sharesQuery.hasNextPage.value &&
      sharesQuery.asyncStatus.value !== 'loading' &&
      sharesQuery.status.value !== 'error'
    )
      void sharesQuery.loadNextPage()
  },
  { immediate: true },
)
const shares = computed(() =>
  sharesQuery.status.value === 'success' && !sharesQuery.hasNextPage.value ? shareItems.value : undefined,
)
const usedBy = computed(() => (connections.status.value === 'success' ? connections.data.value : undefined))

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

async function iCloudReplaced(grant: Schemas['Grant']) {
  notify.success(t('icloud.replaced'))
  // The button that opened the dialog goes once the account works again.
  await grantsQuery.refresh()
  await nextTick()
  focusIfLost(tileControl(grant.id))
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
</script>

<template>
  <CustomPageFrame kind="full">
    <div class="flex w-full min-w-0 flex-col gap-7">
      <header>
        <h1 tabindex="-1" class="text-xl font-semibold outline-none">{{ t('calendars.title') }}</h1>
        <p class="text-sm text-muted-foreground">{{ t('calendars.intro') }}</p>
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
          class="flex flex-col items-start gap-3 rounded-xl border p-4.5 text-sm"
        >
          <h3 class="font-semibold">{{ t('grants.emptyTitle') }}</h3>
          <p class="text-muted-foreground">
            {{ providers.length > 0 ? t('grants.emptyText') : t('grants.noProviders') }}
          </p>
        </div>

        <ul v-else class="grid grid-cols-[repeat(auto-fill,minmax(min(100%,340px),1fr))] gap-4">
          <li
            v-for="grant in grants"
            :key="grant.id"
            :data-tile="grant.id"
            :data-layout-rows="grant.status === 'ok' ? undefined : 'attention'"
          >
            <CalendarsGrantTile
              :grant="grant"
              :providers="providers"
              :busy="grantsBusy"
              @open="account = grant.id"
              @replace="askToReplace(grant)"
            />
          </li>
        </ul>
      </section>

      <section
        v-if="grantsStatus === 'empty' || grantsStatus === 'content'"
        class="flex flex-col gap-3"
        aria-labelledby="add-title"
      >
        <h2 id="add-title" class="font-semibold">{{ t('grants.add.title') }}</h2>
        <CalendarsAddTiles :providers="providers" @icloud="askToConnectICloud" />
      </section>

      <CalendarsGrantPanel
        :open="!!opened"
        :grant="shown"
        :providers="providers"
        :connections="usedBy"
        :shares="shares"
        :busy="grantsBusy"
        @update:open="account = null"
        @track="(calendar, tracked) => track(shown!, calendar, tracked)"
        @interval="changeInterval(shown!, $event)"
        @remove="askToRemove(shown!)"
        @replace="askToReplace(shown!)"
      />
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
    </div>
  </CustomPageFrame>
</template>
