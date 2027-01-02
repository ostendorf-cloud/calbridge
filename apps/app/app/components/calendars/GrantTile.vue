<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { Schemas } from '@calbridge/api-client'

// A connected calendar account: its calendars as chips and its state. An account that needs attention
// has the way to fix it in the footer.
const props = defineProps<{ grant: Schemas['Grant']; providers: readonly string[]; busy?: boolean }>()
const emit = defineEmits<{ open: []; replace: [] }>()
const { t } = useI18n()
const hintId = useId()

const active = computed(() => props.grant.calendars.filter((c) => c.tracked && !c.gone).length)
const interval = computed(() => {
  if (props.grant.poll_interval_seconds === null) return t('pollInterval.server')
  const { unit, n } = pollIntervalUnit(props.grant.poll_interval_seconds)
  return t(`pollInterval.every.${unit}`, n)
})
const again = computed(() => canConnectAgain(props.grant, props.providers))
const google = computed(() => again.value && props.grant.provider === 'google')
</script>

<template>
  <EntityTile :label="t('grants.openLabel', { email: grant.email })" @open="emit('open')">
    <template #head="{ open }">
      <div class="flex min-w-0 items-center gap-3">
        <ProviderMark :provider="grant.provider" />
        <div class="min-w-0">
          <h3 class="text-base leading-snug font-semibold">
            <button v-bind="open">{{ grant.email }}</button>
          </h3>
          <p class="text-muted-foreground">{{ t(`grants.provider.${grant.provider}`) }} · {{ interval }}</p>
        </div>
      </div>
    </template>

    <p v-if="grant.calendars.length === 0" class="text-muted-foreground">{{ t('grants.noCalendars') }}</p>
    <template v-else>
      <p class="font-medium">{{ t('grants.active', { active, total: grant.calendars.length }) }}</p>
      <ul class="flex flex-wrap gap-1.5">
        <li
          v-for="calendar in grant.calendars"
          :key="calendar.id"
          class="inline-flex min-w-0 items-center gap-1.5 rounded-md border px-2 py-0.5"
          :class="
            calendar.tracked && !calendar.gone ? 'border-transparent bg-secondary' : 'text-muted-foreground'
          "
        >
          <CalendarDot v-if="calendar.tracked && !calendar.gone" :color="calendar.color" />
          <span class="min-w-0">{{ calendar.name }}</span>
          <span v-if="!calendar.tracked || calendar.gone" class="sr-only">{{ t('grants.usage.off') }}</span>
        </li>
      </ul>
    </template>
    <GoogleConnectHint v-if="google" :id="hintId" brief class="text-muted-foreground" />

    <template #state><CalendarsGrantState :grant="grant" /></template>
    <template v-if="canReplacePassword(grant)" #action>
      <UiButton class="max-sm:min-h-11" :disabled="busy" @click="emit('replace')">{{
        t('grants.replacePassword')
      }}</UiButton>
    </template>
    <template v-else-if="again" #action>
      <UiButton as-child class="max-sm:min-h-11">
        <a :href="connectStartUrl(grant.provider)" :aria-describedby="google ? hintId : undefined">{{
          t('grants.connectAgain')
        }}</a>
      </UiButton>
    </template>
  </EntityTile>
</template>
