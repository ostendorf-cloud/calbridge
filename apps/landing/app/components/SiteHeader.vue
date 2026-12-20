<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { BookOpenText } from '@lucide/vue'

// The name on the left. On the right, in this order: the documentation as a text link, the
// language control, the color mode control and the repository as an icon link. On a phone the
// right side wraps below the name, so nothing scrolls sideways.
const { t } = useI18n()
const localePath = useLocalePath()
const links = useSiteLinks()
</script>

<template>
  <header class="sticky top-0 z-40 border-b bg-background">
    <div
      class="mx-auto flex w-full max-w-6xl flex-wrap items-center justify-between gap-x-6 gap-y-1 px-4 py-2 sm:px-6"
    >
      <NuxtLink
        :to="localePath('/')"
        :aria-label="t('nav.home')"
        class="flex items-center gap-2 rounded-md font-semibold outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50"
      >
        <CalMark />
        {{ t('app.name') }}
      </NuxtLink>
      <nav :aria-label="t('nav.label')" class="ml-auto flex items-center gap-1">
        <UiButton v-if="links.docs" as-child variant="ghost" size="sm">
          <a :href="links.docs"><BookOpenText aria-hidden="true" />{{ t('nav.docs') }}</a>
        </UiButton>
        <LanguageMenu />
        <ThemeMenu />
        <UiButton v-if="links.repository" as-child variant="ghost" size="icon">
          <a :href="links.repository" :aria-label="t('nav.repository')" :title="t('nav.repository')">
            <GithubMark />
          </a>
        </UiButton>
      </nav>
    </div>
  </header>
</template>
