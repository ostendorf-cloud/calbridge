<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { settingsLabels } from '#ui/settings'
const { t, locale } = useI18n()
const { languages, language } = useAppearance()
const labels = computed(() => ({ ...settingsLabels[locale.value], theme: t('preferences.theme') }))
const groups = computed(() => [
  { id: 'general', label: labels.value.general, cards: ['account', 'appearance'] },
  { id: 'activity', label: t('settings.activity'), cards: ['activity-log'] },
])
useHead({ title: () => t('settings.title') })
</script>
<template>
  <CustomSettingsPage
    :labels="labels"
    :groups="groups"
    :card-labels="{ 'activity-log': t('settings.activity') }"
  >
    <template #account>
      <SettingsSignInMethods />
      <a class="underline" href="/v1/me/export" download>{{ t('downloadAccount') }}</a>
    </template>
    <template #appearance
      ><CustomSettingsAppearance v-model:locale="language" :locales="languages" :labels="labels"
    /></template>
    <template #activity-log
      ><CustomSettingsCard :title="t('settings.activity')" :description="t('settings.activityText')"
        ><SettingsActivity /></CustomSettingsCard
    ></template>
  </CustomSettingsPage>
</template>
