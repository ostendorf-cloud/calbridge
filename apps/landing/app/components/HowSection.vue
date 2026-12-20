<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { ListOrdered } from '@lucide/vue'

// The four steps, numbered. The keys are written out, so the check for unused keys sees them.
const { t } = useI18n()
const steps = [
  { title: 'how.connect.title', text: 'how.connect.text' },
  { title: 'how.draw.title', text: 'how.draw.text' },
  { title: 'how.level.title', text: 'how.level.text' },
  { title: 'how.sync.title', text: 'how.sync.text' },
]
</script>

<template>
  <section aria-labelledby="how" class="section-edge px-4 py-20 sm:px-6 sm:py-28">
    <SectionHeading id="how" :eyebrow="t('how.eyebrow')" :icon="ListOrdered" :title="t('how.title')" />
    <ol class="mx-auto mt-14 grid max-w-6xl gap-6 sm:grid-cols-2 lg:grid-cols-4">
      <li v-for="(step, index) in steps" :key="step.title" class="flex flex-col gap-3">
        <span
          class="flex size-9 items-center justify-center rounded-full bg-primary text-sm font-semibold text-primary-foreground tabular-nums"
          aria-hidden="true"
          >{{ index + 1 }}</span
        >
        <h3 class="text-lg leading-snug font-semibold">{{ t(step.title) }}</h3>
        <p class="text-muted-foreground">{{ t(step.text) }}</p>
      </li>
    </ol>
  </section>
</template>
