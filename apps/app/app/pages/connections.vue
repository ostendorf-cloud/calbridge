<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { CircleAlert, Plus } from '@lucide/vue'

const { t } = useI18n()
const localePath = useLocalePath()

useHead({ title: () => t('connections.title') })

const grants = useGrantsQuery()
const connections = useConnectionsQuery()
// The time on the tiles moves on with every read.
const now = ref(Date.now())
usePolling(() => {
  now.value = Date.now()
  void grants.refetch()
  void connections.refetch()
})

const grantItems = computed(() => grants.data.value ?? [])
const connectionItems = computed(() => connections.data.value ?? [])
// The label of an arrow shows the level and the status in words, so its width follows the language.
const labelWidths = computed(
  () =>
    new Map(
      connectionItems.value.map((connection) => [
        connection.id,
        labelWidthFor(
          t(`connections.level.${connection.level}`),
          t(`connections.health.${connectionStatus(connection, grantItems.value)}`),
        ),
      ]),
    ),
)
const { resumeConnection } = useMutations()
const notify = useNotify()
const failureText = useFailureText()
async function resume(id: string) {
  try {
    await keepFocus(() => resumeConnection.mutateAsync(id))
    notify.success(t('connections.panel.resumed'))
    // The button goes with the new state, so the focus goes to the tile.
    await connections.refresh()
    await nextTick()
    focusIfLost(connectionControl(id))
  } catch (error) {
    notify.error(failureText(error))
  }
}
const graph = computed(() => buildGraph(grantItems.value, connectionItems.value, labelWidths.value))
const rows = computed(() => connectionRows(grantItems.value, connectionItems.value))

// The state of the page lives in the address: `?view=graph` and `?connection=<id>`. Every other view,
// also the old `list`, is the tiles.
const viewParam = useQueryParam('view')
const selected = useQueryParam('connection')
const view = computed(() => (viewParam.value === 'graph' ? 'graph' : 'tiles'))
const views = ['tiles', 'graph'] as const

const status = computed<'loading' | 'error' | 'empty-accounts' | 'empty-connections' | 'content'>(() => {
  if (grants.status.value === 'pending' || connections.status.value === 'pending') return 'loading'
  // A failed refresh keeps what is on the screen: the error shows only while there is no data.
  if (grants.data.value === undefined || connections.data.value === undefined) return 'error'
  if (grantItems.value.length === 0) return 'empty-accounts'
  if (rows.value.length === 0) return 'empty-connections'
  return 'content'
})

// A refresh that failed while the view has data: the view stays, a line says the status may be old.
const refreshFailed = computed(
  () =>
    status.value === 'content' && (grants.status.value === 'error' || connections.status.value === 'error'),
)

const chosen = computed(() => rows.value.find((row) => row.id === selected.value))
const live = computed(() => connectionItems.value.find((c) => c.id === selected.value))
const creating = ref(false)
const canCreate = computed(() => status.value === 'content' || status.value === 'empty-connections')

async function retry() {
  await Promise.all([grants.refetch(), connections.refetch()])
  await focusHeadingIfLost()
}
</script>

<template>
  <CustomPageFrame kind="full">
    <div class="flex w-full min-w-0 flex-col gap-6">
      <header class="flex flex-wrap items-start justify-between gap-3">
        <div>
          <h1 tabindex="-1" class="text-xl font-semibold outline-none">{{ t('connections.title') }}</h1>
          <p class="text-sm text-muted-foreground">{{ t('connections.intro') }}</p>
        </div>
        <div v-if="status === 'content'" class="flex flex-wrap gap-2.5">
          <UiButtonGroup :aria-label="t('connections.view.label')">
            <UiButton
              v-for="name in views"
              :key="name"
              variant="outline"
              class="max-sm:min-h-11"
              :class="view === name ? 'bg-accent!' : 'bg-transparent!'"
              :aria-pressed="view === name"
              @click="viewParam = name === 'graph' ? 'graph' : null"
              >{{ t(`connections.view.${name}`) }}</UiButton
            >
          </UiButtonGroup>
          <UiButton class="max-sm:min-h-11" @click="creating = true"
            ><Plus />{{ t('connections.create.open') }}</UiButton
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
        <UiSkeleton class="h-64 w-full" />
      </div>

      <UiAlert v-else-if="status === 'error'" variant="destructive" role="alert">
        <CircleAlert />
        <UiAlertDescription class="flex flex-wrap items-center gap-3">
          {{ t('states.error') }}
          <UiButton variant="outline" size="sm" @click="retry">{{ t('states.retry') }}</UiButton>
        </UiAlertDescription>
      </UiAlert>

      <section
        v-else-if="status === 'empty-accounts'"
        class="flex flex-col items-start gap-3 rounded-md border p-6"
      >
        <h2 class="font-semibold">{{ t('connections.empty.noAccountsTitle') }}</h2>
        <p class="text-muted-foreground">{{ t('connections.empty.noAccountsText') }}</p>
        <UiButton as-child variant="outline"
          ><NuxtLink :to="localePath('/calendars')">{{ t('nav.calendars') }}</NuxtLink></UiButton
        >
      </section>

      <section
        v-else-if="status === 'empty-connections'"
        class="flex flex-col items-start gap-3 rounded-md border p-6"
      >
        <h2 class="font-semibold">{{ t('connections.empty.noConnectionsTitle') }}</h2>
        <p class="text-muted-foreground">{{ t('connections.empty.noConnectionsText') }}</p>
        <UiButton @click="creating = true"><Plus />{{ t('connections.create.open') }}</UiButton>
      </section>

      <template v-else>
        <UiAlert v-if="refreshFailed" variant="destructive" role="alert">
          <CircleAlert />
          <UiAlertDescription class="flex flex-wrap items-center gap-3">
            {{ t('connections.refreshFailed') }}
            <UiButton variant="outline" size="sm" @click="retry">{{ t('states.retry') }}</UiButton>
          </UiAlertDescription>
        </UiAlert>
        <ConnectionsConnectionGraph v-if="view === 'graph'" :graph="graph" @select="selected = $event" />
        <ConnectionsConnectionList
          v-else
          :rows="rows"
          :now="now"
          :busy="resumeConnection.isLoading.value"
          @select="selected = $event"
          @resume="resume"
        />
      </template>

      <ConnectionsConnectionPanel
        :connection-id="selected"
        :row="chosen"
        :live="live"
        :now="now"
        @close="selected = null"
      />
      <ConnectionsNewConnectionSheet
        v-if="canCreate"
        v-model:open="creating"
        :grants="grantItems"
        @created="selected = $event"
      />
    </div>
  </CustomPageFrame>
</template>
