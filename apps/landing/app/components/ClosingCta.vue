<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { BookOpenText } from '@lucide/vue'

const { t } = useI18n()
const links = useSiteLinks()
</script>

<template>
  <section aria-labelledby="cta" class="section-edge px-4 py-20 sm:px-6 sm:py-28">
    <div class="mx-auto max-w-3xl text-center">
      <h2 id="cta" class="text-3xl font-semibold tracking-tight text-balance sm:text-4xl">
        {{ t('cta.title') }}
      </h2>
      <p class="mx-auto mt-4 max-w-xl text-lg text-muted-foreground text-pretty">{{ t('cta.text') }}</p>
      <div class="mt-10 flex flex-wrap items-center justify-center gap-3">
        <UiButton v-if="links.docs" as-child size="lg">
          <a :href="links.docs"><BookOpenText aria-hidden="true" />{{ t('hero.docs') }}</a>
        </UiButton>
        <UiButton v-if="links.repository" as-child size="lg" variant="outline">
          <a :href="links.repository"><GithubMark />{{ t('hero.source') }}</a>
        </UiButton>
      </div>
      <p class="mt-6 text-sm text-muted-foreground">{{ t('hero.note') }}</p>
    </div>
  </section>
</template>
