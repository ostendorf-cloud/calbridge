<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
definePageMeta({ layout: 'blank' })
const { t } = useI18n()
useHead({ title: () => t('invite.title') })
</script>
<template>
  <div class="grid gap-6">
    <h1 tabindex="-1" class="text-xl font-semibold">{{ t('invite.title') }}</h1>
    <AccountPanel mode="invitation" />
  </div>
</template>
