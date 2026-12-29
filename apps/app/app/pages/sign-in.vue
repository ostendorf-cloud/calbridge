<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
definePageMeta({ layout: 'blank' })
const { t } = useI18n()
useHead({ title: () => t('signIn.title') })
</script>
<template>
  <div class="grid gap-6">
    <h1 tabindex="-1" class="text-xl font-semibold">{{ t('signIn.title') }}</h1>
    <AccountPanel mode="login" />
  </div>
</template>
