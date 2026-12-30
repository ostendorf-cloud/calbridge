<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
definePageMeta({ layout: 'blank' })
const { t } = useI18n()
const valid = Boolean(useRoute().hash)
useHead({ title: () => t('invite.title') })
</script>
<template>
  <CustomPageFrame kind="reading">
    <div class="grid gap-6">
      <h1 tabindex="-1" class="text-xl font-semibold">{{ t('invite.title') }}</h1>
      <AccountPanel v-if="valid" mode="invitation" />
      <p v-else role="alert">{{ t('accounts.invitations.invalid') }}</p>
    </div>
  </CustomPageFrame>
</template>
