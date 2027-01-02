<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { TriangleAlert, Trash2 } from '@lucide/vue'
import type { Schemas } from '@calbridge/api-client'

// The connected calendar accounts, each with its calendars. A calendar is read when its switch is on.
// An account that needs attention says why and links to the connect again, or for iCloud offers
// to replace the password. Each account has the interval at which it is read.
defineProps<{ grants: Schemas['Grant'][]; providers: readonly string[]; busy?: boolean }>()
const emit = defineEmits<{
  track: [grant: Schemas['Grant'], calendar: Schemas['GrantCalendar'], tracked: boolean]
  remove: [grant: Schemas['Grant']]
  replace: [grant: Schemas['Grant']]
  interval: [grant: Schemas['Grant'], seconds: number | null]
}>()
const { t } = useI18n()

const hintId = useId()

const providerName = (provider: string) => t(`grants.provider.${provider}`)

const intervalOptions = (grant: Schemas['Grant']) =>
  pollIntervalChoices(grant.poll_interval_seconds).map((choice) => ({
    value: choice.value,
    label: choice.label ? t(choice.label.key, choice.label.n) : t('pollInterval.server'),
  }))

function changeInterval(grant: Schemas['Grant'], value: string) {
  const seconds = value === '' ? null : Number(value)
  if (seconds === null || isValidPollInterval(seconds)) emit('interval', grant, seconds)
}
</script>

<template>
  <ul class="flex flex-col gap-4">
    <li v-for="grant in grants" :key="grant.id" class="rounded-md border">
      <div class="flex flex-wrap items-center gap-x-4 gap-y-2 p-3">
        <div class="min-w-0 flex-1">
          <p class="font-medium wrap-anywhere">{{ grant.email }}</p>
          <p class="text-sm text-muted-foreground">{{ providerName(grant.provider) }}</p>
        </div>
        <div class="flex w-full flex-wrap items-center gap-x-4 gap-y-2 sm:w-auto">
          <SelectField
            :model-value="grant.poll_interval_seconds === null ? '' : String(grant.poll_interval_seconds)"
            :label="t('pollInterval.label')"
            :hint="t('pollInterval.hint')"
            :options="intervalOptions(grant)"
            class="w-full sm:w-56"
            :disabled="busy"
            @update:model-value="changeInterval(grant, $event)"
          />
          <UiBadge :variant="grant.status === 'ok' ? 'secondary' : 'destructive'">
            <TriangleAlert v-if="grant.status !== 'ok'" aria-hidden="true" />
            {{ t(`grants.status.${grant.status}`) }}
          </UiBadge>
          <UiButton
            variant="outline"
            size="sm"
            :disabled="busy"
            :aria-label="t('grants.removeLabel', { email: grant.email })"
            @click="emit('remove', grant)"
          >
            <Trash2 aria-hidden="true" />{{ t('grants.remove') }}
          </UiButton>
        </div>
      </div>

      <div
        v-if="grant.status === 'needs_attention'"
        data-layout-row
        data-layout-rows
        class="flex flex-wrap items-center gap-3 border-t bg-destructive/10 p-3 text-sm"
      >
        <p class="flex-1">
          {{
            t(statusReasonKey(grant.status_reason, grant.provider), {
              provider: providerName(grant.provider),
            })
          }}
        </p>
        <UiButton v-if="canReplacePassword(grant)" size="sm" :disabled="busy" @click="emit('replace', grant)">
          {{ t('grants.replacePassword') }}
        </UiButton>
        <UiButton v-else-if="canConnectAgain(grant, providers)" as-child size="sm">
          <a
            :href="connectStartUrl(grant.provider)"
            :aria-describedby="grant.provider === 'google' ? `${hintId}-${grant.id}` : undefined"
            >{{ t('grants.connectAgain') }}</a
          >
        </UiButton>
        <GoogleConnectHint
          v-if="grant.provider === 'google' && canConnectAgain(grant, providers)"
          :id="`${hintId}-${grant.id}`"
          class="basis-full"
        />
      </div>

      <p v-if="grant.calendars.length === 0" class="border-t p-3 text-sm text-muted-foreground">
        {{ t('grants.noCalendars') }}
      </p>
      <ul v-else class="divide-y border-t" :aria-label="t('grants.calendarsOf', { email: grant.email })">
        <li
          v-for="calendar in grant.calendars"
          :key="calendar.id"
          class="flex flex-wrap items-center gap-x-3 gap-y-1 p-3"
        >
          <span
            class="size-3 shrink-0 rounded-full border bg-muted"
            :style="
              calendarColor(calendar.color)
                ? { backgroundColor: calendarColor(calendar.color) ?? undefined }
                : undefined
            "
            aria-hidden="true"
          />
          <div class="min-w-0 flex-1">
            <p class="wrap-anywhere">{{ calendar.name }}</p>
            <p v-if="calendar.gone" class="text-sm text-muted-foreground">
              {{ t('grants.gone', { provider: providerName(grant.provider) }) }}
            </p>
            <p
              v-else-if="!calendar.writable || calendar.last_error_code"
              class="text-sm text-muted-foreground"
            >
              <span v-if="!calendar.writable">{{ t('grants.readOnly') }}</span>
              <span v-if="!calendar.writable && calendar.last_error_code"> · </span>
              <span v-if="calendar.last_error_code">{{
                t('grants.readFailed', { provider: providerName(grant.provider) })
              }}</span>
            </p>
          </div>
          <UiSwitch
            v-if="!calendar.gone"
            :model-value="calendar.tracked"
            :disabled="busy"
            :aria-label="t('grants.track', { name: calendar.name })"
            @update:model-value="emit('track', grant, calendar, $event === true)"
          />
        </li>
      </ul>
    </li>
  </ul>
</template>
