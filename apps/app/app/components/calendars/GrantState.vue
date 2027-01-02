<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { Schemas } from '@calbridge/api-client'

// Whether the account is read. A rejected sign-in has its own words, except at iCloud, where the
// password is replaced.
const props = defineProps<{ grant: Schemas['Grant'] }>()
const { t } = useI18n()
const label = computed(() => {
  const { status, status_reason, provider } = props.grant
  if (status === 'needs_attention' && status_reason === 'reauthorize' && provider !== 'icloud')
    return t('grants.signInAgain')
  return t(`grants.status.${status}`)
})
</script>

<template>
  <StateMark :kind="grant.status === 'ok' ? 'good' : 'fault'" :label="label" />
</template>
