// SPDX-License-Identifier: Elastic-2.0

/** How often the calendars of an account are read, in seconds. The API accepts 300 to 86400. */
export const minPollSeconds = 300
export const maxPollSeconds = 86400
export const defaultPollSeconds = 900

/** The steps the select offers: 5, 15, 30 minutes, 1, 2, 6, 12 and 24 hours. */
export const pollIntervalOptions: readonly number[] = [300, 900, 1800, 3600, 7200, 21600, 43200, 86400]

/** An interval in its largest whole unit. */
export function pollIntervalUnit(seconds: number): { unit: 'hours' | 'minutes' | 'seconds'; n: number } {
  if (seconds % 3600 === 0) return { unit: 'hours', n: seconds / 3600 }
  if (seconds % 60 === 0) return { unit: 'minutes', n: seconds / 60 }
  return { unit: 'seconds', n: seconds }
}

/** The message key of an interval and the count the text needs. The text comes from the locale files. */
export function pollIntervalLabel(seconds: number): { key: string; n: number } {
  const { unit, n } = pollIntervalUnit(seconds)
  return { key: `pollInterval.${unit}`, n }
}

/** Whether the API accepts the interval: a whole number from 300 to 86400. */
export function isValidPollInterval(seconds: number): boolean {
  return Number.isInteger(seconds) && seconds >= minPollSeconds && seconds <= maxPollSeconds
}

export interface PollIntervalChoice {
  /** The value of the option. The empty string means the interval of the server, sent as null. */
  value: string
  /** A message key with a count, or `null` for the option of the server. */
  label: { key: string; n: number } | null
}

/** Keep a saved interval between presets in its numeric position. */
export function numericPollIntervalChoices(current: number | null = null) {
  const seconds = [...pollIntervalOptions]
  if (current !== null && isValidPollInterval(current) && !seconds.includes(current)) {
    seconds.push(current)
    seconds.sort((a, b) => a - b)
  }
  return seconds.map((value) => ({ value: String(value), label: pollIntervalLabel(value) }))
}

/** Connected accounts can always return to the server interval. */
export function pollIntervalChoices(current: number | null): PollIntervalChoice[] {
  return [{ value: '', label: null }, ...numericPollIntervalChoices(current)]
}
