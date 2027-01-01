<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { ChevronDown } from '@lucide/vue'
import type { Schemas } from '@calbridge/api-client'

const props = defineProps<{
  shares: Schemas['Share'][]
  sources: { value: string; label: string }[]
  busy: boolean
}>()
const emit = defineEmits<{ hide: [share?: Schemas['Share']] }>()
const { t } = useI18n()
const { formatDate } = useFormat()
const { who, remedy } = useShareText(() => props.sources)
const multiple = computed(() => props.shares.filter((s) => !s.ending).length >= 2)
</script>
<template>
  <UiCollapsible>
    <h2>
      <UiCollapsibleTrigger as-child>
        <UiButton id="ended-trigger" variant="outline" class="min-h-11 w-full justify-between"
          >{{ t('closed.title') }}<ChevronDown
        /></UiButton>
      </UiCollapsibleTrigger>
    </h2>
    <UiCollapsibleContent class="flex flex-col gap-3 pt-3">
      <UiButton
        v-if="multiple"
        class="min-h-11 self-end"
        variant="outline"
        :disabled="busy"
        @click="emit('hide')"
        >{{ t('closed.all') }}</UiButton
      >
      <ul class="divide-y rounded-md border">
        <li v-for="share in shares" :key="share.id" class="flex flex-wrap items-center gap-3 p-3">
          <div class="min-w-0 flex-1 max-w-2xl wrap-anywhere">
            <p class="font-medium">{{ who(share) }}</p>
            <p class="text-sm">
              {{ share.side === 'offered' ? t('calendars.offered') : t('calendars.received') }} ·
              {{
                share.ended_at
                  ? t('closed.ended', { date: formatDate(share.ended_at) })
                  : t('closed.expired', { date: formatDate(share.expires_at) })
              }}
            </p>
            <template v-if="share.ending"
              ><p>{{ t('closed.pending') }}</p>
              <p v-if="share.trouble" role="status">{{ remedy(share) }}</p></template
            >
          </div>
          <UiButton
            v-if="!share.ending"
            class="min-h-11"
            variant="outline"
            :disabled="busy"
            :aria-label="t('closed.named', { name: who(share) })"
            @click="emit('hide', share)"
            >{{ t('closed.remove') }}</UiButton
          >
        </li>
      </ul>
    </UiCollapsibleContent>
  </UiCollapsible>
</template>
