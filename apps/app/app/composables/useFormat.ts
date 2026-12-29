// SPDX-License-Identifier: Elastic-2.0

/** Formats of dates by the locale of the page. */
export function useFormat() {
  const { locale } = useI18n()
  return {
    formatDate(value: string, timeStyle: 'short' | 'medium' = 'short'): string {
      return new Intl.DateTimeFormat(locale.value, { dateStyle: 'medium', timeStyle }).format(new Date(value))
    },
  }
}
