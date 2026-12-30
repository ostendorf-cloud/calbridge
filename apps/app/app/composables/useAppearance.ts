// SPDX-License-Identifier: Elastic-2.0

import { storeLocale } from '#ui/locale'

/** The language and the color mode of the person, for the places that offer them. */
export function useAppearance() {
  const { locale, locales, setLocale } = useI18n()

  const languages = computed(() =>
    locales.value.map((item) => ({ code: item.code, name: item.name ?? item.code })),
  )
  const language = computed({
    get: () => locale.value as string,
    set: (code: string) => {
      // The choice is stored before the switch, so the page it leads to reads it.
      storeLocale(code)
      void setLocale(code as typeof locale.value)
    },
  })
  const languageName = computed(
    () => languages.value.find((item) => item.code === locale.value)?.name ?? locale.value,
  )

  return { languages, language, languageName }
}
