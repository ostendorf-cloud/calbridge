<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import {
  type AccountState,
  takeMailLink,
  takeProviderReturn,
  type ProfileAccount,
  type ProviderReturn,
  type MailLink,
} from '#ui/accounts'

import { useQueryCache } from '@pinia/colada'
import { preferredLocale, storeLocale } from '#ui/locale'

const props = defineProps<{
  state?: AccountState
  mode: 'deletion' | 'settings' | 'login' | 'invitation' | 'return' | 'mail'
}>()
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
const labels = useAccountLabels()
const cache = useQueryCache()
function clearQueries() {
  for (const entry of cache.getEntries()) cache.remove(entry)
}
async function deleted() {
  const previous = session.user?.id
  session.clear()
  const current = await session.load()
  if (!current || current.id !== previous) clearQueries()
}
let mail: MailLink | undefined
if (props.mode === 'deletion') mail = await takeMailLink(router, 'deletion')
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
    clearQueries()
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
    v-if="mode === 'deletion' || (mode === 'mail' && $route.query.action === 'deletion')"
    :link="mail"
    :config="config"
    :labels="labels"
    :consequences="t('deletionConsequences')"
    @deleted="deleted"
  />
  <CustomAccounts
    v-else
    :state="state"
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
