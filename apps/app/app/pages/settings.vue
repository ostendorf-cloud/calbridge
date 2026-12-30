<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { CircleAlert } from '@lucide/vue'
import type { Schemas } from '@calbridge/api-client'
const { t } = useI18n()
const { languages, language, mode } = useAppearance()
const audit = useAuditEntriesQuery()
const { formatDate } = useFormat()
useHead({ title: () => t('settings.title') })
const themeOptions = computed(() => colorModes.map((value) => ({ value, label: t(`theme.${value}`) })))
const languageOptions = computed(() => languages.value.map((l) => ({ value: l.code, label: l.name })))
function auditText(entry: Schemas['AuditEntry']): string {
  return t(auditMessageKey(entry.action, entry.by_you), { name: entry.other_name || t('audit.someone') })
}
</script>
<template>
  <CustomPageFrame kind="settings">
    <div class="grid min-w-0 items-start gap-8 @5xl/page-frame:grid-cols-[minmax(0,36rem)_minmax(0,1fr)]">
      <h1 tabindex="-1" class="col-span-full text-xl font-semibold outline-none">
        {{ t('settings.title') }}
      </h1>

      <div class="grid min-w-0 gap-4">
        <AccountPanel mode="settings" />
        <a class="underline" href="/v1/me/export" download>{{ t('downloadAccount') }}</a>
      </div>
      <div class="grid min-w-0 gap-8">
        <section class="flex max-w-xl flex-col gap-4" aria-labelledby="appearance-title">
          <h2 id="appearance-title" class="font-semibold">{{ t('settings.appearance') }}</h2>
          <SelectField v-model="language" :label="t('preferences.language')" :options="languageOptions" />
          <SelectField v-model="mode" :label="t('preferences.theme')" :options="themeOptions" />
        </section>

        <section class="flex flex-col gap-4" aria-labelledby="activity-title">
          <h2 id="activity-title" class="font-semibold">{{ t('settings.activity') }}</h2>
          <p class="text-sm text-muted-foreground">{{ t('settings.activityText') }}</p>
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
              <UiButton variant="outline" size="sm" @click="audit.query.refetch()">{{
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
        </section>
      </div>
    </div>
  </CustomPageFrame>
</template>
