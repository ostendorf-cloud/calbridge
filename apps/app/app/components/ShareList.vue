<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { shareLevels } from '@calbridge/api-client'
import type { Schemas } from '@calbridge/api-client'

// One list of shares of one side. A share you offered can change its level and end. A received
// share can end.
const props = defineProps<{
  shares: Schemas['Share'][]
  offered: boolean
  targets?: Map<string, string>
  busy?: boolean
  trackedSources?: { value: string; label: string }[]
  sources?: { value: string; label: string }[]
}>()
const emit = defineEmits<{
  bind: [id: string, source: string]
  level: [id: string, level: Schemas['ShareLevel']]
  end: [share: Schemas['Share']]
}>()
const { t } = useI18n()

const selected = ref<Record<string, string>>({})
const localePath = useLocalePath()
const { who, remedy } = useShareText(() => props.trackedSources)
const levelOptions = computed(() => shareLevels.map((value) => ({ value, label: t(`share.level.${value}`) })))
</script>

<template>
  <ul class="divide-y rounded-md border">
    <li
      v-for="share in shares"
      :key="share.id"
      :data-layout-rows="offered && !share.bound ? 'unbound' : undefined"
      class="flex flex-wrap items-center gap-x-4 gap-y-2 p-3"
    >
      <div class="min-w-0 flex-1 basis-60 wrap-anywhere">
        <p class="font-medium">{{ who(share) }}</p>
        <p class="text-sm text-muted-foreground">
          {{ t(`share.state.${share.state}`) }} ·
          {{ t('shares.levelLabel', { level: t(`share.level.${share.level}`) }) }}
        </p>
        <p class="text-sm">
          <template v-if="share.connection_id && targets?.get(share.connection_id)">{{
            t('shares.target', { calendar: targets.get(share.connection_id) })
          }}</template>
          <template v-else-if="share.connected">{{ t('shares.connected') }}</template>
          <template v-else-if="!share.bound">{{
            offered ? t('shares.choose') : t('shares.waiting', { name: who(share) })
          }}</template>
          <template v-else-if="!offered && !share.source_gone">{{ t('shares.chooseTarget') }}</template>
          <template v-else>{{ t('shares.bound') }}</template>
        </p>
        <p v-if="share.source_calendar_id" class="text-sm">
          {{ trackedSources?.find((c) => c.value === share.source_calendar_id)?.label }}
        </p>
        <p v-if="share.trouble" role="status">
          {{ remedy(share) }}
        </p>
        <NuxtLink
          v-if="
            !offered &&
            (share.connection_id || (share.state === 'accepted' && share.bound && !share.source_gone))
          "
          class="underline"
          :to="localePath({ path: '/connections', query: { connection: share.connection_id } })"
          >{{ t('connections.title') }}</NuxtLink
        >
      </div>
      <div class="flex flex-wrap items-center gap-2">
        <template v-if="offered">
          <div v-if="!share.bound" class="flex w-full flex-wrap items-end gap-2">
            <SelectField
              class="max-w-2xl"
              :model-value="selected[share.id] ?? ''"
              :label="t('connections.create.source')"
              :hint="t('shares.tracked')"
              :options="[{ value: '', label: t('connections.create.choose') }, ...(sources ?? [])]"
              @update:model-value="selected[share.id] = $event"
            />
            <UiButton
              class="max-sm:min-h-11"
              :disabled="busy || !selected[share.id]"
              @click="emit('bind', share.id, selected[share.id] ?? '')"
              >{{ t('shares.bind') }}</UiButton
            >
          </div>
          <label class="sr-only" :for="`level-${share.id}`">{{ t('shares.changeLevel') }}</label>
          <UiNativeSelect
            :id="`level-${share.id}`"
            :model-value="share.level"
            class="w-32 max-sm:min-h-11"
            :disabled="busy"
            @update:model-value="emit('level', share.id, $event as Schemas['ShareLevel'])"
          >
            <UiNativeSelectOption v-for="option in levelOptions" :key="option.value" :value="option.value">
              {{ option.label }}
            </UiNativeSelectOption>
          </UiNativeSelect>
        </template>
        <UiButton variant="outline" class="min-h-11" :disabled="busy" @click="emit('end', share)">
          {{ offered && share.state === 'proposed' ? t('shares.withdraw') : t('shares.end') }}
        </UiButton>
      </div>
    </li>
  </ul>
</template>
