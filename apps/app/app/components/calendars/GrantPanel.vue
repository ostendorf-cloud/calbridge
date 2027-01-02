<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { Trash2 } from '@lucide/vue'
import type { Schemas } from '@calbridge/api-client'

// One calendar account in full: why it needs attention, the switch of each calendar and the interval.
const props = defineProps<{
  /** Undefined until an account was open. */
  grant?: Schemas['Grant']
  providers: readonly string[]
  /** Both are undefined until they are loaded. Without them no use is shown. */
  connections?: readonly Schemas['Connection'][]
  shares?: readonly Schemas['Share'][]
  busy?: boolean
}>()
const emit = defineEmits<{
  track: [calendar: Schemas['GrantCalendar'], tracked: boolean]
  remove: []
  replace: []
  interval: [seconds: number | null]
}>()
const open = defineModel<boolean>('open', { required: true })
const { t } = useI18n()
const id = useId()

const provider = computed(() => (props.grant ? t(`grants.provider.${props.grant.provider}`) : ''))
const again = computed(() => !!props.grant && canConnectAgain(props.grant, props.providers))
const google = computed(() => again.value && props.grant?.provider === 'google')

function usageText(calendar: Schemas['GrantCalendar']): string {
  if (!props.connections || !props.shares) return ''
  const usage = calendarUsage(calendar, props.connections, props.shares)
  // The note of a gone calendar says what happens once nothing uses it.
  if (usage.kind !== 'used') return calendar.gone ? '' : t(`grants.usage.${usage.kind}`)
  return [
    usage.connections > 0 ? t('grants.usage.connections', usage.connections) : '',
    usage.shares > 0 ? t('grants.usage.shares', usage.shares) : '',
  ]
    .filter(Boolean)
    .join(', ')
}
function notes(calendar: Schemas['GrantCalendar']): string {
  if (calendar.gone) return t('grants.gone', { provider: provider.value })
  return [
    calendar.writable ? '' : t('grants.readOnly'),
    calendar.last_error_code ? t('grants.readFailed', { provider: provider.value }) : '',
  ]
    .filter(Boolean)
    .join(' · ')
}

const intervalOptions = computed(() =>
  pollIntervalChoices(props.grant?.poll_interval_seconds ?? null).map(({ value }) => {
    if (value === '') return { value, label: t('pollInterval.server') }
    const { unit, n } = pollIntervalUnit(Number(value))
    return { value, label: t(`pollInterval.choice.${unit}`, n) }
  }),
)
function changeInterval(value: string) {
  const seconds = value === '' ? null : Number(value)
  if (seconds === null || isValidPollInterval(seconds)) emit('interval', seconds)
}
</script>

<template>
  <SidePanel
    v-model:open="open"
    :title="grant?.email ?? ''"
    :subtitle="provider"
    :menu-label="t('panel.more')"
    @close-auto-focus="returnFocus($event, () => (grant ? tileControl(grant.id) : null))"
  >
    <template v-if="grant" #mark><ProviderMark :provider="grant.provider" /></template>
    <template #menu>
      <UiDropdownMenuItem variant="destructive" :disabled="busy" @select="emit('remove')">
        <Trash2 aria-hidden="true" />{{ t('grants.removeConfirm') }}
      </UiDropdownMenuItem>
    </template>

    <template v-if="grant">
      <div class="flex flex-col items-start gap-3">
        <CalendarsGrantState :grant="grant" />
        <template v-if="grant.status === 'needs_attention'">
          <p>{{ t(statusReasonKey(grant.status_reason, grant.provider), { provider }) }}</p>
          <GoogleConnectHint v-if="google" :id="`${id}-google`" class="text-muted-foreground" />
          <UiButton
            v-if="canReplacePassword(grant)"
            class="max-sm:min-h-11"
            :disabled="busy"
            @click="emit('replace')"
            >{{ t('grants.replacePassword') }}</UiButton
          >
          <UiButton v-else-if="again" as-child class="max-sm:min-h-11">
            <a
              :href="connectStartUrl(grant.provider)"
              :aria-describedby="google ? `${id}-google` : undefined"
              >{{ t('grants.connectAgain') }}</a
            >
          </UiButton>
        </template>
      </div>

      <section :aria-labelledby="`${id}-calendars`">
        <h3 :id="`${id}-calendars`" class="font-semibold">{{ t('calendars.title') }}</h3>
        <p v-if="grant.calendars.length === 0" class="pt-3 text-muted-foreground">
          {{ t('grants.noCalendars') }}
        </p>
        <ul v-else :aria-label="t('grants.calendarsOf', { email: grant.email })">
          <li
            v-for="calendar in grant.calendars"
            :key="calendar.id"
            class="flex items-center gap-3 border-b py-3"
          >
            <CalendarDot :color="calendar.color" />
            <div class="min-w-0 flex-1">
              <p>{{ calendar.name }}</p>
              <p v-if="usageText(calendar)" class="text-muted-foreground">{{ usageText(calendar) }}</p>
              <p v-if="notes(calendar)" class="text-muted-foreground">{{ notes(calendar) }}</p>
            </div>
            <UiSwitch
              v-if="!calendar.gone"
              :model-value="calendar.tracked"
              :disabled="busy"
              :aria-label="t('grants.track', { name: calendar.name })"
              @update:model-value="emit('track', calendar, $event === true)"
            />
          </li>
        </ul>
      </section>

      <section :aria-labelledby="`${id}-poll`">
        <h3 :id="`${id}-poll`" class="font-semibold">{{ t('pollInterval.title') }}</h3>
        <div class="flex flex-wrap items-center justify-between gap-x-4 gap-y-2 border-b py-3">
          <label :for="`${id}-interval`">{{ t('pollInterval.search') }}</label>
          <UiNativeSelect
            :id="`${id}-interval`"
            :model-value="grant.poll_interval_seconds === null ? '' : String(grant.poll_interval_seconds)"
            class="max-sm:min-h-11"
            :disabled="busy"
            @update:model-value="changeInterval(String($event ?? ''))"
          >
            <UiNativeSelectOption v-for="option in intervalOptions" :key="option.value" :value="option.value">
              {{ option.label }}
            </UiNativeSelectOption>
          </UiNativeSelect>
        </div>
      </section>
    </template>
  </SidePanel>
</template>
