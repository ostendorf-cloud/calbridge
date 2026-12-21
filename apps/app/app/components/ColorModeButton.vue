<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { Monitor, Moon, Sun } from '@lucide/vue'

// One icon button for the color mode. The icon shows the mode that is set, and a click goes to the next
// one: light, dark, system. The accessible name says both.
const { t } = useI18n()
const { mode, nextMode, cycleMode } = useAppearance()
const icons = { light: Sun, dark: Moon, system: Monitor }
const name = (value: ColorMode) => t(`theme.${value}`)
</script>

<template>
  <UiButton
    variant="ghost"
    size="icon"
    class="size-9"
    :aria-label="t('preferences.colorModeNow', { mode: name(mode), next: name(nextMode) })"
    @click="cycleMode"
  >
    <component :is="icons[mode]" aria-hidden="true" />
  </UiButton>
</template>
