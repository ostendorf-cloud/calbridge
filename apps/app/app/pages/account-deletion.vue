<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
definePageMeta({ layout: 'blank' })
const { t } = useI18n()
useHead({ title: () => t('accounts.deletion') })
</script>
<template>
  <CustomPageFrame kind="reading"><AccountPanel mode="deletion" /></CustomPageFrame>
</template>
