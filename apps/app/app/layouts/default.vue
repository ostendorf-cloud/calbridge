<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
const { t } = useI18n()

useAccountLocaleSync()
useFocusMainHeading()
</script>

<template>
  <UiSidebarProvider>
    <SkipLink />
    <AppSidebar />
    <UiSidebarInset id="main" tabindex="-1" class="min-w-0 outline-none">
      <header class="flex h-14 items-center gap-2 border-b px-4 md:hidden">
        <CustomSidebarTrigger :label="t('nav.toggle')" />
        <span class="font-semibold">{{ t('app.name') }}</span>
      </header>
      <div class="min-w-0 flex-1 p-4 md:p-8">
        <slot />
      </div>
    </UiSidebarInset>
    <UiToaster />
  </UiSidebarProvider>
</template>
