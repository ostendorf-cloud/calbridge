<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { BookOpenText } from '@lucide/vue'

const { t } = useI18n()
const links = useSiteLinks()
</script>

<template>
  <section class="hero px-4 pt-14 pb-16 sm:px-6 sm:pt-20 sm:pb-24">
    <HeroBackdrop />
    <div class="mx-auto max-w-3xl text-center">
      <p
        class="mx-auto inline-flex items-center gap-2 rounded-full border bg-background/70 px-3 py-1 text-xs font-medium text-primary"
      >
        <span class="size-1.5 rounded-full bg-primary" aria-hidden="true" />
        {{ t('hero.eyebrow') }}
      </p>
      <h1 class="mt-6 text-4xl font-semibold tracking-tighter text-balance sm:text-5xl lg:text-6xl">
        {{ t('hero.title') }}
      </h1>
      <p class="mx-auto mt-6 max-w-2xl text-lg text-muted-foreground text-pretty sm:text-xl">
        {{ t('hero.lead') }}
      </p>
      <div class="mt-8 flex flex-wrap items-center justify-center gap-3">
        <UiButton v-if="links.docs" as-child size="lg">
          <a :href="links.docs"><BookOpenText aria-hidden="true" />{{ t('hero.docs') }}</a>
        </UiButton>
        <UiButton v-if="links.repository" as-child size="lg" variant="outline" class="bg-background/70">
          <a :href="links.repository"><GithubMark />{{ t('hero.source') }}</a>
        </UiButton>
      </div>
      <p class="mt-8 text-sm text-muted-foreground">{{ t('hero.note') }}</p>
    </div>
    <div class="mx-auto mt-12 max-w-5xl sm:mt-16">
      <HeroScreenshot />
    </div>
  </section>
</template>
