<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
definePageMeta({ layout: 'blank' })
const { t } = useI18n()
useHead({ title: () => t('signIn.title') })
</script>
<template>
  <AccountPanel mode="login" />
</template>
