<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// The language control for a page without the shell: a small button with the flag and the name of the
// language, which opens the list. The name of the language is the accessible name. It uses the plain
// dropdown menu, not the select, because the select writes a style element at run time and the policy
// of the app forbids it.
const { t } = useI18n()
const { languages, language, languageName } = useAppearance()
</script>

<template>
  <UiDropdownMenu>
    <UiDropdownMenuTrigger as-child>
      <UiButton
        variant="ghost"
        size="sm"
        class="h-9 gap-1.5 px-2.5"
        :aria-label="t('preferences.languageNow', { name: languageName })"
      >
        <LocaleFlag :code="language" />
        <span class="text-sm font-medium">{{ languageName }}</span>
      </UiButton>
    </UiDropdownMenuTrigger>
    <UiDropdownMenuContent align="end" class="min-w-44">
      <UiDropdownMenuRadioGroup v-model="language">
        <UiDropdownMenuRadioItem v-for="item in languages" :key="item.code" :value="item.code">
          <LocaleFlag :code="item.code" />
          {{ item.name }}
        </UiDropdownMenuRadioItem>
      </UiDropdownMenuRadioGroup>
    </UiDropdownMenuContent>
  </UiDropdownMenu>
</template>
