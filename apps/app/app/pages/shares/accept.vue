<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { CircleAlert } from '@lucide/vue'

const { t } = useI18n()
const session = useSessionStore()
const localePath = useLocalePath()
const signIn = useProviderSignIn()
const failure = useFailureText()
const { acceptShare } = useMutations()

// The page is part of the shell for a person who is signed in, and stands alone otherwise.
setPageLayout(session.user ? 'default' : 'blank')

useHead({ title: () => t('accept.title') })

const introKey = computed(() =>
  session.user ? messageKey('accept.textSignedIn') : messageKey('accept.textSignedOut'),
)

// The token comes in the fragment of the address. The page takes it out of the address and keeps
// it in memory only. Changing the layout above mounts the page a second time, when the address
// has no fragment any more, so the token lives in state that outlasts one mount.
const token = useState<string | null>('share-token', () => null)
const busy = ref(false)
const problem = ref<string | null>(null)
onMounted(() => {
  token.value = readFragmentToken(window.location.hash) ?? token.value
  history.replaceState(history.state, '', window.location.pathname + window.location.search)
})

async function signInFirst(provider: 'google' | 'apple') {
  if (!token.value) return
  busy.value = true
  problem.value = null
  try {
    // The API ends the sign-in on the start page. The token waits in this tab until then.
    keepPendingShare(token.value)
    await signIn(provider)
  } catch (error) {
    problem.value = failure(error)
    busy.value = false
  }
}

async function accept() {
  if (!token.value) return
  problem.value = null
  try {
    await acceptShare.mutateAsync(token.value)
    await navigateTo(localePath('/calendars'))
  } catch (error) {
    problem.value = failure(error)
  }
}
</script>

<template>
  <section class="flex flex-col gap-6">
    <h1 tabindex="-1" class="text-xl font-semibold outline-none">{{ t('accept.title') }}</h1>
    <UiAlert v-if="!token" variant="destructive" role="alert">
      <CircleAlert />
      <UiAlertDescription>{{ t('errors.code.share_token_invalid') }}</UiAlertDescription>
    </UiAlert>
    <template v-else>
      <p class="text-muted-foreground">{{ t(introKey) }}</p>
      <UiAlert v-if="problem" variant="destructive" role="alert">
        <CircleAlert />
        <UiAlertDescription>{{ problem }}</UiAlertDescription>
      </UiAlert>
      <div class="flex flex-wrap gap-3">
        <UiButton v-if="session.user" :disabled="acceptShare.isLoading.value" @click="accept">
          {{ t('accept.button') }}
        </UiButton>
        <template v-else>
          <UiButton :disabled="busy" @click="signInFirst('google')">{{ t('signIn.button') }}</UiButton>
          <UiButton variant="outline" :disabled="busy" @click="signInFirst('apple')">{{
            t('signIn.appleButton')
          }}</UiButton>
        </template>
      </div>
    </template>
  </section>
</template>
