<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { shareLevels } from '@calbridge/api-client'
import type { Schemas } from '@calbridge/api-client'

// Every share with one person, each with its state and what the person can do with it. The side that
// offers sets the source once, changes the level and withdraws. Both sides can end a share.
const props = defineProps<{
  /** Undefined until a person was open. */
  person?: SharePerson
  calendars: ReadonlyMap<string, ShareCalendar>
  /** Every tracked calendar, for the words about a source that is gone. */
  trackedSources: { value: string; label: string }[]
  /** The calendars a share can take as its source. */
  sources: { value: string; label: string }[]
  busy?: boolean
}>()
const emit = defineEmits<{
  bind: [id: string, source: string]
  level: [id: string, level: Schemas['ShareLevel']]
  end: [share: Schemas['Share']]
}>()
const open = defineModel<boolean>('open', { required: true })
const { t } = useI18n()
const localePath = useLocalePath()
const { who, remedy } = useShareText(() => props.trackedSources)
const { nameOf, below, calendarText } = useSharePerson()

const offered = computed(() => props.person?.side === 'offered')
const namesDiffer = computed(() => !!props.person && acceptedByDifferentNames(props.person))
const selected = ref<Record<string, string>>({})
const levelOptions = computed(() => shareLevels.map((value) => ({ value, label: t(`share.level.${value}`) })))

function stepText(share: Schemas['Share']): string {
  const target = offered.value ? undefined : props.calendars.get(share.id)
  if (target) return t('shares.target', { calendar: target.name })
  if (share.connected) return t('shares.connected')
  if (!share.bound) return offered.value ? t('shares.choose') : t('shares.waiting', { name: who(share) })
  return !offered.value && !share.source_gone ? t('shares.chooseTarget') : t('shares.bound')
}
function acceptedBy(share: Schemas['Share']): string {
  return namesDiffer.value && share.state === 'accepted' ? share.other_name.trim() : ''
}
function linked(share: Schemas['Share']): boolean {
  if (offered.value) return false
  return !!share.connection_id || (share.state === 'accepted' && share.bound && !share.source_gone)
}
</script>

<template>
  <SidePanel
    v-model:open="open"
    :title="person ? nameOf(person) : ''"
    :subtitle="person ? below(person) : undefined"
    @close-auto-focus="returnFocus($event, () => (person ? tileControl(person.key) : null))"
  >
    <template v-if="person" #mark><PersonMark :name="nameOf(person)" /></template>

    <ul
      v-if="person"
      class="flex flex-col gap-4"
      :aria-label="offered ? t('shares.offered') : t('shares.received')"
    >
      <li
        v-for="share in person.shares"
        :key="share.id"
        :data-layout-rows="`${share.bound}-${linked(share)}`"
        :data-share="share.id"
        class="flex flex-col gap-3.5 rounded-xl border p-4"
      >
        <div class="flex flex-wrap items-start justify-between gap-x-4 gap-y-1">
          <h3 class="flex min-w-0 items-center gap-2 font-semibold">
            <CalendarDot :color="calendars.get(share.id)?.color" />
            <span class="min-w-0">{{ calendarText(share, calendars.get(share.id)) }}</span>
          </h3>
          <StateMark
            :kind="share.trouble ? 'fault' : share.state === 'proposed' ? 'waiting' : 'good'"
            :label="share.trouble ? t('connections.health.needs_attention') : t(`share.state.${share.state}`)"
          />
        </div>
        <p v-if="calendars.has(share.id)" class="-mt-3 text-muted-foreground">
          {{ calendars.get(share.id)?.account }}
        </p>
        <p v-if="acceptedBy(share)" class="text-muted-foreground">
          {{ t('shares.acceptedBy', { name: acceptedBy(share) }) }}
        </p>
        <p v-if="share.trouble" role="status">{{ remedy(share) }}</p>
        <p class="text-muted-foreground">{{ stepText(share) }}</p>

        <div v-if="offered && !share.bound" class="flex flex-col items-start gap-2.5">
          <SelectField
            class="w-full"
            :model-value="selected[share.id] ?? ''"
            :label="t('connections.create.source')"
            :hint="t('shares.tracked')"
            :options="[{ value: '', label: t('connections.create.choose') }, ...sources]"
            @update:model-value="selected[share.id] = $event"
          />
          <UiButton
            class="max-sm:min-h-11"
            :disabled="busy || !selected[share.id]"
            @click="emit('bind', share.id, selected[share.id] ?? '')"
            >{{ t('shares.bind') }}</UiButton
          >
        </div>

        <div v-if="offered" class="flex flex-wrap items-center justify-between gap-x-4 gap-y-2">
          <label :for="`level-${share.id}`">{{ t('shares.changeLevel') }}</label>
          <UiNativeSelect
            :id="`level-${share.id}`"
            :model-value="share.level"
            class="max-sm:min-h-11"
            :disabled="busy"
            @update:model-value="emit('level', share.id, $event as Schemas['ShareLevel'])"
          >
            <UiNativeSelectOption v-for="option in levelOptions" :key="option.value" :value="option.value">
              {{ option.label }}
            </UiNativeSelectOption>
          </UiNativeSelect>
        </div>
        <p v-else>{{ t('shares.levelLabel', { level: t(`share.level.${share.level}`) }) }}</p>

        <div class="flex flex-wrap items-center justify-between gap-2.5">
          <NuxtLink
            v-if="linked(share)"
            class="underline"
            :to="localePath({ path: '/connections', query: { connection: share.connection_id } })"
            >{{ t('connections.title') }}</NuxtLink
          >
          <UiButton
            variant="outline"
            class="ml-auto max-sm:min-h-11"
            :disabled="busy"
            @click="emit('end', share)"
          >
            {{ share.state === 'proposed' ? t('shares.withdraw') : t('shares.end') }}
          </UiButton>
        </div>
      </li>
    </ul>
  </SidePanel>
</template>
