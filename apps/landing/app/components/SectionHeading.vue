<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { Component } from 'vue'

// The heading of a section: a small label with an icon in the accent color, the title and one
// line below it. The text comes from the caller.
withDefaults(
  defineProps<{
    id: string
    title: string
    intro?: string
    eyebrow?: string
    icon?: Component
    align?: 'center' | 'start'
  }>(),
  { align: 'center', intro: undefined, eyebrow: undefined, icon: undefined },
)
</script>

<template>
  <div :class="align === 'center' ? 'mx-auto max-w-2xl text-center' : 'max-w-xl'">
    <p
      v-if="eyebrow"
      class="flex items-center gap-2 text-sm font-medium text-primary"
      :class="align === 'center' ? 'justify-center' : ''"
    >
      <component :is="icon" v-if="icon" class="size-4" aria-hidden="true" />
      {{ eyebrow }}
    </p>
    <h2 :id="id" class="mt-3 text-3xl font-semibold tracking-tighter text-balance sm:text-4xl">
      {{ title }}
    </h2>
    <p v-if="intro" class="mt-4 text-lg text-muted-foreground text-pretty">{{ intro }}</p>
  </div>
</template>
