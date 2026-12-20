<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { ArrowRight, CalendarSync, Eye, EyeOff, Layers, Timer, Trash2 } from '@lucide/vue'

// The six things calbridge does. The keys are written out, so the check for unused keys sees them.
const { t } = useI18n()
const features = [
  { icon: CalendarSync, title: 'features.providers.title', text: 'features.providers.text' },
  { icon: ArrowRight, title: 'features.direction.title', text: 'features.direction.text' },
  { icon: Eye, title: 'features.levels.title', text: 'features.levels.text' },
  { icon: EyeOff, title: 'features.content.title', text: 'features.content.text' },
  { icon: Trash2, title: 'features.copies.title', text: 'features.copies.text' },
  { icon: Timer, title: 'features.vanished.title', text: 'features.vanished.text' },
]
</script>

<template>
  <section aria-labelledby="features" class="section-edge px-4 py-20 sm:px-6 sm:py-28">
    <SectionHeading
      id="features"
      :eyebrow="t('features.eyebrow')"
      :icon="Layers"
      :title="t('features.title')"
      :intro="t('features.intro')"
    />
    <ul class="mx-auto mt-14 grid max-w-6xl gap-6 sm:grid-cols-2 lg:grid-cols-3">
      <li v-for="feature in features" :key="feature.title">
        <UiCard class="h-full gap-4 shadow-none">
          <UiCardHeader class="gap-4">
            <span class="flex size-10 items-center justify-center rounded-md bg-muted text-primary">
              <component :is="feature.icon" class="size-5" aria-hidden="true" />
            </span>
            <UiCardTitle class="text-lg leading-snug">{{ t(feature.title) }}</UiCardTitle>
          </UiCardHeader>
          <UiCardContent class="text-muted-foreground">{{ t(feature.text) }}</UiCardContent>
        </UiCard>
      </li>
    </ul>
  </section>
</template>
