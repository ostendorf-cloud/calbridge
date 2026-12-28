<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { AppVersion } from '#ui/app-version'

// The footer of the UI library with the name and the license of calbridge. A link without an
// address is not there.
const { t } = useI18n()
const links = useSiteLinks()
const year = new Date().getFullYear()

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
    :copyright="t('footer.copyright', { year })"
    :repository-url="links.repository ?? ''"
    :docs-url="links.docs ?? ''"
    :imprint-url="links.imprint ?? ''"
    :privacy-url="links.privacy ?? ''"
    :repository-label="t('footer.github')"
    :docs-label="t('footer.docs')"
    :imprint-label="t('footer.imprint')"
    :privacy-label="t('footer.privacy')"
    :links-label="t('footer.label')"
    :legal-label="t('footer.legalLabel')"
  >
    <span class="flex items-center gap-2 text-base font-semibold text-foreground">
      <CalMark />
      {{ t('app.name') }}
    </span>
    <p>{{ t('footer.license') }}</p>
  </CustomSiteFooter>
</template>
