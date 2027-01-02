<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { CircleAlert } from '@lucide/vue'
import type { Schemas } from '@calbridge/api-client'
const { t } = useI18n()
const audit = useAuditEntriesQuery()
const { formatDate } = useFormat()
function auditText(entry: Schemas['AuditEntry']): string {
  return t(auditMessageKey(entry.action, entry.by_you), {
    name: entry.other_name || t(someoneKey(entry.action, entry.by_you)),
  })
}
</script>
<template>
  <div class="grid gap-4">
    <div
      v-if="audit.query.status.value === 'pending'"
      class="flex flex-col gap-3"
      role="status"
      :aria-label="t('states.loading')"
    >
      <UiSkeleton class="h-14 w-full" />
    </div>
    <UiAlert v-else-if="audit.query.status.value === 'error'" variant="destructive" role="alert">
      <CircleAlert />
      <UiAlertDescription class="flex flex-wrap items-center gap-3">
        {{ t('states.error') }}
        <UiButton variant="outline" size="sm" @click="audit.query.refetch().then(focusHeadingIfLost)">{{
          t('states.retry')
        }}</UiButton>
      </UiAlertDescription>
    </UiAlert>
    <p v-else-if="audit.items.value.length === 0" class="text-muted-foreground">
      {{ t('settings.activityEmpty') }}
    </p>
    <ul v-else class="divide-y rounded-md border">
      <li v-for="entry in audit.items.value" :key="entry.id" class="p-3">
        <p>{{ auditText(entry) }}</p>
        <p class="text-sm text-muted-foreground">{{ formatDate(entry.at) }}</p>
      </li>
    </ul>
    <div v-if="audit.query.hasNextPage.value">
      <UiButton
        variant="outline"
        :disabled="audit.query.asyncStatus.value === 'loading'"
        @click="audit.query.loadNextPage()"
      >
        {{ t('states.more') }}
      </UiButton>
    </div>
  </div>
</template>
