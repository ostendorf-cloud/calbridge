// SPDX-License-Identifier: Elastic-2.0

import { describe, expect, it } from 'vitest'
import {
  defaultPollSeconds,
  isValidPollInterval,
  numericPollIntervalChoices,
  pollIntervalChoices,
  pollIntervalLabel,
  pollIntervalOptions,
} from '../app/utils/poll-interval'

describe('isValidPollInterval', () => {
  it.each([
    [299, false],
    [300, true],
    [900, true],
    [86400, true],
    [86401, false],
    [0, false],
    [-300, false],
    [300.5, false],
    [Number.NaN, false],
  ])('%s is %s', (seconds, valid) => {
    expect(isValidPollInterval(seconds)).toBe(valid)
  })
})

describe('pollIntervalOptions', () => {
  it('has only valid steps in order, and the default is one of them', () => {
    expect(pollIntervalOptions.every(isValidPollInterval)).toBe(true)
    expect([...pollIntervalOptions].sort((a, b) => a - b)).toEqual([...pollIntervalOptions])
    expect(pollIntervalOptions).toContain(defaultPollSeconds)
  })
})

describe('pollIntervalLabel', () => {
  it.each([
    [300, 'pollInterval.minutes', 5],
    [900, 'pollInterval.minutes', 15],
    [3600, 'pollInterval.hours', 1],
    [86400, 'pollInterval.hours', 24],
    [5400, 'pollInterval.minutes', 90],
    [330, 'pollInterval.seconds', 330],
    [301, 'pollInterval.seconds', 301],
  ])('%s seconds', (seconds, key, n) => {
    expect(pollIntervalLabel(seconds)).toEqual({ key, n })
  })
})

describe('pollIntervalChoices', () => {
  const values = (current: number | null) => pollIntervalChoices(current).map((choice) => choice.value)
  const steps = pollIntervalOptions.map(String)

  it.each([null, 1800, 1, 100000])('puts the server first for %s', (current) => {
    expect(pollIntervalChoices(current)[0]).toEqual({ value: '', label: null })
    expect(values(current)).toEqual(['', ...steps])
  })

  it('keeps a custom interval in order after the server option', () => {
    expect(values(330)).toEqual(['', '300', '330', ...steps.slice(1)])
  })

  it('offers only numeric presets when connecting iCloud', () => {
    expect(numericPollIntervalChoices().map((choice) => choice.value)).toEqual(steps)
  })
})
