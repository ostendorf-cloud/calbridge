<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// Language and color mode of a page without a sidebar, small at the top right.
const { t } = useI18n()
const { languages, language, languageName } = useAppearance()
</script>

<template>
  <div class="fixed top-3 right-3 z-40 sm:top-4 sm:right-4">
    <CustomHeaderControls
      v-model="language"
      :locales="languages"
      :language-label="t('preferences.languageNow', { name: languageName })"
      :theme-label="t('preferences.theme')"
      :light-label="t('theme.light')"
      :dark-label="t('theme.dark')"
      :system-label="t('theme.system')"
    />
  </div>
</template>
