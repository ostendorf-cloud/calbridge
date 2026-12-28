<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { CircleAlert, LogOut, Plus } from '@lucide/vue'
import { identityProviders, type Schemas } from '@calbridge/api-client'

const { t } = useI18n()
const session = useSessionStore()
const localePath = useLocalePath()
const notify = useNotify()
const failureText = useFailureText()
const { updateAccount } = useMutations()
const { languages, language, mode } = useAppearance()
const identities = useIdentitiesQuery()
const audit = useAuditEntriesQuery()
const { formatDate } = useFormat()
const route = useRoute()
const router = useRouter()
const { $settings } = useNuxtApp()
const providersQuery = useSignInProvidersQuery()
function providerName(provider: Schemas['IdentityProvider']) {
  const name = providersQuery.data.value?.name
  return provider === 'oidc' && name ? name : t(`settings.identityProvider.${provider}`)
}
const providers = computed(() => providersQuery.data.value?.items ?? [])
const providersStatus = useViewState(providersQuery, () => providers.value.length)

// The API ends a link of an identity here, with `?error=<code>` or `?linked=<provider>`.
const linkError = computed(() => {
  const value = route.query.error
  const first = Array.isArray(value) ? value[0] : value
  return typeof first === 'string' && first !== '' ? first : null
})

useHead({ title: () => t('settings.title') })

// A link that worked is said once. The query leaves the address, so a reload does not repeat it.
onMounted(() => {
  const { linked, ...rest } = route.query
  const provider = identityProviders.find((p) => p === linked)
  if (!provider) return
  const showConfirmation = () => {
    notify.success(t('settings.linked', { provider: providerName(provider) }))
    void router.replace({ query: rest })
  }
  if (provider === 'oidc' && providersQuery.status.value === 'pending') {
    watch(providersQuery.status, showConfirmation, { once: true })
  } else {
    showConfirmation()
  }
})

const passkeys = usePasskeys()
const passkeysSupported = ref(false)
const passkeyBusy = ref(false)
onMounted(() => {
  passkeysSupported.value = passkeySupported()
})

async function addPasskey() {
  passkeyBusy.value = true
  try {
    if ((await passkeys.add()) === 'added') notify.success(t('settings.passkeyAdded'))
  } catch (error) {
    notify.error(failureText(error))
  } finally {
    passkeyBusy.value = false
  }
}

async function removePasskey(id: string) {
  try {
    await passkeys.remove(id)
    notify.success(t('settings.passkeyRemoved'))
  } catch (error) {
    notify.error(failureText(error))
  }
}

const name = ref(session.user?.display_name ?? '')
const nameError = ref<string | undefined>()

const themeOptions = computed(() => colorModes.map((value) => ({ value, label: t(`theme.${value}`) })))
const languageOptions = computed(() => languages.value.map((l) => ({ value: l.code, label: l.name })))

async function saveName() {
  nameError.value = undefined
  const trimmed = name.value.trim()
  if (trimmed === '') {
    nameError.value = 'errors.field.required'
    return
  }
  if ([...trimmed].length > 100) {
    nameError.value = 'errors.field.too_long'
    return
  }
  try {
    await updateAccount.mutateAsync({ display_name: trimmed })
    notify.success(t('settings.saved'))
  } catch (error) {
    notify.error(failureText(error))
  }
}

function auditText(entry: Schemas['AuditEntry']): string {
  return t(auditMessageKey(entry.action, entry.by_you), { name: entry.other_name || t('audit.someone') })
}

async function signOut() {
  try {
    await session.signOut()
    await navigateTo(localePath('/sign-in'))
  } catch (error) {
    notify.error(failureText(error))
  }
}
</script>

<template>
  <div class="mx-auto flex w-full max-w-xl flex-col gap-10">
    <h1 tabindex="-1" class="text-xl font-semibold outline-none">{{ t('settings.title') }}</h1>

    <section class="flex flex-col gap-4" aria-labelledby="profile-title">
      <h2 id="profile-title" class="font-semibold">{{ t('settings.profile') }}</h2>
      <form class="flex flex-col items-start gap-4" novalidate @submit.prevent="saveName">
        <div class="w-full">
          <TextField
            v-model="name"
            :label="t('settings.displayName')"
            :hint="t('settings.displayNameHint')"
            :maxlength="100"
            autocomplete="name"
            required
            :error="nameError"
          />
        </div>
        <UiButton type="submit" :disabled="updateAccount.isLoading.value">{{ t('settings.save') }}</UiButton>
      </form>
    </section>

    <section class="flex flex-col gap-4" aria-labelledby="appearance-title">
      <h2 id="appearance-title" class="font-semibold">{{ t('settings.appearance') }}</h2>
      <SelectField v-model="language" :label="t('preferences.language')" :options="languageOptions" />
      <SelectField v-model="mode" :label="t('preferences.theme')" :options="themeOptions" />
    </section>

    <section class="flex flex-col gap-4" aria-labelledby="methods-title">
      <h2 id="methods-title" class="font-semibold">{{ t('settings.methods') }}</h2>
      <p class="text-sm text-muted-foreground">{{ t('settings.methodsText') }}</p>
      <UiAlert v-if="linkError" variant="destructive" role="alert">
        <CircleAlert />
        <UiAlertDescription>{{ t(linkErrorKey(linkError)) }}</UiAlertDescription>
      </UiAlert>
      <div
        v-if="identities.status.value === 'pending'"
        class="flex flex-col gap-3"
        role="status"
        :aria-label="t('states.loading')"
      >
        <UiSkeleton class="h-14 w-full" />
      </div>
      <IdentityList
        v-else-if="identities.data.value"
        :items="identities.data.value.items"
        :passkeys-supported="passkeysSupported"
        :busy="passkeyBusy"
        @add="addPasskey"
        @remove="removePasskey"
      />
      <p v-else-if="identities.status.value === 'error'" role="alert" class="text-destructive">
        {{ t('states.error') }}
      </p>
      <UiAlert v-if="providersStatus === 'error'" variant="destructive" role="alert">
        <CircleAlert />
        <UiAlertDescription class="flex flex-wrap items-center gap-3">
          {{ t('states.error') }}
          <UiButton variant="outline" size="sm" @click="providersQuery.refetch()">{{
            t('states.retry')
          }}</UiButton>
        </UiAlertDescription>
      </UiAlert>
      <div v-else-if="providersStatus === 'content'" class="flex flex-wrap gap-2">
        <UiButton v-for="provider in providers" :key="provider" variant="outline" as-child>
          <a :href="identityLinkUrl($settings.api_url, provider)"
            ><Plus aria-hidden="true" />{{ t('settings.link', { provider: providerName(provider) }) }}</a
          >
        </UiButton>
      </div>
    </section>

    <section class="flex flex-col gap-4" aria-labelledby="activity-title">
      <h2 id="activity-title" class="font-semibold">{{ t('settings.activity') }}</h2>
      <p class="text-sm text-muted-foreground">{{ t('settings.activityText') }}</p>
      <div
        v-if="audit.query.status.value === 'pending'"
        class="flex flex-col gap-3"
        role="status"
        :aria-label="t('states.loading')"
      >
        <UiSkeleton class="h-14 w-full" />
      </div>
      <UiAlert v-else-if="audit.query.status.value === 'error'" variant="destructive" role="alert">
        <CircleAlert />
        <UiAlertDescription class="flex flex-wrap items-center gap-3">
          {{ t('states.error') }}
          <UiButton variant="outline" size="sm" @click="audit.query.refetch()">{{
            t('states.retry')
          }}</UiButton>
        </UiAlertDescription>
      </UiAlert>
      <p v-else-if="audit.items.value.length === 0" class="text-muted-foreground">
        {{ t('settings.activityEmpty') }}
      </p>
      <ul v-else class="divide-y rounded-md border">
        <li v-for="entry in audit.items.value" :key="entry.id" class="p-3">
          <p>{{ auditText(entry) }}</p>
          <p class="text-sm text-muted-foreground">{{ formatDate(entry.at) }}</p>
        </li>
      </ul>
      <div v-if="audit.query.hasNextPage.value">
        <UiButton
          variant="outline"
          :disabled="audit.query.asyncStatus.value === 'loading'"
          @click="audit.query.loadNextPage()"
        >
          {{ t('states.more') }}
        </UiButton>
      </div>
    </section>

    <section class="flex flex-col items-start gap-4" aria-labelledby="signout-title">
      <h2 id="signout-title" class="font-semibold">{{ t('settings.signOutTitle') }}</h2>
      <UiButton variant="outline" @click="signOut"><LogOut />{{ t('userMenu.signOut') }}</UiButton>
    </section>
  </div>
</template>
