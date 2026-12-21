<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// A page without a sidebar: language and color mode float small at the top right, and the legal
// links sit at the bottom.
const { t } = useI18n()
useFocusMainHeading()
</script>

<template>
  <div class="flex min-h-dvh flex-col">
    <SkipLink />
    <div class="fixed top-3 right-3 z-50 flex items-center gap-1 sm:top-4 sm:right-4">
      <LocaleMenu />
      <ColorModeButton />
    </div>
    <main id="main" tabindex="-1" class="mx-auto w-full max-w-md flex-1 p-4 pt-20 outline-none md:pt-28">
      <p class="mb-8 flex items-center gap-2 font-semibold">
        <BrandMark />
        {{ t('app.name') }}
      </p>
      <slot />
    </main>
    <footer class="mx-auto w-full max-w-md p-4">
      <LegalLinks />
    </footer>
    <UiToaster />
  </div>
</template>
