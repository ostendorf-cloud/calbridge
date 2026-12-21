// SPDX-License-Identifier: Elastic-2.0

/** How often the calendars of an account are read, in seconds. The API accepts 300 to 86400. */
export const minPollSeconds = 300
export const maxPollSeconds = 86400
export const defaultPollSeconds = 900

/** The steps the select offers: 5, 15, 30 minutes, 1, 2, 6, 12 and 24 hours. */
export const pollIntervalOptions: readonly number[] = [300, 900, 1800, 3600, 7200, 21600, 43200, 86400]

/** The message key of an interval and the count the text needs. The text comes from the locale files. */
export function pollIntervalLabel(seconds: number): { key: string; n: number } {
  if (seconds % 3600 === 0) return { key: 'pollInterval.hours', n: seconds / 3600 }
  if (seconds % 60 === 0) return { key: 'pollInterval.minutes', n: seconds / 60 }
  return { key: 'pollInterval.seconds', n: seconds }
}

/** Whether the API accepts the interval: a whole number from 300 to 86400. */
export function isValidPollInterval(seconds: number): boolean {
  return Number.isInteger(seconds) && seconds >= minPollSeconds && seconds <= maxPollSeconds
}

export interface PollIntervalChoice {
  /** The value of the option. The empty string means the interval of the server, which is never sent. */
  value: string
  /** A message key with a count, or `null` for the option of the server. */
  label: { key: string; n: number } | null
}

/**
 * The options of the select for an account. An account without an interval of its own (`null`) gets
 * the option "interval of the server" first. A valid value between the steps is added in its place,
 * so the select never shows a value that is not the account's.
 */
export function pollIntervalChoices(current: number | null): PollIntervalChoice[] {
  const seconds = [...pollIntervalOptions]
  if (current !== null && isValidPollInterval(current) && !seconds.includes(current)) {
    seconds.push(current)
    seconds.sort((a, b) => a - b)
  }
  const choices = seconds.map((value) => ({ value: String(value), label: pollIntervalLabel(value) }))
  return current === null ? [{ value: '', label: null }, ...choices] : choices
}
