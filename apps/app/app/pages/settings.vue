<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { useAccounts } from '#ui/accounts'
import { settingsLabels } from '#ui/settings'
const { t, locale } = useI18n()
const { languages, language } = useAppearance()
const accountLabels = useAccountLabels()
const state = useAccounts(
  accountConfig(),
  () => accountLabels.value,
  () => ({ apiKeys: true, deletion: true, totpSetup: true, confirmationMail: true }),
  undefined,
  undefined,
  () => locale.value,
)
const labels = computed(() => ({ ...settingsLabels[locale.value], theme: t('preferences.theme') }))
const groups = computed(() => [
  { id: 'general', label: labels.value.general, cards: ['account', 'appearance', 'delete-account'] },
  { id: 'activity', label: t('settings.activity'), cards: ['activity-log'] },
])
useHead({ title: () => t('settings.title') })
</script>
<template>
  <CustomSettingsPage
    :labels="labels"
    :groups="groups"
    :card-labels="{ 'delete-account': t('accounts.deletion'), 'activity-log': t('settings.activity') }"
  >
    <template #account>
      <SettingsSignInMethods :state="state" />
      <a class="underline" href="/v1/me/export" download>{{ t('downloadAccount') }}</a>
    </template>
    <template #appearance
      ><CustomSettingsAppearance v-model:locale="language" :locales="languages" :labels="labels"
    /></template>
    <template #delete-account>
      <CustomAccountDeletion
        :state="state"
        :labels="accountLabels"
        :locale="locale"
        :consequences="t('deletionConsequences')"
      >
        <template #export
          ><a class="underline" href="/v1/me/export" download>{{ t('downloadAccount') }}</a></template
        >
      </CustomAccountDeletion>
    </template>
    <template #activity-log
      ><CustomSettingsCard :title="t('settings.activity')" :description="t('settings.activityText')"
        ><SettingsActivity /></CustomSettingsCard
    ></template>
  </CustomSettingsPage>
</template>
