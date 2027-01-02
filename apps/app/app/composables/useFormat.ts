// SPDX-License-Identifier: Elastic-2.0

/** Formats of dates by the locale of the page. */
export function useFormat() {
  const { locale } = useI18n()
  return {
    formatDate(value: string, timeStyle: 'short' | 'medium' = 'short'): string {
      return new Intl.DateTimeFormat(locale.value, { dateStyle: 'medium', timeStyle }).format(new Date(value))
    },
    /** The day and the month, with the year when it is not the one of today. */
    formatDay(value: string): string {
      const date = new Date(value)
      const year = date.getFullYear() === new Date().getFullYear() ? undefined : 'numeric'
      return new Intl.DateTimeFormat(locale.value, { day: 'numeric', month: 'numeric', year }).format(date)
    },
    /** How long ago something was, for example "2 minutes ago". After a month it is the date. */
    formatAgo(value: string, now: number): string {
      const minutes = Math.max(1, Math.floor((now - Date.parse(value)) / 60_000))
      const ago = new Intl.RelativeTimeFormat(locale.value)
      if (minutes < 60) return ago.format(-minutes, 'minute')
      if (minutes < 60 * 24) return ago.format(-Math.floor(minutes / 60), 'hour')
      if (minutes < 60 * 24 * 31) return ago.format(-Math.floor(minutes / (60 * 24)), 'day')
      return new Intl.DateTimeFormat(locale.value, { dateStyle: 'medium' }).format(new Date(value))
    },
  }
}
