<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { useAccounts, type MailLink } from '#ui/accounts'

// A link that confirms an email address or resets a password, opened by a signed-in person. It shows
// only the action of the link, and then the way on.
const props = defineProps<{ link: MailLink }>()
const { t, locale } = useI18n()
const localePath = useLocalePath()
const session = useSessionStore()
const clearQueries = useClearAccountQueries()
const accountLabels = useAccountLabels()
const labels = computed(() => ({
  ...accountLabels.value,
  // With an open invitation the form names the address of the session. The link can be for another one.
  invitations: undefined,
  problems: { ...accountLabels.value.problems, invalid: t('accounts.access.invalidMail') },
}))
const state = useAccounts(
  accountConfig(),
  () => labels.value,
  () => ({ apiKeys: false, deletion: false }),
  props.link,
  undefined,
  () => locale.value,
)

// The action opens by itself once. It is over when it is closed again and no request runs.
const opened = ref(false)
watch(
  () => (state.pending ? undefined : state.choices.find((choice) => choice.action === props.link.action)),
  (command) => {
    if (!command || opened.value) return
    opened.value = true
    state.choose(command)
  },
)
const over = computed(() => opened.value && !state.selected && !state.pending)
// The server can switch off password resets. The link then has no action to offer.
const unusable = computed(() => !opened.value && !state.pending && !!state.snapshot)
const message = computed(() => {
  if (unusable.value) return t('accounts.access.invalidMail')
  // Cancel closes the action without a message, so only a message of the library stands for success.
  if (!over.value || state.failed || !state.message) return state.message
  return props.link.action === 'reset' ? t('mailLink.reset') : t('mailLink.confirmed')
})

// A reset ends every session of its account. The link can also belong to another account.
const next = computed(() =>
  state.snapshot?.account
    ? { to: localePath('/calendars'), label: t('errors.page.home') }
    : { to: localePath('/sign-in'), label: t('signIn.title') },
)
const status = useTemplateRef<HTMLElement>('status')
watch(
  over,
  async (value) => {
    if (!value) return
    session.clear()
    if (!state.snapshot?.account) clearQueries()
    if (state.message) status.value?.focus()
    else await navigateTo(next.value.to)
  },
  { flush: 'post' },
)
</script>

<template>
  <CustomAccountForm
    v-if="state.selected"
    inline
    :command="state.selected"
    :labels="labels"
    :state="state"
    @submit="state.submit"
  />
  <div v-else class="grid gap-6">
    <p ref="status" role="status" tabindex="-1" class="outline-none">{{ message }}</p>
    <div v-if="!state.pending" class="flex flex-wrap gap-3">
      <UiButton v-if="!opened && !unusable" @click="state.reload">{{ t('states.retry') }}</UiButton>
      <UiButton v-else as-child>
        <NuxtLink :to="next.to">{{ next.label }}</NuxtLink>
      </UiButton>
    </div>
  </div>
</template>
