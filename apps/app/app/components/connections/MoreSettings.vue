<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { ChevronDown } from '@lucide/vue'
import { connectionLevels } from '@calbridge/api-client'

// What people rarely change or look up, behind one click: the highest level, the runs and how rules
// and copies work. A calendar somebody shares has no highest level and no rules, so `maxLevel` is
// undefined for it.
const props = defineProps<{ error?: string; disabled?: boolean; status?: Connection['status'] }>()
const maxLevel = defineModel<Connection['max_level']>('maxLevel')
const { t } = useI18n()
const { formatDate } = useFormat()

const options = computed(() => connectionLevels.map((value) => ({ value, label: t(`share.level.${value}`) })))
// A mistake in a closed section would stop the save without a visible reason. The section stays open
// when the mistake is gone.
const expanded = ref(false)
watch(
  () => props.error,
  (error) => {
    if (error) expanded.value = true
  },
)
const open = computed({
  get: () => expanded.value || !!props.error,
  set: (value) => (expanded.value = value),
})
</script>

<template>
  <UiCollapsible v-model:open="open" class="border-y">
    <h3>
      <UiCollapsibleTrigger as-child>
        <button
          type="button"
          class="group flex w-full items-center justify-between gap-3 rounded-md py-3 text-left font-semibold outline-none focus-visible:ring-3 focus-visible:ring-ring max-sm:min-h-11"
        >
          {{ t('connections.panel.more')
          }}<ChevronDown class="size-4 shrink-0 group-data-[state=open]:rotate-180" aria-hidden="true" />
        </button>
      </UiCollapsibleTrigger>
    </h3>
    <UiCollapsibleContent>
      <div class="flex flex-col gap-4 pb-4">
        <fieldset v-if="maxLevel" class="min-w-0" :disabled="disabled">
          <SelectField
            v-model="maxLevel"
            :label="t('connections.panel.maxLevel')"
            :options="options"
            :hint="t('connections.panel.maxLevelHint')"
            :error="error"
          />
        </fieldset>
        <dl v-if="status" class="grid grid-cols-[auto_1fr] gap-x-3 gap-y-1">
          <dt class="text-muted-foreground">{{ t('connections.state.lastRun') }}</dt>
          <dd>{{ status.last_run_at ? formatDate(status.last_run_at) : t('connections.state.never') }}</dd>
          <template v-if="status.next_run_at">
            <dt class="text-muted-foreground">{{ t('connections.state.nextRun') }}</dt>
            <dd>{{ formatDate(status.next_run_at) }}</dd>
          </template>
        </dl>
        <p v-if="maxLevel" class="text-muted-foreground">{{ t('connections.panel.rulesHint') }}</p>
        <p class="text-muted-foreground">{{ t('connections.panel.overwriteNote') }}</p>
      </div>
    </UiCollapsibleContent>
  </UiCollapsible>
</template>
