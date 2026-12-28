<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { shareLevels } from '@calbridge/api-client'
import type { Schemas } from '@calbridge/api-client'

// One list of shares of one side. A share you offered can change its level and end. A received
// share can end.
const props = defineProps<{
  shares: Schemas['Share'][]
  offered: boolean
  busy?: boolean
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
function remedy(share: Schemas['Share']) {
  if (!share.error_code) return t('connections.health.needs_attention')
  if (!share.source_calendar_id) return t(`connections.errorShort.${share.error_code}`)
  const source = {
    calendar:
      props.sources?.find((c) => c.value === share.source_calendar_id)?.label ??
      t('connections.create.source'),
    account: '',
  }
  const message = errorText({ code: share.error_code, calendar: 'source' }, source, source)
  return t(message.key, message.params)
}
const levelOptions = computed(() => shareLevels.map((value) => ({ value, label: t(`share.level.${value}`) })))
const who = (share: Schemas['Share']) => (props.offered ? (share.to_email ?? '') : share.other_name)
const active = (share: Schemas['Share']) => share.state === 'proposed' || share.state === 'accepted'
</script>

<template>
  <ul class="divide-y rounded-md border">
    <li v-for="share in shares" :key="share.id" class="flex flex-wrap items-center gap-x-4 gap-y-2 p-3">
      <div class="min-w-0 flex-1">
        <p class="truncate font-medium">{{ who(share) || t('shares.unnamed') }}</p>
        <p class="text-sm text-muted-foreground">
          {{ t(`share.state.${share.state}`) }} ·
          {{ t('shares.levelLabel', { level: t(`share.level.${share.level}`) }) }}
        </p>
        <p class="text-sm">
          {{ share.id.slice(-8) }} ·
          {{
            share.ending
              ? t('connections.health.ending')
              : share.connected
                ? t('shares.connected')
                : share.bound
                  ? t('shares.bound')
                  : t('shares.unbound')
          }}
        </p>
        <p v-if="share.source_calendar_id">
          {{ sources?.find((c) => c.value === share.source_calendar_id)?.label }}
        </p>
        <p v-if="share.trouble" role="status">
          {{ remedy(share) }}
        </p>
        <NuxtLink
          v-if="!offered && (share.connection_id || (share.state === 'accepted' && share.bound))"
          class="underline"
          :to="localePath({ path: '/connections', query: { connection: share.connection_id } })"
          >{{ t('connections.title') }}</NuxtLink
        >
      </div>
      <div v-if="active(share)" class="flex flex-wrap items-center gap-2">
        <template v-if="offered">
          <div v-if="!share.bound" class="flex flex-wrap items-end gap-2">
            <SelectField
              :model-value="selected[share.id] ?? ''"
              :label="t('connections.create.source')"
              :hint="t('shares.tracked')"
              :options="[{ value: '', label: t('connections.create.choose') }, ...(sources ?? [])]"
              @update:model-value="selected[share.id] = $event"
            />
            <UiButton
              :disabled="busy || !selected[share.id]"
              @click="emit('bind', share.id, selected[share.id] ?? '')"
              >{{ t('shares.bind') }}</UiButton
            >
          </div>
          <label class="sr-only" :for="`level-${share.id}`">{{ t('shares.changeLevel') }}</label>
          <UiNativeSelect
            :id="`level-${share.id}`"
            :model-value="share.level"
            class="w-32"
            :disabled="busy"
            @update:model-value="emit('level', share.id, $event as Schemas['ShareLevel'])"
          >
            <UiNativeSelectOption v-for="option in levelOptions" :key="option.value" :value="option.value">
              {{ option.label }}
            </UiNativeSelectOption>
          </UiNativeSelect>
        </template>
        <UiButton variant="outline" size="sm" :disabled="busy" @click="emit('end', share)">
          {{ offered && share.state === 'proposed' ? t('shares.withdraw') : t('shares.end') }}
        </UiButton>
      </div>
    </li>
  </ul>
</template>
