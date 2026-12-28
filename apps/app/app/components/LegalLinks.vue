<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { AppVersion } from '#ui/app-version'

// The links to the imprint and to the privacy policy, which are pages of the landing page. The
// settings name their addresses. They open in a new tab.
const { t } = useI18n()
const { $settings } = useNuxtApp()

const links = computed(() =>
  [
    { href: $settings.imprint_url, label: t('legal.imprint') },
    { href: $settings.privacy_url, label: t('legal.privacy') },
  ].filter((link) => link.href),
)

const value = useRuntimeConfig().public.appVersion
const version = computed<AppVersion>(() =>
  value === 'dev'
    ? { kind: 'build', value, label: t('footer.build', { value }) }
    : {
        kind: 'release',
        value,
        label: t('footer.version', { value }),
        releaseNotesUrl: `https://github.com/ostendorf-cloud/calbridge/releases/tag/v${value}`,
      },
)
</script>

<template>
  <nav :aria-label="t('legal.label')">
    <ul class="flex flex-wrap gap-x-4 gap-y-1 text-xs text-muted-foreground">
      <li v-for="link in links" :key="link.href">
        <a
          :href="link.href"
          target="_blank"
          rel="noopener noreferrer"
          class="rounded-sm underline-offset-4 hover:underline focus-visible:ring-[3px] focus-visible:ring-ring focus-visible:outline-none"
        >
          {{ link.label }}<span class="sr-only"> {{ t('legal.newTab') }}</span>
        </a>
      </li>
      <li class="min-w-0"><CustomAppVersion :version="version" /></li>
    </ul>
  </nav>
</template>
