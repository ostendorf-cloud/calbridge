<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { heroScreenName, heroScreenSize, heroDirectory, type HeroMode } from '../../shared/hero-screens'

// A screenshot of the connections view in a window frame. Each color mode has its own picture. The
// pictures switch with the class dark of the page, so the theme menu works as well as the system
// mode. The size attributes reserve the box of each picture before it loads. The hidden picture is
// lazy and is not fetched.
const { t, locale } = useI18n()
const base = useRuntimeConfig().app.baseURL
const modes: { mode: HeroMode; class: string }[] = [
  { mode: 'light', class: 'hero-shot-light' },
  { mode: 'dark', class: 'hero-shot-dark' },
]
const wide = heroScreenSize(1440)
const narrow = heroScreenSize(360)
const src = (mode: HeroMode, width: 1440 | 360) =>
  `${base}${heroDirectory}/${heroScreenName(locale.value, mode, width)}`
</script>

<template>
  <figure class="overflow-hidden rounded-xl border bg-card shadow-xl">
    <div class="flex items-center gap-1.5 border-b px-4 py-3" aria-hidden="true">
      <span class="size-2.5 rounded-full bg-muted-foreground/30" />
      <span class="size-2.5 rounded-full bg-muted-foreground/30" />
      <span class="size-2.5 rounded-full bg-muted-foreground/30" />
    </div>
    <picture v-for="item in modes" :key="item.mode" :class="item.class">
      <source
        media="(max-width: 639px)"
        :srcset="src(item.mode, 360)"
        :width="narrow.width"
        :height="narrow.height"
      />
      <img
        :src="src(item.mode, 1440)"
        :width="wide.width"
        :height="wide.height"
        :alt="t('hero.screenshot')"
        loading="lazy"
        decoding="async"
        class="hero-shot-image block h-auto w-full"
      />
    </picture>
  </figure>
</template>
