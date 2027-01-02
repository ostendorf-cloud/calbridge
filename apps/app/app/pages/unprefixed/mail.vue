<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { takeMailLink, type MailLink } from '#ui/accounts'
import { preferredLocale } from '#ui/locale'

definePageMeta({ path: '/account-mail', name: 'account-mail', i18n: false, layout: 'blank' })
const { t, setLocale } = useI18n()
const session = useSessionStore()
const router = useRouter()
const { query } = useRoute()
const { action } = query
const link = shallowRef<MailLink>()
const title = computed(() => {
  if (link.value?.action === 'confirmEmail') return t('accounts.confirmEmail')
  if (link.value?.action === 'reset') return t('accounts.reset')
  return t('signIn.title')
})
useHead({ title })
if (action === 'mailLogin') await setLocale(mailLoginLocale(query.locale))
if (action === 'confirmEmail' || action === 'reset') {
  await setLocale(preferredLocale(appLocales, defaultLocale))
  // A session would send the sign-in panel straight to the calendars, before the link is used.
  if (await session.load().catch(() => null)) link.value = await takeMailLink(router, action)
}
</script>
<template>
  <CustomPageFrame kind="reading">
    <div class="grid gap-6">
      <h1 v-if="$route.query.action !== 'deletion'" tabindex="-1" class="text-xl font-semibold">
        {{ title }}
      </h1>
      <MailLinkPanel v-if="link" :link="link" />
      <AccountPanel v-else mode="mail" />
    </div>
  </CustomPageFrame>
</template>
