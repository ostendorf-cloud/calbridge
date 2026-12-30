<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
definePageMeta({
  path: '/account/return',
  alias: '/sign-in/return',
  name: 'provider-return',
  i18n: false,
  layout: 'blank',
})
const { t } = useI18n()
useHead({ title: () => t('signIn.title') })
</script>
<template>
  <AccountPanel mode="return" />
</template>
