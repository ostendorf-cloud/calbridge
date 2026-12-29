<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// What a person has to know before a link to Google takes them away from the app: the calendar
// permissions come on the second page. Each link to Google names this text with aria-describedby.
const { t } = useI18n()
</script>

<template>
  <div class="flex flex-col gap-1 text-sm">
    <p>{{ t('grants.googleHint.steps') }}</p>
    <p>{{ t('grants.googleHint.warning') }}</p>
  </div>
</template>
