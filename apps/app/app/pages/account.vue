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
const devices = computed(() => ({
  heading: t('personal.devices'),
  created: t('personal.created'),
  lastUsed: t('personal.lastUsed'),
  expires: t('personal.expires'),
  current: t('personal.current'),
  loading: t('states.loading'),
  empty: t('personal.empty'),
  more: t('personal.more'),
  retry: t('states.retry'),
  loadError: t('personal.loadError'),
  logoutAll: t('personal.logoutAll'),
  confirm: t('personal.confirm'),
  consequences: t('personal.consequences'),
  cancel: t('accounts.cancel'),
  loggingOut: t('personal.loggingOut'),
  logoutError: t('personal.logoutError'),
  loggedOut: t('accounts.signedOut'),
}))
const account = computed(() => state.snapshot?.account)
const panels = computed(() => ({
  profile: { label: t('personal.edit') },
  ...(state.snapshot?.offered.passkey ? { passkeys: { label: t('personal.passkeys') } } : {}),
  password: { label: t('accounts.password') },
  'second-factor': { label: t('accounts.secondFactor') },
  'linked-sign-ins': { label: t('personal.linked') },
  'api-keys': { label: t('accounts.apiKeys') },
  export: { label: labels.value.export },
  delete: { label: t('accounts.deletion') },
}))
const session = useSessionStore()
const clearQueries = useClearAccountQueries()
const localePath = useLocalePath()
watch(account, async (next, old) => {
  if (!next && !state.snapshot) return
  if (!old && next?.id === session.user?.id) return
  if (
    old &&
    next &&
    old.id === next.id &&
    old.displayName === next.displayName &&
    old.pictureVersion === next.pictureVersion
  )
    return
  if (!next || session.user?.id !== next.id) clearQueries()
  session.clear()
  if (!next || !(await session.load())) await navigateTo(localePath('/sign-in'))
})
useHead({ title: () => t('personal.title') })
</script>
<template>
  <CustomAccountPage
    :labels="{
      ...labels,
      title: t('personal.title'),
      description: t('personal.description'),
      signIn: t('personal.methods'),
      devices: devices.heading,
      close: t('accounts.dismiss'),
      loading: t('states.loading'),
    }"
    :profile="account ? { ...account, name: account.displayName || account.email } : undefined"
    :panels="panels"
    :second-factor-enabled="state.snapshot?.methods?.totp_enabled"
    :loading="!state.snapshot && state.pending"
    :error="!account && !state.pending ? state.message || accountLabels.error : undefined"
    @retry="state.reload"
  >
    <template #profile>
      <p role="status">{{ state.message }}</p>
      <CustomProfileEditor
        v-if="account && accountLabels.editor"
        :account="account"
        :state="state"
        :labels="accountLabels.editor"
        :cancel="accountLabels.cancel"
      />
      <UiButton
        v-if="state.choices.some((c) => c.action === 'sendMail')"
        :disabled="state.pending"
        @click="state.sendConfirmationMail()"
        >{{ accountLabels.sendMail }}</UiButton
      >
    </template>
    <template
      v-for="method in ['password', 'passkeys', 'second-factor', 'linked-sign-ins', 'api-keys'] as const"
      :key="method"
      #[method]
    >
      <SettingsSignInMethods :state="state" :method="method" />
    </template>
    <template #devices-action
      ><UiButton
        variant="ghost"
        class="h-auto min-h-11 whitespace-normal"
        :aria-disabled="!state.canLogoutOthers"
        @click="state.logoutOthers?.()"
        >{{ t('personal.others') }}</UiButton
      ></template
    >
    <template #devices
      ><CustomAccountSessions
        class="[&_button]:h-auto [&_button]:min-h-11 [&_button]:max-w-full [&_button]:whitespace-normal"
        :state="state"
        :labels="devices"
        :locale="locale"
        compact
    /></template>
    <template #appearance>
      <div data-ui-account-part="appearance" class="divide-y">
        <div class="flex flex-wrap items-center justify-between gap-2">
          {{ labels.language
          }}<CustomLanguageSwitch
            v-model="language"
            show-name
            :locales="languages"
            :label="labels.language"
          />
        </div>
        <div class="flex flex-wrap items-center justify-between gap-2">
          {{ labels.theme
          }}<CustomThemeSwitch
            class="max-w-full flex-wrap"
            inline
            :label="labels.theme"
            :light-label="labels.light"
            :dark-label="labels.dark"
            :system-label="labels.system"
          />
        </div>
      </div>
    </template>
    <template #export
      ><a class="underline" href="/v1/me/export" download>{{ t('downloadAccount') }}</a></template
    >
    <template #delete>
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
  </CustomAccountPage>
</template>
