<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { accountClient } from '#ui/accounts'
// The menu of the person at the bottom of the sidebar: language, theme, settings, sign out.
const { t } = useI18n()
const { languages, language } = useAppearance()
const session = useSessionStore()
const localePath = useLocalePath()
const notify = useNotify()

const name = computed(() => session.user?.display_name || email.value || t('accounts.account'))
// Include the visible avatar initials in the accessible name of the trigger.
const menuLabel = computed(() => {
  const words = name.value.trim().split(/\s+/u)
  const segmenter = new Intl.Segmenter(undefined, { granularity: 'grapheme' })
  const initials = (words.length > 1 ? [words[0], words.at(-1)] : words)
    .map((word) => segmenter.segment(word ?? '').containing(0)?.segment ?? '')
    .join('')
    .toUpperCase()
  return t('userMenu.label') + ' ' + initials
})
const picture = ref<string>()
const email = ref('')
watch(
  () => session.user,
  async (user, _, onCleanup) => {
    picture.value = undefined
    email.value = ''
    if (!user) return
    let active = true
    onCleanup(() => {
      active = false
    })
    const result = await accountClient(accountConfig())
      .GET('/v1/accounts/current/profile')
      .catch(() => undefined)
    const data = result?.data
    if (!active || data?.account_id !== user.id) return
    email.value = data.email
    if (data.picture_version)
      picture.value =
        '/auth/v1/accounts/' +
        encodeURIComponent(user.id) +
        '/pictures/' +
        encodeURIComponent(data.picture_version)
  },
  { immediate: true },
)

async function signOut() {
  try {
    await session.signOut()
    await navigateTo(localePath('/sign-in'))
  } catch (error) {
    notify.failure(error)
  }
}
</script>

<template>
  <div v-if="session.user" class="flex items-center gap-2">
    <CustomUserMenu
      v-model="language"
      variant="button"
      :account-id="session.user.id"
      :name="name"
      :picture-url="picture"
      :locales="languages"
      :settings-to="localePath('/settings')"
      :labels="{
        menu: menuLabel,
        language: t('preferences.language'),
        theme: t('preferences.theme'),
        light: t('theme.light'),
        dark: t('theme.dark'),
        system: t('theme.system'),
        settings: t('nav.settings'),
        signOut: t('userMenu.signOut'),
      }"
      @sign-out="signOut"
    />
    <span class="truncate text-sm">{{ name }}</span>
  </div>
</template>
