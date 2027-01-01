<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// A page without a sidebar: language and color mode float small at the top right, and the legal
// links sit at the bottom.
useFocusMainHeading()
</script>

<template>
  <div class="flex min-h-dvh flex-col">
    <SkipLink />
    <HeaderControls />
    <main id="main" tabindex="-1" class="min-w-0 flex-1 p-4 pt-20 outline-none md:pt-28">
      <slot />
    </main>
    <footer class="w-full p-4">
      <LegalLinks />
    </footer>
    <UiToaster />
  </div>
</template>
