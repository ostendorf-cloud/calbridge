<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { Scale } from '@lucide/vue'

const { t } = useI18n()
const links = useSiteLinks()
</script>

<template>
  <section aria-labelledby="source" class="section-edge px-4 py-20 sm:px-6 sm:py-28">
    <SectionHeading
      id="source"
      :eyebrow="t('source.eyebrow')"
      :icon="Scale"
      :title="t('source.title')"
      :intro="t('source.text')"
    />
    <p class="mx-auto mt-8 max-w-2xl text-center text-muted-foreground text-pretty">
      {{ t('source.security') }}
    </p>
    <div class="mt-8 flex flex-wrap items-center justify-center gap-3">
      <UiButton v-if="links.license" as-child variant="outline">
        <a :href="links.license">{{ t('source.license') }}</a>
      </UiButton>
      <UiButton v-if="links.stored" as-child variant="outline">
        <a :href="links.stored">{{ t('source.stored') }}</a>
      </UiButton>
    </div>
  </section>
</template>
