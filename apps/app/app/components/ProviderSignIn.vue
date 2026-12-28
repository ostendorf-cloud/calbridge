<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { CircleAlert } from '@lucide/vue'
import type { Schemas } from '@calbridge/api-client'

// One sign-in button for each provider the server has configured. The page lays the buttons out.
defineProps<{ busy?: boolean }>()
const emit = defineEmits<{ choose: [provider: Schemas['IdentityProvider']] }>()

const { t } = useI18n()
const query = useSignInProvidersQuery()
function providerName(provider: Schemas['IdentityProvider']) {
  const name = query.data.value?.name
  return provider === 'oidc' && name ? name : t(`settings.identityProvider.${provider}`)
}
const providers = computed(() => query.data.value?.items ?? [])
const status = useViewState(query, () => providers.value.length)
</script>

<template>
  <div v-if="status === 'loading'" class="w-full" role="status" :aria-label="t('states.loading')">
    <UiSkeleton class="h-9 w-48" />
  </div>
  <UiAlert v-else-if="status === 'error'" variant="destructive" role="alert">
    <CircleAlert />
    <UiAlertDescription class="flex flex-wrap items-center gap-3">
      {{ t('states.error') }}
      <UiButton variant="outline" size="sm" @click="query.refetch()">{{ t('states.retry') }}</UiButton>
    </UiAlertDescription>
  </UiAlert>
  <p v-else-if="status === 'empty'" class="text-muted-foreground">{{ t('signIn.noProviders') }}</p>
  <template v-else>
    <UiButton
      v-for="(provider, index) in providers"
      :key="provider"
      :variant="index === 0 ? 'default' : 'outline'"
      :disabled="busy"
      @click="emit('choose', provider)"
    >
      {{ t('signIn.provider', { provider: providerName(provider) }) }}
    </UiButton>
  </template>
</template>
