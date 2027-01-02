<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// The two letters of a person. The color follows the name, so a person looks the same on every page.
withDefaults(defineProps<{ name: string; small?: boolean }>(), { small: false })
</script>

<template>
  <CustomMark
    :color-key="name.toLowerCase()"
    :initials="initialsOf(name)"
    :class="small ? 'size-8.5! text-xs!' : 'size-11!'"
  />
</template>
