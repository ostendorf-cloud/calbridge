<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { Schemas } from '@calbridge/api-client'

// The shares with one person: a row for each calendar and the next thing to do. An offer that stands
// alone can be withdrawn here.
const props = defineProps<{
  person: SharePerson
  calendars: ReadonlyMap<string, ShareCalendar>
  busy?: boolean
}>()
const emit = defineEmits<{ open: []; withdraw: [share: Schemas['Share']] }>()
const { t } = useI18n()
const { nameOf, below, calendarText } = useSharePerson()

const name = computed(() => nameOf(props.person))
const rows = computed(() =>
  props.person.shares.map((share) => {
    const calendar = props.calendars.get(share.id)
    return { share, color: calendar?.color, name: calendarText(share, calendar) }
  }),
)
const openOffer = computed(() => openOfferOf(props.person))
const state = computed((): { kind: 'good' | 'fault' | 'waiting'; label: string } => {
  const offered = props.person.side === 'offered'
  switch (personState(props.person)) {
    case 'trouble':
      return { kind: 'fault', label: t('connections.health.needs_attention') }
    case 'open':
      return { kind: 'waiting', label: t('shares.person.open') }
    case 'source':
      return {
        kind: 'waiting',
        label: t(offered ? 'shares.person.chooseSource' : 'shares.person.waitSource'),
      }
    case 'target':
      return { kind: 'waiting', label: t('shares.person.chooseTarget') }
    default: {
      if (offered) return { kind: 'good', label: t('share.state.accepted') }
      const [share, ...others] = props.person.shares
      const target = others.length === 0 ? props.calendars.get(share.id) : undefined
      return {
        kind: 'good',
        label: target ? t('shares.target', { calendar: target.name }) : t('shares.connected'),
      }
    }
  }
})
</script>

<template>
  <EntityTile :label="t('shares.openLabel', { name })" @open="emit('open')">
    <template #head="{ open }">
      <div class="flex min-w-0 items-center gap-3">
        <PersonMark :name="name" />
        <div class="min-w-0">
          <h3 class="text-base leading-snug font-semibold">
            <button v-bind="open">{{ name }}</button>
          </h3>
          <p class="text-muted-foreground">{{ below(person) }}</p>
        </div>
      </div>
    </template>

    <ul class="flex flex-col gap-2">
      <li v-for="row in rows" :key="row.share.id" class="flex min-w-0 items-center gap-2">
        <CalendarDot :color="row.color" />
        <span class="min-w-0 flex-1">{{ row.name }}</span>
        <span class="shrink-0 text-muted-foreground">{{ t(`share.level.${row.share.level}`) }}</span>
      </li>
    </ul>

    <template #state><StateMark :kind="state.kind" :label="state.label" /></template>
    <template v-if="openOffer" #action>
      <UiButton
        variant="outline"
        class="max-sm:min-h-11"
        :disabled="busy"
        :aria-label="t('shares.withdrawNamed', { name })"
        @click="emit('withdraw', openOffer)"
        >{{ t('shares.withdraw') }}</UiButton
      >
    </template>
  </EntityTile>
</template>
