<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { NuxtError } from '#app'

// Shown when the app cannot start: no valid /config.json, or an API that cannot be reached.
// A view that cannot reach the API offers only "Try again". The other errors offer the start too.
const props = defineProps<{ error: NuxtError }>()
const { t } = useI18n()
const localePath = useLocalePath()

type Kind = 'settings' | 'unreachable' | 'page'
const kind = computed<Kind>(() => {
  if (props.error.statusMessage === 'settings') return 'settings'
  if (props.error.statusMessage === 'unreachable') return 'unreachable'
  return 'page'
})

// The keys are declared with messageKey, so that the i18n check can see them.
const titles: Record<Kind, string> = {
  settings: messageKey('errors.settings.title'),
  unreachable: messageKey('errors.unreachable.title'),
  page: messageKey('errors.page.title'),
}
const texts: Record<Kind, string> = {
  settings: messageKey('errors.settings.text'),
  unreachable: messageKey('errors.unreachable.text'),
  page: messageKey('errors.page.text'),
}
</script>

<template>
  <div class="fixed top-3 right-3 z-50 flex items-center gap-1 sm:top-4 sm:right-4">
    <LocaleMenu />
    <ColorModeButton />
  </div>
  <main id="main" class="mx-auto flex min-h-dvh max-w-md flex-col justify-center gap-4 p-4">
    <h1 class="text-xl font-semibold">{{ t(titles[kind]) }}</h1>
    <p class="text-muted-foreground">{{ t(texts[kind]) }}</p>
    <div class="flex flex-wrap gap-3">
      <UiButton @click="reloadNuxtApp()">{{ t('states.retry') }}</UiButton>
      <UiButton v-if="kind === 'page'" as-child variant="outline">
        <a :href="localePath('/calendars')">{{ t('errors.page.home') }}</a>
      </UiButton>
    </div>
  </main>
</template>
