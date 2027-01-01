<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { settingsLabels } from '#ui/settings'
const { t, locale } = useI18n()
const labels = computed(() => ({ ...settingsLabels[locale.value], theme: t('preferences.theme') }))
const groups = computed(() => settingsGroups(t('settings.activity')))
useHead({ title: () => t('settings.title') })
</script>
<template>
  <CustomSettingsPage
    app-only
    :labels="labels"
    :groups="groups"
    :card-labels="{ 'activity-log': t('settings.activity') }"
  >
    <template #activity-log
      ><CustomSettingsCard :title="t('settings.activity')" :description="t('settings.activityText')"
        ><SettingsActivity /></CustomSettingsCard
    ></template>
  </CustomSettingsPage>
</template>
