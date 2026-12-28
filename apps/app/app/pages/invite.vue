<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { CircleAlert } from '@lucide/vue'
import type { Schemas } from '@calbridge/api-client'

definePageMeta({ layout: 'blank' })

const { t } = useI18n()
const signIn = useProviderSignIn()
const failure = useFailureText()
const providers = useSignInProvidersQuery()
const offersApple = computed(() => providers.data.value?.items.includes('apple') ?? false)

useHead({ title: () => t('invite.title') })

// The token comes in the fragment of the address, so no server log sees it. The page takes it
// out of the address and keeps it in memory only.
const token = ref<string | null>(null)
const busy = ref(false)
const problem = ref<string | null>(null)
onMounted(() => {
  token.value = readFragmentToken(window.location.hash)
  history.replaceState(history.state, '', window.location.pathname + window.location.search)
})

async function start(provider: Schemas['IdentityProvider']) {
  if (!token.value) return
  busy.value = true
  problem.value = null
  try {
    await signIn(provider, { invitationToken: token.value })
  } catch (error) {
    problem.value = failure(error)
    busy.value = false
  }
}
</script>

<template>
  <section class="flex flex-col gap-6">
    <h1 tabindex="-1" class="text-xl font-semibold outline-none">{{ t('invite.title') }}</h1>
    <template v-if="token">
      <p class="text-muted-foreground">{{ t('invite.text') }}</p>
      <UiAlert v-if="problem" variant="destructive" role="alert">
        <CircleAlert />
        <UiAlertDescription>{{ problem }}</UiAlertDescription>
      </UiAlert>
      <p v-if="offersApple" class="text-muted-foreground">{{ t('invite.appleHint') }}</p>
      <div class="flex flex-wrap gap-3">
        <ProviderSignIn :busy="busy" @choose="start" />
      </div>
    </template>
    <UiAlert v-else variant="destructive" role="alert">
      <CircleAlert />
      <UiAlertDescription>{{ t('signInError.invitation_invalid') }}</UiAlertDescription>
    </UiAlert>
  </section>
</template>
