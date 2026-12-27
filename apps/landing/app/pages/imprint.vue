<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { operatorPlaceholders } from '#ui/operator'

// The frame and the text are the shared ones. The operator comes from the running image: without
// it the page shows its title and one sentence.
const { t, locale } = useI18n()
const switchLocalePath = useSwitchLocalePath()
useLegalHead(
  '/imprint',
  () => t('imprint.title'),
  () => t('imprint.description'),
)
</script>

<template>
  <CustomLegalPage
    :title="t('imprint.title')"
    :locale="locale"
    :operator="operatorPlaceholders"
    :missing-label="t('legal.missing')"
    :german-to="switchLocalePath('de-DE')"
  >
    <CustomLegalOperator kind="imprint" :locale="locale" :operator="operatorPlaceholders" />
  </CustomLegalPage>
</template>
