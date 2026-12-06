<!--
Copyright 2026 Simon Ostendorf
SPDX-License-Identifier: Elastic-2.0
-->

<script setup lang="ts">
// The legal pages live on the public site, never on this host. The footer
// links them there on every page. Without a configured public site there is
// nothing to link to, so the footer renders without legal links.
import { GovueFooter, GovueSkipLink, type LegalPage } from '@ostendorf-cloud/govue'
import { useI18n } from 'vue-i18n'

import { publicSiteUrl } from './publicSiteUrl'

const { t } = useI18n()

const siteUrl = publicSiteUrl()
// Imprint, privacy and terms. govue lists an agreement page too, which the
// public site does not serve.
const legalPages: readonly LegalPage[] = siteUrl ? ['imprint', 'privacy', 'terms'] : []
</script>

<template>
  <GovueSkipLink>{{ t('common.skipToContent') }}</GovueSkipLink>
  <RouterView />
  <GovueFooter :legal="legalPages" :legal-origin="siteUrl" />
</template>
