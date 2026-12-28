<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { AppVersion } from '#ui/app-version'

const { t } = useI18n()
const duxt = useDuxtConfig()
const localeLink = useDuxtLink()
const consent = useDuxtConsent()
const sidebarFoot = inject(duxtSidebarFootKey, undefined)

const value = useRuntimeConfig().public.appVersion
const version = computed<AppVersion>(() =>
  value === 'dev'
    ? { kind: 'build', value, label: t('footer.build', { value }) }
    : {
        kind: 'release',
        value,
        label: t('footer.version', { value }),
        releaseNotesUrl: `https://github.com/ostendorf-cloud/calbridge/releases/tag/v${value}`,
      },
)
</script>

<template>
  <CustomSiteFooter
    :version="version"
    class="mt-16"
    container-class="max-w-(--duxt-container-width)"
    :copyright="duxt.footer?.copyright ?? ''"
    :imprint-url="duxt.legal?.imprint"
    :privacy-url="duxt.legal?.privacyPolicy"
    :imprint-label="t('duxt.footer.legal.imprint')"
    :privacy-label="t('duxt.footer.legal.privacyPolicy')"
    :legal-label="t('footer.legal')"
    :links-label="t('footer.links')"
    :repository-label="t('footer.repository')"
    :docs-label="t('footer.docs')"
  >
    <NuxtLink :to="localeLink('/')" :aria-label="duxt.logo?.alt || duxt.title">
      <DuxtBrand size="sm" />
    </NuxtLink>
    <a
      v-if="duxt.poweredBy !== false && duxt.layerVersion"
      :class="{ 'lg:hidden': sidebarFoot }"
      :href="duxt.layerHomepage ?? duxt.layerRepository"
      target="_blank"
      rel="noopener"
    >
      {{ t('duxt.footer.poweredBy') }} duxt&nbsp;v{{ duxt.layerVersion }}
    </a>
    <button
      v-if="consent.connected.value"
      type="button"
      class="self-start cursor-pointer"
      @click="consent.open()"
    >
      {{ t('duxt.footer.consent') }}
    </button>
  </CustomSiteFooter>
</template>
