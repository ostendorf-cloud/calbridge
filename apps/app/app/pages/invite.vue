<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { CircleAlert } from '@lucide/vue'

definePageMeta({ layout: 'blank' })

const { t } = useI18n()
const signIn = useProviderSignIn()
const failure = useFailureText()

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

async function start(provider: 'google' | 'apple') {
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
      <div class="flex flex-wrap gap-3">
        <UiButton :disabled="busy" @click="start('google')">{{ t('signIn.button') }}</UiButton>
        <UiButton variant="outline" :disabled="busy" @click="start('apple')">{{
          t('signIn.appleButton')
        }}</UiButton>
      </div>
    </template>
    <UiAlert v-else variant="destructive" role="alert">
      <CircleAlert />
      <UiAlertDescription>{{ t('signInError.invitation_invalid') }}</UiAlertDescription>
    </UiAlert>
  </section>
</template>
