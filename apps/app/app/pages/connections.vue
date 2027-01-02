<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { CircleAlert, LayoutList, Plus, Workflow } from '@lucide/vue'

const { t } = useI18n()
const localePath = useLocalePath()

useHead({ title: () => t('connections.title') })

const grants = useGrantsQuery()
const connections = useConnectionsQuery()
usePolling(() => {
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
const { deleteConnection } = useMutations()
const notify = useNotify()
const failureText = useFailureText()
const deleting = ref('')
const deleteOpen = ref(false)
const shared = computed(() => !!connectionItems.value.find((c) => c.id === deleting.value)?.share_id)
function askDelete(id: string) {
  deleting.value = id
  deleteOpen.value = true
}
async function confirmDelete(copies: 'remove' | 'keep') {
  const id = deleting.value
  try {
    await deleteConnection.mutateAsync({ id, copies })
    notify.success(t('connections.panel.deleteStarted'))
    await nextTick()
    focusIfLost(connectionControl(id) ?? document.querySelector('h1'))
  } catch (error) {
    notify.error(failureText(error))
  }
}
const graph = computed(() => buildGraph(grantItems.value, connectionItems.value, labelWidths.value))
const rows = computed(() => connectionRows(grantItems.value, connectionItems.value))

// The state of the page lives in the address: `?view=graph|list` and `?connection=<id>`.
const viewParam = useQueryParam('view')
const selected = useQueryParam('connection')
const phone = ref(false)
onMounted(() => {
  const media = window.matchMedia('(max-width: 639px)')
  phone.value = media.matches
  const update = (event: MediaQueryListEvent) => (phone.value = event.matches)
  media.addEventListener('change', update)
  onBeforeUnmount(() => media.removeEventListener('change', update))
})
const view = computed<'graph' | 'list'>(() => {
  if (viewParam.value === 'graph' || viewParam.value === 'list') return viewParam.value
  return phone.value ? 'list' : 'graph'
})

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
        <div class="flex flex-col gap-2">
          <h1 tabindex="-1" class="text-xl font-semibold outline-none">{{ t('connections.title') }}</h1>
          <p class="max-w-prose text-muted-foreground">{{ t('connections.intro') }}</p>
        </div>
        <div v-if="status === 'content'">
          <UiButton @click="creating = true"><Plus />{{ t('connections.create.open') }}</UiButton>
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
        <div>
          <UiButton v-if="view === 'graph'" variant="outline" @click="viewParam = 'list'">
            <LayoutList />{{ t('connections.view.showList') }}
          </UiButton>
          <UiButton v-else variant="outline" @click="viewParam = 'graph'">
            <Workflow />{{ t('connections.view.showGraph') }}
          </UiButton>
        </div>
        <ConnectionsConnectionGraph v-if="view === 'graph'" :graph="graph" @select="selected = $event" />
        <ConnectionsConnectionList v-else :rows="rows" @remove="askDelete" @select="selected = $event" />
      </template>

      <ConnectionsDeleteConnectionDialog
        v-model:open="deleteOpen"
        :shared="shared"
        @confirm="confirmDelete"
      />
      <ConnectionsConnectionPanel
        :connection-id="selected"
        :row="chosen"
        :live="live"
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
