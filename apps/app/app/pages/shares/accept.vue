<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { CircleAlert } from '@lucide/vue'
import type { Schemas } from '@calbridge/api-client'

const { t } = useI18n()
const session = useSessionStore()
const localePath = useLocalePath()

const failure = useFailureText()
const { acceptShare } = useMutations()
const notify = useNotify()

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

const problem = ref<string | null>(null)
onMounted(() => {
  token.value = readFragmentToken(window.location.hash) ?? token.value
  history.replaceState(history.state, '', window.location.pathname + window.location.search)
})

async function signInFirst() {
  if (!token.value) return
  keepPendingShare(token.value)
  await navigateTo(localePath('/sign-in'))
}

// The recipient can choose a target only once the other person has set the source.
function nextStep(share: Schemas['Share']) {
  if (share.source_gone) return t('shares.gone')
  if (share.bound) return t('accept.target')
  return t('shares.waiting', { name: share.other_name || t('audit.someone') })
}

async function accept() {
  if (!token.value) return
  problem.value = null
  try {
    const accepted = token.value
    const share = await keepFocus(() => acceptShare.mutateAsync(accepted))
    await navigateTo(localePath('/calendars'))
    notify.success(`${t('accept.done')} ${nextStep(share)}`)
  } catch (error) {
    problem.value = failure(error)
  }
}
</script>

<template>
  <CustomPageFrame kind="reading">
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
          <UiButton v-else @click="signInFirst">{{ t('signIn.title') }}</UiButton>
        </div>
      </template>
    </section>
  </CustomPageFrame>
</template>
