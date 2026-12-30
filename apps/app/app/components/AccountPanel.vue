<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import {
  accountDeletionLabels,
  takeMailLink,
  takeProviderReturn,
  type ProfileAccount,
  type ProviderReturn,
  type MailLink,
  type AccountLabels,
} from '#ui/accounts'

import { preferredLocale, storeLocale } from '#ui/locale'

const props = defineProps<{ mode: 'settings' | 'login' | 'invitation' | 'return' | 'mail' }>()
const { locale, setLocale, t } = useI18n()
const { languages, language } = useAppearance()
const session = useSessionStore()
const { $api } = useNuxtApp()
const localePath = useLocalePath()
const router = useRouter()
const config = accountConfig()
if (props.mode === 'return') config.providerReturnPath = providerLanding(router.currentRoute.value.path)
const signIn = computed(() => ({
  primary: props.mode === 'login' || props.mode === 'return',
  heading: t('signIn.title'),
  divider: t('signIn.divider'),
}))
if (props.mode === 'login') config.returnTo = localePath('/')
if (props.mode === 'invitation') config.returnTo = localePath('/invite')
const labels = computed(() => {
  return {
    ...({
      login: t('accounts.login'),
      signup: t('accounts.signup'),
      logout: t('accounts.logout'),
      provider: t('accounts.provider', { provider: '{provider}' }),
      passkey: t('accounts.passkey'),
      complete: t('accounts.complete'),
      confirmTotp: t('accounts.confirmTotp'),
      change_password: t('accounts.change_password'),
      link_oidc: t('accounts.link_oidc'),
      unlink_oidc: t('accounts.unlink_oidc'),
      setup_totp: t('accounts.setup_totp'),
      disable_totp: t('accounts.disable_totp'),
      regenerate_codes: t('accounts.regenerate_codes'),
      create_api_key: t('accounts.create_api_key'),
      revoke: t('accounts.revoke'),
      deletion: t('accounts.deletion'),
      email: t('accounts.email'),
      password: t('accounts.password'),
      newPassword: t('accounts.newPassword'),
      currentPassword: t('accounts.currentPassword'),
      name: t('accounts.name'),
      scope: t('accounts.scope'),
      otp: t('accounts.otp'),
      recovery: t('accounts.recovery'),
      register_passkey: t('accounts.register_passkey'),
      remove_passkey: t('accounts.remove_passkey'),
      resetRequest: t('accounts.resetRequest'),
      reset: t('accounts.reset'),
      confirmEmail: t('accounts.confirmEmail'),
      sendMail: t('accounts.sendMail'),
      retry: t('accounts.retry'),
      pending: t('accounts.pending'),
      success: t('accounts.success'),
      accepted: t('accounts.accepted'),
      cancel: t('accounts.cancel'),
      dismiss: t('accounts.dismiss'),
      error: t('accounts.error'),
      invalidInput: t('accounts.invalidInput'),
      unsupported: t('accounts.unsupported'),
      canceled: t('accounts.canceled'),
      profile: t('accounts.profile'),
      account: t('accounts.account'),
      security: t('accounts.security'),
      apiKeys: t('accounts.apiKeys'),
      warning: t('accounts.warning'),
      language: t('accounts.language'),
      secret: t('accounts.secret'),
      codes: t('accounts.codes'),
      setup: t('accounts.setup'),
      remaining: t('accounts.remaining'),
      recent: t('accounts.recent'),
      verify: t('accounts.verify'),
      unknownProvider: t('accounts.unknownProvider'),
      secondFactor: t('accounts.secondFactor'),
      emptyKeys: t('accounts.emptyKeys'),
      emptyPasskeys: t('accounts.emptyPasskeys'),
      signedOut: t('accounts.signedOut'),
      access: {
        mailRequest: t('accounts.access.mailRequest'),
        mailLogin: t('accounts.access.mailLogin'),
        inbox: t('accounts.access.inbox'),
        invalidMail: t('accounts.access.invalidMail'),
        closed: t('accounts.access.closed'),
        invitation_only: t('accounts.access.invitation_only'),
        open: t('accounts.access.open'),
        combined: t('accounts.access.combined'),
      },
      editor: {
        name: t('accounts.editor.name'),
        hint: t('accounts.editor.hint'),
        saveName: t('accounts.editor.saveName'),
        clear: t('accounts.editor.clear'),
        picture: t('accounts.editor.picture'),
        replace: t('accounts.editor.replace'),
        remove: t('accounts.editor.remove'),
        savePicture: t('accounts.editor.savePicture'),
        preview: t('accounts.editor.preview'),
        horizontal: t('accounts.editor.horizontal'),
        vertical: t('accounts.editor.vertical'),
        zoom: t('accounts.editor.zoom'),
        invalidName: t('accounts.editor.invalidName'),
        invalidPicture: t('accounts.editor.invalidPicture'),
        large: t('accounts.editor.large'),
      },
      invitations: {
        open: t('accounts.invitations.open'),
        invalid: t('accounts.invitations.invalid'),
        expired: t('accounts.invitations.expired'),
        revoked: t('accounts.invitations.revoked'),
        exhausted: t('accounts.invitations.exhausted'),
        mismatch: t('accounts.invitations.mismatch'),
        confirmation: t('accounts.invitations.confirmation'),
        accepted: t('accounts.invitations.accepted'),
        from: t('accounts.invitations.from'),
        destination: t('accounts.invitations.destination'),
        purpose: t('accounts.invitations.purpose'),
        accept: t('accounts.invitations.accept'),
        request: t('accounts.invitations.request'),
        proof: t('accounts.invitations.proof'),
        paste: t('accounts.invitations.paste'),
        manage: t('accounts.invitations.manage'),
        delivery: t('accounts.invitations.delivery'),
        mail: t('accounts.invitations.mail'),
        link: t('accounts.invitations.link'),
        expires: t('accounts.invitations.expires'),
        create: t('accounts.invitations.create'),
        copy: t('accounts.invitations.copy'),
        copied: t('accounts.invitations.copied'),
        copyFailed: t('accounts.invitations.copyFailed'),
        empty: t('accounts.invitations.empty'),
        revoke: t('accounts.invitations.revoke'),
        denied: t('accounts.invitations.denied'),
        switchAccount: t('accounts.invitations.switchAccount'),
        apply: t('accounts.invitations.apply'),
        sent: t('accounts.invitations.sent'),
      },
      problems: {
        unauthorized: t('accounts.problems.unauthorized'),
        oidc_failed: t('accounts.problems.oidc_failed'),
        oidc_refused: t('accounts.problems.oidc_refused'),
        oidc_stale: t('accounts.problems.oidc_stale'),
      },
    } satisfies AccountLabels),
    accountDeletion: accountDeletionLabels[locale.value === 'de-DE' ? 'de-DE' : 'en-US'],
  }
})
let mail: MailLink | undefined
if (props.mode === 'invitation') mail = await takeMailLink(router, 'invitation')
if (props.mode === 'mail') {
  const action = router.currentRoute.value.query.action
  if (action === 'mailLogin' || action === 'reset' || action === 'confirmEmail' || action === 'deletion')
    mail = await takeMailLink(router, action)
  if (action === 'deletion') await setLocale(preferredLocale(appLocales, defaultLocale))
}
if (props.mode === 'invitation' || mail?.action === 'mailLogin') {
  const linkLocale = router.currentRoute.value.query.locale
  config.fetch = mailLinkFetch(() => locale.value, linkLocale)
}
const incoming = props.mode === 'return' ? await takeProviderReturn(router, config) : undefined
// The shared panel calls finish only after the provider and any second factor succeed.
const handoff: ProviderReturn | undefined =
  props.mode !== 'return'
    ? undefined
    : {
        consume(current) {
          const result = incoming?.consume(current) ?? {}
          const intent = result.intent
          if (!intent && !result.finish) {
            return {
              ...result,
              finish: async () => {
                await router.replace(localePath('/sign-in'))
              },
            }
          }
          if (intent?.flow !== 'login') return result
          const path = intent.destination ?? ''
          const tag = localeOfPath(path)
          return { ...result, finish: () => enter(tag && path === '/' + tag + '/invite' ? tag : undefined) }
        },
      }
async function changed(person?: ProfileAccount) {
  if (props.mode === 'return') return
  session.clear()
  if (!person) {
    await navigateTo(localePath('/sign-in'))
    return
  }
  if (props.mode === 'settings') {
    await session.load()
    return
  }
  await enter(props.mode === 'invitation' ? locale.value : undefined)
}
async function enter(invitedLocale?: string) {
  session.clear()
  const me = await session.load()
  if (!me) return
  if (invitedLocale && me.locale !== toApiLocale(invitedLocale)) {
    const { data } = await $api.PATCH('/v1/me', { body: { locale: toApiLocale(invitedLocale) } })
    if (data) session.user = data
  }
  const tag = fromApiLocale(session.user?.locale ?? me.locale)
  storeLocale(tag)
  await router.replace('/' + tag)
}
</script>
<template>
  <CustomAccountDeletionPage
    v-if="mode === 'mail' && $route.query.action === 'deletion'"
    :link="mail"
    :config="config"
    :labels="labels"
    :consequences="t('deletionConsequences')"
    @deleted="changed()"
  />
  <CustomAccounts
    v-else
    :config="config"
    :labels="labels"
    :sign-in="signIn"
    :locale="locale"
    :locales="languages"
    :actions="{ apiKeys: true, deletion: true, totpSetup: true, confirmationMail: true }"
    :mail="mail"
    :provider-return="handoff"
    :deletion="{ consequences: t('deletionConsequences') }"
    @locale="language = $event"
    @account="changed"
    @profile="changed"
  >
    <template #logo
      ><span class="flex items-center gap-2 font-semibold"><BrandMark />{{ t('app.name') }}</span></template
    >
    <template #deletion-export
      ><a class="underline" href="/v1/me/export" download>{{ t('downloadAccount') }}</a></template
    >
  </CustomAccounts>
</template>
