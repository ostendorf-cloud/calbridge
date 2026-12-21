// SPDX-License-Identifier: Elastic-2.0

import type { Schemas } from '@calbridge/api-client'

// The editable copy of a connection: its level, its highest level and its ordered rules. Pure
// functions on plain data, so the rules of editing are tested without a component.

type Level = Schemas['ConnectionLevel']
type Action = Schemas['ConnectionRuleAction']

export interface DraftRule {
  /** Identifies the row in the list while it is edited. Not sent. */
  key: number
  /** The ID of a saved rule. A new rule has none. */
  id?: string
  titleWord: string
  private: boolean
  allDay: boolean
  weekend: boolean
  action: Action
}

export interface Draft {
  level: Level
  maxLevel: Level
  rules: DraftRule[]
}

/** The message key of a mistake in a rule or in the levels. */
export type DraftError =
  | 'connections.errors.conditionRequired'
  | 'connections.errors.raiseNeedsWord'
  | 'connections.errors.raiseAboveMax'
  | 'connections.errors.maxBelowLevel'

export interface DraftErrors {
  maxLevel?: DraftError
  rules: Record<number, DraftError>
}

const rank: Record<Level, number> = { busy: 0, title: 1, details: 2 }

let nextKey = 0

function ruleOf(rule: Schemas['ConnectionRule'] | Schemas['ConnectionRuleInput']): DraftRule {
  nextKey += 1
  return {
    key: nextKey,
    ...(rule.id ? { id: rule.id } : {}),
    titleWord: rule.match.title_word ?? '',
    private: rule.match.private === true,
    allDay: rule.match.all_day === true,
    weekend: rule.match.weekend === true,
    action: rule.action,
  }
}

/** Makes the draft of a connection. The rules keep their order. */
export function draftOf(connection: Schemas['ConnectionDetail']): Draft {
  const rules = [...connection.rules].sort((a, b) => a.position - b.position).map(ruleOf)
  return { level: connection.level, maxLevel: connection.max_level, rules }
}

/** A new rule starts with no condition and the safest action. */
export function newRule(): DraftRule {
  nextKey += 1
  return { key: nextKey, titleWord: '', private: false, allDay: false, weekend: false, action: 'busy' }
}

export function matchOf(rule: DraftRule): Schemas['ConnectionRuleMatch'] {
  const match: Schemas['ConnectionRuleMatch'] = {}
  const word = rule.titleWord.trim()
  if (word !== '') match.title_word = word
  if (rule.private) match.private = true
  if (rule.allDay) match.all_day = true
  if (rule.weekend) match.weekend = true
  return match
}

/** The body of the request. `rules` is the whole ordered list. */
export function requestOf(draft: Draft): Schemas['ConnectionUpdate'] {
  return {
    level: draft.level,
    max_level: draft.maxLevel,
    rules: draft.rules.map((rule) => ({
      ...(rule.id ? { id: rule.id } : {}),
      match: matchOf(rule),
      action: rule.action,
    })),
  }
}

/** True when the draft differs from the connection. */
export function isDirty(draft: Draft, connection: Schemas['ConnectionDetail']): boolean {
  return JSON.stringify(requestOf(draft)) !== JSON.stringify(requestOf(draftOf(connection)))
}

export function moveRule(rules: readonly DraftRule[], key: number, by: -1 | 1): DraftRule[] {
  const from = rules.findIndex((rule) => rule.key === key)
  const to = from + by
  if (from === -1 || to < 0 || to >= rules.length) return [...rules]
  const next = [...rules]
  const [moved] = next.splice(from, 1)
  if (moved) next.splice(to, 0, moved)
  return next
}

export function removeRule(rules: readonly DraftRule[], key: number): DraftRule[] {
  return rules.filter((rule) => rule.key !== key)
}

/**
 * The rules of decision 0007 that the client can know: a match needs a condition, only a rule with
 * a title word raises a copy above the level, and no rule raises it above the highest level. The
 * server checks again.
 */
export function validate(draft: Draft): DraftErrors {
  const errors: DraftErrors = { rules: {} }
  if (rank[draft.maxLevel] < rank[draft.level]) errors.maxLevel = 'connections.errors.maxBelowLevel'
  for (const rule of draft.rules) {
    if (Object.keys(matchOf(rule)).length === 0) {
      errors.rules[rule.key] = 'connections.errors.conditionRequired'
      continue
    }
    if (rule.action === 'skip') continue
    if (rank[rule.action] > rank[draft.level]) {
      if (rule.titleWord.trim() === '') errors.rules[rule.key] = 'connections.errors.raiseNeedsWord'
      else if (rank[rule.action] > rank[draft.maxLevel])
        errors.rules[rule.key] = 'connections.errors.raiseAboveMax'
    }
  }
  return errors
}

export function isValid(errors: DraftErrors): boolean {
  return errors.maxLevel === undefined && Object.keys(errors.rules).length === 0
}
