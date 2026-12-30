<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { AccountState } from '#ui/accounts'
defineProps<{ state: AccountState }>()
const { t } = useI18n()
const route = useRoute()
const router = useRouter()
const linked = ref(false)
watch(
  () => route.query.linked,
  (value) => {
    if (!value) return
    linked.value = true
    const query = { ...route.query }
    delete query.linked
    void router.replace({ query, hash: route.hash })
  },
  { immediate: true },
)
</script>
<template>
  <p v-if="route.query.error" role="alert">{{ t('settings.linkError') }}</p>
  <p v-if="linked" role="status">{{ t('settings.linked') }}</p>
  <AccountPanel mode="settings" :state="state" />
</template>
