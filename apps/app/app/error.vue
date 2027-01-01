<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { browserHead } from '@calbridge/theme/browser'

import type { NuxtError } from '#app'

// Shown when the app cannot start: no valid /config.json, or an API that cannot be reached.
// A view that cannot reach the API offers only "Try again". A page that does not exist offers only the start.
// The other errors offer both.
const props = defineProps<{ error: NuxtError }>()
const { t } = useI18n()
const localePath = useLocalePath()

type Kind = 'settings' | 'unreachable' | 'notFound' | 'page'
const kind = computed<Kind>(() => {
  if (props.error.statusMessage === 'settings') return 'settings'
  if (props.error.statusMessage === 'unreachable') return 'unreachable'
  if (props.error.statusCode === 404) return 'notFound'
  return 'page'
})

// The keys are declared with messageKey, so that the i18n check can see them.
const titles: Record<Kind, string> = {
  settings: messageKey('errors.settings.title'),
  unreachable: messageKey('errors.unreachable.title'),
  notFound: messageKey('errors.notFound.title'),
  page: messageKey('errors.page.title'),
}
const texts: Record<Kind, string> = {
  settings: messageKey('errors.settings.text'),
  unreachable: messageKey('errors.unreachable.text'),
  notFound: messageKey('errors.notFound.text'),
  page: messageKey('errors.page.text'),
}

useHead({ title: () => t(titles[kind.value]) })

const mode = useColorMode()
const base = useRuntimeConfig().app.baseURL
useHead(() => browserHead(base, mode.unknown ? undefined : mode.value, true))
</script>

<template>
  <HeaderControls />
  <main id="main" tabindex="-1" class="flex min-w-0 min-h-dvh flex-col justify-center p-4">
    <CustomPageFrame kind="reading"
      ><div class="grid gap-4">
        <h1 tabindex="-1" class="text-xl font-semibold">{{ t(titles[kind]) }}</h1>
        <p class="text-muted-foreground">{{ t(texts[kind]) }}</p>
        <div class="flex flex-wrap gap-3">
          <UiButton v-if="kind !== 'notFound'" @click="reloadNuxtApp()">{{ t('states.retry') }}</UiButton>
          <UiButton
            v-if="kind === 'page' || kind === 'notFound'"
            as-child
            :variant="kind === 'notFound' ? 'default' : 'outline'"
          >
            <a :href="localePath('/calendars')">{{ t('errors.page.home') }}</a>
          </UiButton>
        </div>
      </div></CustomPageFrame
    >
  </main>
</template>
