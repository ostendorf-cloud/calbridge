<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
definePageMeta({ path: '/account-mail', name: 'account-mail', i18n: false, layout: 'blank' })
const { t, setLocale } = useI18n()
const { query } = useRoute()
if (query.action === 'mailLogin') await setLocale(mailLoginLocale(query.locale))
useHead({ title: () => t('signIn.title') })
</script>
<template>
  <CustomPageFrame kind="reading">
    <div class="grid gap-6">
      <h1 v-if="$route.query.action !== 'deletion'" tabindex="-1" class="text-xl font-semibold">
        {{ t('signIn.title') }}
      </h1>
      <AccountPanel mode="mail" />
    </div>
  </CustomPageFrame>
</template>
