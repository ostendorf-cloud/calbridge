<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { buildHead } from '../../shared/seo'
import { ogHeight, ogPath, ogWidth } from '../../shared/og'

// The page is thin: it sets the head and lists the sections.
const { t, locale } = useI18n()
const settings = useSiteSettings()

useHead(() =>
  buildHead({
    settings,
    locale: locale.value,
    title: t('meta.title'),
    description: t('meta.description'),
    image: {
      // The site address holds the base path already.
      url: `${settings.siteUrl}${ogPath(locale.value)}`,
      width: ogWidth,
      height: ogHeight,
      alt: t('hero.pictureAlt'),
    },
  }),
)
</script>

<template>
  <div>
    <HeroSection />
    <FeaturesSection />
    <HowSection />
    <SourceSection />
    <ClosingCta />
  </div>
</template>
