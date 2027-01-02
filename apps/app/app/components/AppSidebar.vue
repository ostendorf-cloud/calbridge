<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { accountPath, settingsPath } from '#ui/account-page'
import { accountClient } from '#ui/accounts'
import { ArrowRightLeft, CalendarDays, Users } from '@lucide/vue'

const { t } = useI18n()
const route = useRoute()
const localePath = useLocalePath()

const { languages, language } = useAppearance()
const session = useSessionStore()
const clearQueries = useClearAccountQueries()
const notify = useNotify()

const name = computed(() => session.user?.display_name || email.value || t('accounts.account'))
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
    clearQueries()
    await navigateTo(localePath('/sign-in'))
  } catch (error) {
    notify.failure(error)
  }
}

const items = [
  { to: '/calendars', icon: CalendarDays, labelKey: 'nav.calendars' },
  { to: '/connections', icon: ArrowRightLeft, labelKey: 'nav.connections' },
  { to: '/shares', icon: Users, labelKey: 'nav.shares' },
]

function active(path: string): boolean {
  return route.path.startsWith(localePath(path))
}
</script>

<template>
  <UiSidebar collapsible="offcanvas" role="complementary" :aria-label="t('nav.sidebar')">
    <UiSidebarHeader>
      <div class="flex items-center gap-2 px-2 py-1.5">
        <BrandMark />
        <span class="text-base font-semibold">{{ t('app.name') }}</span>
      </div>
    </UiSidebarHeader>
    <UiSidebarContent
      ><CustomSidebarNavigation
        :label="t('nav.label')"
        :groups="[
          {
            id: 'main',
            entries: items.map((item) => ({
              id: item.to,
              to: localePath(item.to),
              label: t(item.labelKey),
              icon: item.icon,
              active: active(item.to),
            })),
          },
        ]"
    /></UiSidebarContent>
    <UiSidebarFooter>
      <div class="px-2 pt-1">
        <LegalLinks />
      </div>
      <CustomUserMenu
        v-if="session.user"
        v-model="language"
        :account-id="session.user.id"
        :name="name"
        :picture-url="picture"
        :locales="languages"
        :account-navigation="{
          accountTo: localePath(accountPath),
          settingsTo: localePath(settingsPath),
          label: t('personal.title'),
          accountDescription: t('personal.description'),
          settingsDescription: t('settings.activity'),
        }"
        :labels="{
          menu: t('userMenu.label'),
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
    </UiSidebarFooter>
    <CustomSidebarRail :label="t('nav.toggle')" />
  </UiSidebar>
</template>
