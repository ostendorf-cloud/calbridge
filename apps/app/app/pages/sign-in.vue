<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { CircleAlert } from '@lucide/vue'

definePageMeta({ layout: 'blank' })

const { t } = useI18n()
const route = useRoute()
const signIn = useProviderSignIn()
const failure = useFailureText()
const passkeys = usePasskeys()
const localePath = useLocalePath()
const passkeysSupported = ref(false)
onMounted(() => {
  passkeysSupported.value = passkeySupported()
})

useHead({ title: () => t('signIn.title') })

const errorCode = computed(() => {
  const value = route.query.error
  const first = Array.isArray(value) ? value[0] : value
  return typeof first === 'string' && first !== '' ? first : null
})
const busy = ref(false)
const problem = ref<string | null>(null)

async function start(provider: 'google' | 'apple') {
  busy.value = true
  problem.value = null
  try {
    await signIn(provider)
  } catch (error) {
    problem.value = failure(error)
    busy.value = false
  }
}

async function startPasskey() {
  busy.value = true
  problem.value = null
  try {
    if ((await passkeys.signIn()) === 'signed-in') {
      await navigateTo(localePath('/'))
      return
    }
    // A canceled prompt changes nothing and shows nothing.
  } catch (error) {
    problem.value = failure(error)
  }
  busy.value = false
}
</script>

<template>
  <section class="flex flex-col gap-6">
    <h1 tabindex="-1" class="text-xl font-semibold outline-none">{{ t('signIn.title') }}</h1>
    <p class="text-muted-foreground">{{ t('signIn.text') }}</p>
    <UiAlert v-if="errorCode" variant="destructive" role="alert">
      <CircleAlert />
      <UiAlertDescription>{{ t(signInErrorKey(errorCode)) }}</UiAlertDescription>
    </UiAlert>
    <UiAlert v-if="problem" variant="destructive" role="alert">
      <CircleAlert />
      <UiAlertDescription>{{ problem }}</UiAlertDescription>
    </UiAlert>
    <div>
      <UiButton :disabled="busy" @click="start('google')">{{ t('signIn.button') }}</UiButton>
    </div>
    <div>
      <UiButton variant="outline" :disabled="busy" @click="start('apple')">{{
        t('signIn.appleButton')
      }}</UiButton>
    </div>
    <div v-if="passkeysSupported">
      <UiButton variant="outline" :disabled="busy" @click="startPasskey">{{
        t('signIn.passkeyButton')
      }}</UiButton>
    </div>
  </section>
</template>
