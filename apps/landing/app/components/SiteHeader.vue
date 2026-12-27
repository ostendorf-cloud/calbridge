<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { BookOpenText } from '@lucide/vue'

// The header of the UI library with the name on the left, the documentation next to it, and the
// language control, the color mode control and the repository on the right. The library stores the
// chosen language.
const { t, locale, locales, setLocale } = useI18n()
const localePath = useLocalePath()
const links = useSiteLinks()

const languages = computed(() =>
  locales.value.map((item) => ({ code: item.code, name: item.name ?? item.code })),
)
const choice = computed({
  get: () => locale.value as string,
  set: (code: string) => void setLocale(code as typeof locale.value),
})
const languageLabel = computed(() =>
  t('preferences.languageCurrent', {
    name: languages.value.find((item) => item.code === locale.value)?.name ?? locale.value,
  }),
)

// Lists, not v-if: see oneOrNone.
const docs = computed(() => oneOrNone(links.value.docs))
const repository = computed(() => oneOrNone(links.value.repository))
</script>

<template>
  <CustomSiteHeader
    v-model="choice"
    :home-to="localePath('/')"
    :home-label="t('nav.home')"
    :nav-label="t('nav.label')"
    :locales="languages"
    :language-label="languageLabel"
    :theme-label="t('preferences.theme')"
    :light-label="t('theme.light')"
    :dark-label="t('theme.dark')"
    :system-label="t('theme.system')"
  >
    <template #logo>
      <span class="flex items-center gap-2">
        <CalMark />
        {{ t('app.name') }}
      </span>
    </template>
    <!-- Each of the two slots holds an element that is always there. Vue treats a slot with nothing
         but an empty list as empty and renders no list, while the prerendered page has one. The
         wrapper has no box of its own. -->
    <div class="contents">
      <!-- On a phone the link wraps below the name, like the pages of the shared header. -->
      <nav
        v-for="href in docs"
        :key="href"
        :data-ss-any="href"
        :aria-label="t('nav.label')"
        class="order-last basis-full text-sm sm:order-none sm:basis-auto"
      >
        <a
          :href="href"
          class="inline-flex items-center gap-1.5 rounded-sm text-muted-foreground underline-offset-4 outline-none hover:text-foreground hover:underline focus-visible:ring-[3px] focus-visible:ring-ring/50"
        >
          <BookOpenText class="size-4" aria-hidden="true" />{{ t('nav.docs') }}
        </a>
      </nav>
    </div>
    <template #controls>
      <div class="contents">
        <UiButton v-for="href in repository" :key="href" as-child variant="ghost" size="icon">
          <a :href="href" :aria-label="t('nav.repository')" :title="t('nav.repository')">
            <GithubMark />
          </a>
        </UiButton>
      </div>
    </template>
  </CustomSiteHeader>
</template>
