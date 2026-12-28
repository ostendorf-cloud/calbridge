<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { browserHead } from '@calbridge/theme/browser'

import type { NuxtError } from '#app'

// The page of an unknown address. The file server sends it with the status 404.
defineProps<{ error: NuxtError }>()
const { t, locale } = useI18n()
const localePath = useLocalePath()

useHead({ htmlAttrs: { lang: locale }, title: () => t('error.title') })

const mode = useColorMode()
const base = useRuntimeConfig().app.baseURL
useHead(() => browserHead(base, mode.unknown ? undefined : mode.value))
</script>

<template>
  <div class="min-h-dvh">
    <SkipLink />
    <SiteHeader />
    <main id="main" tabindex="-1" class="outline-none">
      <section class="mx-auto max-w-xl px-4 py-24 text-center sm:px-6">
        <h1 class="text-3xl font-semibold tracking-tight sm:text-4xl">{{ t('error.title') }}</h1>
        <p class="mt-4 text-lg text-muted-foreground">{{ t('error.text') }}</p>
        <div class="mt-8">
          <UiButton as-child>
            <NuxtLink :to="localePath('/')">{{ t('error.home') }}</NuxtLink>
          </UiButton>
        </div>
      </section>
    </main>
    <SiteFooter />
  </div>
</template>
