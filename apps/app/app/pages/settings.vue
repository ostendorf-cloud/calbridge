<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { CircleAlert, LogOut } from '@lucide/vue'

const { t } = useI18n()
const session = useSessionStore()
const localePath = useLocalePath()
const notify = useNotify()
const failureText = useFailureText()
const { updateAccount } = useMutations()
const { languages, language, mode } = useAppearance()
const identities = useIdentitiesQuery()
const { formatDate } = useFormat()
const route = useRoute()

// The API ends a link of an identity here, with `?error=<code>` or `?linked=<provider>`.
const linkError = computed(() => {
  const value = route.query.error
  const first = Array.isArray(value) ? value[0] : value
  return typeof first === 'string' && first !== '' ? first : null
})

useHead({ title: () => t('settings.title') })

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
      <ul v-else-if="identities.data.value" class="divide-y rounded-md border">
        <li v-for="item in identities.data.value.items" :key="item.provider + item.email" class="p-3">
          <p class="font-medium">{{ t(`settings.identityProvider.${item.provider}`) }}</p>
          <p class="text-sm text-muted-foreground">
            {{ item.email }} · {{ t('settings.lastUsed', { date: formatDate(item.last_used_at) }) }}
          </p>
        </li>
      </ul>
      <p v-else-if="identities.status.value === 'error'" role="alert" class="text-destructive">
        {{ t('states.error') }}
      </p>
    </section>

    <section class="flex flex-col items-start gap-4" aria-labelledby="signout-title">
      <h2 id="signout-title" class="font-semibold">{{ t('settings.signOutTitle') }}</h2>
      <UiButton variant="outline" @click="signOut"><LogOut />{{ t('userMenu.signOut') }}</UiButton>
    </section>
  </div>
</template>
