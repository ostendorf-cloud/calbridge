<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { Monitor, Moon, Sun } from '@lucide/vue'

// The color mode control: one icon button that shows the current setting, with an icon of its own
// for light, dark and system. The page is prerendered, so the server does not know the stored
// choice. All three icons are in the HTML, and the attribute data-theme-preference on the html
// element decides which one shows. A small script in the head (public/theme-preference.js) sets
// the attribute from the stored choice before the first paint, so there is no flash of a wrong
// icon and no hydration mismatch. The attribute follows the choice from here on.
const { t } = useI18n()
const colorMode = useColorMode()

const choice = computed({
  get: () => colorMode.preference,
  set: (value: string) => {
    colorMode.preference = value
  },
})

const mounted = ref(false)
onMounted(() => {
  mounted.value = true
})
watch(
  () => colorMode.preference,
  (value) => {
    if (import.meta.client) document.documentElement.dataset.themePreference = value
  },
  { immediate: true },
)

// The name of the control names the current choice. The server cannot know it, so the name is
// the plain one until the page is mounted.
const label = computed(() =>
  mounted.value
    ? t('preferences.themeCurrent', {
        name:
          choice.value === 'light'
            ? t('theme.light')
            : choice.value === 'dark'
              ? t('theme.dark')
              : t('theme.system'),
      })
    : t('preferences.theme'),
)
</script>

<template>
  <UiDropdownMenu>
    <UiDropdownMenuTrigger as-child>
      <UiButton variant="ghost" size="icon" :aria-label="label" :title="label">
        <Sun class="theme-icon theme-icon-light" data-theme-icon="light" aria-hidden="true" />
        <Moon class="theme-icon theme-icon-dark" data-theme-icon="dark" aria-hidden="true" />
        <Monitor class="theme-icon theme-icon-system" data-theme-icon="system" aria-hidden="true" />
      </UiButton>
    </UiDropdownMenuTrigger>
    <UiDropdownMenuContent align="end" class="min-w-40">
      <UiDropdownMenuRadioGroup v-model="choice">
        <UiDropdownMenuRadioItem value="system">
          <Monitor aria-hidden="true" />{{ t('theme.system') }}
        </UiDropdownMenuRadioItem>
        <UiDropdownMenuRadioItem value="light">
          <Sun aria-hidden="true" />{{ t('theme.light') }}
        </UiDropdownMenuRadioItem>
        <UiDropdownMenuRadioItem value="dark">
          <Moon aria-hidden="true" />{{ t('theme.dark') }}
        </UiDropdownMenuRadioItem>
      </UiDropdownMenuRadioGroup>
    </UiDropdownMenuContent>
  </UiDropdownMenu>
</template>
