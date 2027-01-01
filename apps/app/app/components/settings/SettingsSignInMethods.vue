<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { AccountState, Command } from '#ui/accounts'
const props = defineProps<{ state: AccountState; method: keyof typeof actions }>()
const { t, locale } = useI18n()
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
const labels = useAccountLabels()
const actions: Record<
  'password' | 'second-factor' | 'passkeys' | 'linked-sign-ins' | 'api-keys',
  Command['action'][]
> = {
  password: ['change_password'],
  'second-factor': ['setup_totp', 'disable_totp', 'regenerate_codes'],
  passkeys: ['register_passkey', 'remove_passkey'],
  'linked-sign-ins': ['link_oidc', 'unlink_oidc'],
  'api-keys': ['create_api_key', 'revoke'],
}
function present(command: Command) {
  const snapshot = props.state.snapshot
  if (command.action === 'remove_passkey') {
    const key = snapshot?.passkeys.find((item) => item.id === command.target)
    if (key)
      return {
        ...command,
        detail: new Intl.DateTimeFormat(locale.value, { dateStyle: 'medium', timeStyle: 'short' }).format(
          new Date(key.created_at),
        ),
      }
  }
  if (command.action === 'unlink_oidc') {
    const identity = snapshot?.methods?.identities.items.find(
      (item) => item.issuer === command.issuer && item.subject === command.subject,
    )
    return {
      ...command,
      detail: [identity?.provider?.display_name || labels.value.unknownProvider, identity?.email]
        .filter(Boolean)
        .join(' · '),
    }
  }
  return command
}
const commands = computed(() => props.state.choices.filter((c) => actions[props.method].includes(c.action)))
const methods = computed(() => props.state.snapshot?.methods)
const result = computed(() => props.state.result.secret ?? props.state.result.codes?.join('\n'))
onBeforeUnmount(() => {
  if (props.state.selected || result.value) props.state.dismiss()
})
</script>
<template>
  <div class="grid gap-4" data-ui-account-part="security">
    <template v-if="method === 'linked-sign-ins'">
      <p v-if="route.query.error" role="alert">{{ t('settings.linkError') }}</p>
      <p v-if="linked" role="status">{{ t('settings.linked') }}</p>
      <p v-for="identity in methods?.identities.items" :key="identity.issuer + identity.subject">
        {{ identity.provider?.display_name || labels.unknownProvider }} {{ identity.email }}
      </p>
    </template>
    <p v-if="method === 'passkeys' && !state.snapshot?.passkeys.length">{{ labels.emptyPasskeys }}</p>
    <p v-if="method === 'api-keys' && !state.snapshot?.keys.length">{{ labels.emptyKeys }}</p>
    <p v-if="method === 'second-factor' && methods?.totp_enabled">
      {{ labels.remaining }} {{ methods.recovery_codes_remaining }}
    </p>
    <p role="status">{{ state.selected ? '' : state.message }}</p>
    <CustomAccountActions
      :commands="commands"
      :labels="labels"
      :pending="state.pending"
      @choose="state.choose"
      ><template #detail="{ command }">{{ present(command).detail }}</template></CustomAccountActions
    >
    <UiDialog
      :open="
        !!(
          result ||
          (state.selected && !(state.pending && state.selected.action === 'link_oidc' && !state.verified))
        )
      "
      @update:open="!$event && state.dismiss()"
    >
      <CustomDialogContent class="max-h-[90dvh] overflow-y-auto" :close-label="labels.dismiss">
        <CustomAccountForm
          v-if="state.selected"
          :key="state.selected.action"
          :command="present(state.selected)"
          :state="state"
          :labels="labels"
          @submit="state.submit"
        />
        <template v-else-if="result">
          <UiDialogTitle>{{ state.result.secret ? labels.secret : labels.codes }}</UiDialogTitle>
          <UiDialogDescription class="break-all whitespace-pre-wrap">{{ result }}</UiDialogDescription>
          <UiDialogClose as-child
            ><UiButton>{{ labels.dismiss }}</UiButton></UiDialogClose
          >
        </template>
      </CustomDialogContent>
    </UiDialog>
  </div>
</template>
