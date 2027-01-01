<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { Languages, SunMoon } from '@lucide/vue'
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
const linked = computed(() => [
  ...new Set(
    state.snapshot?.methods?.identities.items.map(
      (item) => item.provider?.display_name || accountLabels.value.unknownProvider,
    ),
  ),
])
const panels = computed(() => {
  const snapshot = state.snapshot
  return {
    profile: { label: t('personal.edit') },
    ...(snapshot?.offered.passkey
      ? {
          passkeys: {
            label: t('personal.passkeys'),
            summary: t('personal.summary.passkeys', snapshot.passkeys.length),
          },
        }
      : {}),
    password: {
      label: t('accounts.password'),
      summary: t(
        snapshot?.methods?.password_set ? 'personal.summary.password' : 'personal.summary.noPassword',
      ),
    },
    'second-factor': {
      label: t('accounts.secondFactor'),
      summary: t(snapshot?.methods?.totp_enabled ? 'personal.summary.totp' : 'personal.summary.noTotp'),
    },
    'linked-sign-ins': {
      label: t('personal.linked'),
      summary: linked.value.join(', ') || t('personal.summary.noLinked'),
    },
    'api-keys': {
      label: t('accounts.apiKeys'),
      summary: t('personal.summary.apiKeys', snapshot?.keys.length ?? 0),
    },
    export: { label: labels.value.export, summary: t('personal.summary.export') },
    delete: {
      label: t('accounts.deletion'),
      summary: snapshot?.deletion?.email_confirmation_required ? t('personal.summary.deletion') : undefined,
    },
  }
})
// All panels share one state. A message belongs to the panel that was open when its action started,
// so a change of the panel clears it. A running action clears it once it has ended.
// A new key or new recovery codes can be read only once. Every panel shows them, so they stay until
// a panel was open.
const route = useRoute()
const unread = computed(() => !!(state.result.secret || state.result.codes))
let leftPanel = false
watch(
  () => route.query.panel,
  (_, left) => {
    if (unread.value && !left) return
    if (state.pending) leftPanel = true
    else state.dismiss()
  },
)
watch([() => state.pending, unread], ([pending, kept]) => {
  if (pending || kept || !leftPanel) return
  leftPanel = false
  state.dismiss()
})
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
      <SettingsAccountDialog :state="state" />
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
        class="h-auto min-h-11 whitespace-normal max-sm:max-w-36"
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
        <div class="flex flex-wrap items-center justify-between gap-3 py-3 first:pt-0 last:pb-0">
          <div class="flex min-w-0 flex-1 basis-40 items-center gap-3">
            <span class="grid size-9 shrink-0 place-items-center rounded-lg bg-muted text-muted-foreground">
              <Languages class="size-4" aria-hidden="true" />
            </span>
            <div class="min-w-0">
              <p class="text-sm font-medium">{{ labels.language }}</p>
              <p class="text-sm text-muted-foreground">{{ t('personal.summary.language') }}</p>
            </div>
          </div>
          <CustomLanguageSwitch
            v-model="language"
            class="ml-auto"
            show-name
            :locales="languages"
            :label="labels.language"
          />
        </div>
        <div class="flex flex-wrap items-center justify-between gap-3 py-3 first:pt-0 last:pb-0">
          <div class="flex min-w-0 flex-1 basis-40 items-center gap-3">
            <span class="grid size-9 shrink-0 place-items-center rounded-lg bg-muted text-muted-foreground">
              <SunMoon class="size-4" aria-hidden="true" />
            </span>
            <div class="min-w-0">
              <p class="text-sm font-medium">{{ labels.theme }}</p>
            </div>
          </div>
          <CustomThemeSwitch
            class="ml-auto max-w-full flex-wrap"
            inline
            :label="labels.theme"
            :light-label="labels.light"
            :dark-label="labels.dark"
            :system-label="labels.system"
          />
        </div>
      </div>
    </template>
    <template #export>
      <a class="underline" href="/v1/me/export" download>{{ t('downloadAccount') }}</a>
      <SettingsAccountDialog :state="state" />
    </template>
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
      <SettingsAccountDialog :state="state" />
    </template>
  </CustomAccountPage>
</template>

<style>
/* The shared page opens a panel with this switch, and the trigger replaces the state the switch takes its
   color from. aria-checked still holds the value. */
[data-ui-account-page] [role='switch'][aria-checked='true'] {
  background: var(--primary);
}
[data-ui-account-page] [role='switch'][aria-checked='false'] {
  background: var(--input);
}
/* The other rows are buttons with this inset, so the icons stand in one column. */
[data-ui-account-page] li > [data-layout-settings-row] {
  padding-left: calc(var(--spacing) * 3);
}
</style>
