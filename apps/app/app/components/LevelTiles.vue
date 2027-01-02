<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { shareLevels } from '@calbridge/api-client'
import type { Schemas } from '@calbridge/api-client'

// How much is copied, as three tiles side by side. Each one is a native radio input that covers its tile.
defineProps<{ label: string; disabled?: boolean }>()
const model = defineModel<Schemas['ShareLevel']>({ required: true })
const { t } = useI18n()
const id = useId()
</script>

<template>
  <fieldset class="min-w-0" :disabled="disabled">
    <legend class="mb-1.5 text-sm font-semibold">{{ label }}</legend>
    <div class="grid grid-cols-[repeat(auto-fit,minmax(min(100%,6.4rem),1fr))] gap-2">
      <div
        v-for="level in shareLevels"
        :key="level"
        class="relative grid min-w-0 content-start gap-0.5 rounded-lg border p-3 has-checked:border-primary has-checked:bg-primary/10 has-disabled:opacity-60 has-focus-visible:ring-3 has-focus-visible:ring-ring"
      >
        <input
          v-model="model"
          type="radio"
          :name="id"
          :value="level"
          :aria-labelledby="`${id}-${level}`"
          :aria-describedby="`${id}-${level}-text`"
          class="absolute inset-0 size-full cursor-pointer opacity-0 disabled:cursor-default"
        />
        <span :id="`${id}-${level}`" class="font-semibold">{{ t(`share.level.${level}`) }}</span>
        <span :id="`${id}-${level}-text`" class="text-xs text-muted-foreground">{{
          t(`share.levelText.${level}`)
        }}</span>
      </div>
    </div>
  </fieldset>
</template>
