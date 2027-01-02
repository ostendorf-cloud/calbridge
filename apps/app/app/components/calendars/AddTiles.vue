<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// The providers a person can connect. Each tile says what to know before the button leaves the app.
defineProps<{ providers: readonly string[] }>()
const emit = defineEmits<{ icloud: [] }>()
const { t } = useI18n()
const id = useId()
const connectText = (provider: string) =>
  t('grants.connect', { provider: t(`connections.provider.${provider}`) })
const iCloudText = computed(() => connectText('icloud'))
</script>

<template>
  <ul class="grid grid-cols-[repeat(auto-fill,minmax(min(100%,340px),1fr))] gap-4">
    <li v-for="provider in providers" :key="provider">
      <EntityTile>
        <template #head>
          <div class="flex min-w-0 items-center gap-3">
            <ProviderMark :provider="provider" />
            <h3 class="min-w-0 text-base font-semibold">{{ t(`grants.provider.${provider}`) }}</h3>
          </div>
        </template>
        <GoogleConnectHint
          v-if="provider === 'google'"
          :id="`${id}-${provider}`"
          brief
          class="text-muted-foreground"
        />
        <p v-else :id="`${id}-${provider}`" class="text-muted-foreground">{{ t('grants.add.microsoft') }}</p>
        <div class="mt-auto">
          <UiButton variant="outline" class="h-auto min-h-9 whitespace-normal max-sm:min-h-11" as-child>
            <a :href="connectStartUrl(provider)" :aria-describedby="`${id}-${provider}`">{{
              connectText(provider)
            }}</a>
          </UiButton>
        </div>
      </EntityTile>
    </li>
    <li data-layout-rows="icloud">
      <EntityTile>
        <template #head>
          <div class="flex min-w-0 items-center gap-3">
            <ProviderMark provider="icloud" />
            <h3 class="min-w-0 text-base font-semibold">{{ t('grants.provider.icloud') }}</h3>
          </div>
        </template>
        <p :id="`${id}-icloud`" class="text-muted-foreground">{{ t('grants.add.icloud') }}</p>
        <div class="mt-auto">
          <UiButton
            variant="outline"
            class="h-auto min-h-9 whitespace-normal max-sm:min-h-11"
            :aria-describedby="`${id}-icloud`"
            @click="emit('icloud')"
            >{{ iCloudText }}</UiButton
          >
        </div>
      </EntityTile>
    </li>
  </ul>
</template>
