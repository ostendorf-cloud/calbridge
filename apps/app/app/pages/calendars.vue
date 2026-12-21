<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { CircleAlert, Share2 } from '@lucide/vue'
import type { Schemas } from '@calbridge/api-client'

const { t } = useI18n()
const notify = useNotify()
const failureText = useFailureText()
const { query, items } = useSharesQuery()
const { changeLevel, endShare } = useMutations()

useHead({ title: () => t('calendars.title') })

const status = useViewState(query, () => items.value.length)
const offered = computed(() => items.value.filter((s) => s.side === 'offered'))
const received = computed(() => items.value.filter((s) => s.side === 'received'))

const offerOpen = ref(false)
const confirmOpen = ref(false)
const ending = ref<Schemas['Share'] | null>(null)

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
          offered
          :busy="changeLevel.isLoading.value || endShare.isLoading.value"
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

    <OfferShareDialog v-model:open="offerOpen" />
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
