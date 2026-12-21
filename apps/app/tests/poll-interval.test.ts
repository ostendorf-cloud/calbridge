// SPDX-License-Identifier: Elastic-2.0

import { describe, expect, it } from 'vitest'
import {
  defaultPollSeconds,
  isValidPollInterval,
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

  it('puts the interval of the server first for an account without one', () => {
    const choices = pollIntervalChoices(null)
    expect(choices[0]).toEqual({ value: '', label: null })
    expect(values(null).slice(1)).toEqual(steps)
  })

  it('has the steps only for an account with a step as interval', () => {
    expect(values(900)).toEqual(steps)
  })

  it('adds a valid value between the steps in its place', () => {
    expect(values(1200)).toEqual(['300', '900', '1200', '1800', '3600', '7200', '21600', '43200', '86400'])
    expect(values(1)).toEqual(steps)
    expect(values(100000)).toEqual(steps)
  })

  it('keeps the server option and adds nothing for null', () => {
    expect(values(null)).not.toContain('null')
  })
})
