<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { accountClient } from '#ui/accounts'
import { CalendarDays, Waypoints } from '@lucide/vue'

const { t } = useI18n()
const route = useRoute()
const localePath = useLocalePath()

const { languages, language } = useAppearance()
const session = useSessionStore()
const clearQueries = useClearAccountQueries()
const notify = useNotify()

const name = computed(() => session.user?.display_name || email.value || t('accounts.account'))
// The avatar and name are adjacent spans. Separate their text with a space so the
// accessible label includes the initials and the name exactly once.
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
    clearQueries()
    await navigateTo(localePath('/sign-in'))
  } catch (error) {
    notify.failure(error)
  }
}

const items = [
  { to: '/calendars', icon: CalendarDays, labelKey: 'nav.calendars' },
  { to: '/connections', icon: Waypoints, labelKey: 'nav.connections' },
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
    <UiSidebarContent>
      <UiSidebarGroup>
        <UiSidebarGroupContent>
          <nav :aria-label="t('nav.label')">
            <UiSidebarMenu>
              <UiSidebarMenuItem v-for="item in items" :key="item.to">
                <UiSidebarMenuButton as-child :is-active="active(item.to)">
                  <NuxtLink :to="localePath(item.to)">
                    <component :is="item.icon" />
                    <span>{{ t(item.labelKey) }}</span>
                  </NuxtLink>
                </UiSidebarMenuButton>
              </UiSidebarMenuItem>
            </UiSidebarMenu>
          </nav>
        </UiSidebarGroupContent>
      </UiSidebarGroup>
    </UiSidebarContent>
    <UiSidebarFooter>
      <div class="px-2 pt-1">
        <LegalLinks />
      </div>
      <CustomUserMenu
        v-if="session.user"
        v-model="language"
        :account-id="session.user.id"
        :name="' ' + name"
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
    </UiSidebarFooter>
    <CustomSidebarRail :label="t('nav.toggle')" />
  </UiSidebar>
</template>
