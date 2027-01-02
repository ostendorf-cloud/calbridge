// SPDX-License-Identifier: Elastic-2.0

import { describe, expect, it } from 'vitest'
import { effectScope, ref } from 'vue'
import type { Schemas } from '@calbridge/api-client'
import { makeConnections } from '../mock-api/fixtures'
import { useConnectionDraft } from '../app/composables/useConnectionDraft'
import {
  draftOf,
  isDirty,
  matchOf,
  moveRule,
  requestOf,
  validate,
  type DraftRule,
} from '../app/utils/connection-draft'

type Detail = Schemas['ConnectionDetail']

function detail(index = 0): Detail {
  const connection = makeConnections()[index]
  if (!connection) throw new Error('no such connection')
  return connection
}

function editor(connection: Detail) {
  const source = ref<Detail | null>(connection)
  const scope = effectScope()
  const draft = scope.run(() => useConnectionDraft(source))
  if (!draft) throw new Error('no editor')
  return { source, draft }
}

const words = (rules: DraftRule[]) => rules.map((r) => r.titleWord)

describe('the draft of a connection', () => {
  it('copies the level, the highest level and the rules in order', () => {
    const { draft } = editor(detail())
    expect(draft.draft.value.level).toBe('busy')
    expect(draft.draft.value.maxLevel).toBe('title')
    expect(words(draft.draft.value.rules)).toEqual(['dentist', 'lunch'])
    expect(draft.dirty.value).toBe(false)
  })

  it('orders the rules by their position', () => {
    const connection = detail()
    connection.rules.reverse()
    expect(words(draftOf(connection).rules)).toEqual(['dentist', 'lunch'])
  })

  it('is dirty after a change and clean again after the change is undone', () => {
    const { draft } = editor(detail())
    draft.setLevel('title')
    expect(draft.dirty.value).toBe(true)
    draft.setLevel('busy')
    expect(draft.dirty.value).toBe(false)
  })

  it('adds a rule without an ID, and a rule with no condition is dirty and not valid', () => {
    const { draft } = editor(detail(2))
    draft.addRule()
    expect(draft.draft.value.rules).toHaveLength(1)
    expect(draft.draft.value.rules[0]?.id).toBeUndefined()
    expect(draft.dirty.value).toBe(true)
    expect(draft.valid.value).toBe(false)
    const rule = draft.draft.value.rules[0]
    expect(rule && draft.errors.value.rules[rule.key]).toBe('connections.errors.conditionRequired')
    if (rule) rule.titleWord = '  holiday '
    expect(draft.valid.value).toBe(true)
    expect(draft.request().rules).toEqual([{ match: { title_word: 'holiday' }, action: 'busy' }])
  })

  it('removes a rule', () => {
    const { draft } = editor(detail())
    const first = draft.draft.value.rules[0]
    if (first) draft.remove(first.key)
    expect(words(draft.draft.value.rules)).toEqual(['lunch'])
    expect(draft.dirty.value).toBe(true)
  })

  it('moves a rule up and down, and not past the ends', () => {
    const { draft } = editor(detail())
    const [first, second] = draft.draft.value.rules
    if (!first || !second) throw new Error('rules missing')
    draft.move(second.key, -1)
    expect(words(draft.draft.value.rules)).toEqual(['lunch', 'dentist'])
    draft.move(second.key, -1)
    expect(words(draft.draft.value.rules)).toEqual(['lunch', 'dentist'])
    draft.move(second.key, 1)
    draft.move(second.key, 1)
    expect(words(draft.draft.value.rules)).toEqual(['dentist', 'lunch'])
    expect(draft.dirty.value).toBe(false)
  })

  it('sends the IDs of the saved rules in the new order', () => {
    const connection = detail()
    const { draft } = editor(connection)
    const second = draft.draft.value.rules[1]
    if (second) draft.move(second.key, -1)
    expect(draft.request().rules?.map((r) => r.id)).toEqual([
      connection.rules[1]?.id,
      connection.rules[0]?.id,
    ])
  })

  it('goes back to the connection on reset', () => {
    const { draft } = editor(detail())
    draft.setLevel('details')
    draft.addRule()
    draft.reset()
    expect(draft.dirty.value).toBe(false)
    expect(draft.draft.value.rules).toHaveLength(2)
  })

  it('raises the highest level with the level', () => {
    const { draft } = editor(detail())
    draft.setLevel('details')
    expect(draft.draft.value.maxLevel).toBe('details')
    expect(draft.errors.value.maxLevel).toBeUndefined()
  })

  it('starts again for a saved connection and keeps an edit when the same one is read again', async () => {
    const connection = detail()
    const { source, draft } = editor(connection)
    draft.setLevel('title')
    source.value = { ...connection }
    await Promise.resolve()
    expect(draft.draft.value.level).toBe('title')
    source.value = { ...connection, level: 'title', updated_at: '2026-12-21T09:00:00Z' }
    await Promise.resolve()
    expect(draft.dirty.value).toBe(false)
  })

  it('keeps the keys of the rules after a save, and not for another connection', async () => {
    const connection = detail()
    const { source, draft } = editor(connection)
    const keys = () => draft.draft.value.rules.map((rule) => rule.key)
    const before = keys()
    source.value = { ...connection, updated_at: '2026-12-21T09:00:00Z' }
    await Promise.resolve()
    expect(keys()).toEqual(before)
    source.value = { ...connection, id: '0197f2a0-0000-7000-8000-0000000002ff' }
    await Promise.resolve()
    expect(keys()).not.toEqual(before)
  })
})

describe('validate', () => {
  const rule = (change: Partial<DraftRule>): DraftRule => ({
    key: 1,
    titleWord: '',
    private: false,
    allDay: false,
    weekend: false,
    action: 'busy',
    ...change,
  })
  const base = { level: 'busy', maxLevel: 'title' } as const

  it('needs a condition for every rule', () => {
    expect(validate({ ...base, rules: [rule({})] }).rules[1]).toBe('connections.errors.conditionRequired')
    expect(validate({ ...base, rules: [rule({ weekend: true })] }).rules).toEqual({})
  })

  it('lets only a rule with a word raise a copy, and not above the highest level', () => {
    expect(validate({ ...base, rules: [rule({ weekend: true, action: 'title' })] }).rules[1]).toBe(
      'connections.errors.raiseNeedsWord',
    )
    expect(validate({ ...base, rules: [rule({ titleWord: 'lunch', action: 'title' })] }).rules).toEqual({})
    expect(validate({ ...base, rules: [rule({ titleWord: 'lunch', action: 'details' })] }).rules[1]).toBe(
      'connections.errors.raiseAboveMax',
    )
  })

  it('lets a rule that does not copy or lowers the level stand', () => {
    const draft = {
      level: 'details',
      maxLevel: 'details',
      rules: [rule({ weekend: true, action: 'skip' }), rule({ key: 2, allDay: true, action: 'busy' })],
    } as const
    expect(validate({ ...draft, rules: [...draft.rules] }).rules).toEqual({})
  })

  it('refuses a highest level below the level', () => {
    expect(validate({ level: 'details', maxLevel: 'busy', rules: [] }).maxLevel).toBe(
      'connections.errors.maxBelowLevel',
    )
  })
})

describe('the request', () => {
  it('has only the conditions that are set', () => {
    expect(
      matchOf({ key: 1, titleWord: ' ', private: true, allDay: false, weekend: true, action: 'skip' }),
    ).toEqual({
      private: true,
      weekend: true,
    })
  })

  it('is the whole state, and is not dirty for an unchanged connection', () => {
    const connection = detail()
    const draft = draftOf(connection)
    expect(requestOf(draft)).toEqual({
      level: 'busy',
      max_level: 'title',
      rules: [
        { id: connection.rules[0]?.id, match: { title_word: 'dentist' }, action: 'skip' },
        { id: connection.rules[1]?.id, match: { title_word: 'lunch' }, action: 'title' },
      ],
    })
    expect(isDirty(draft, connection)).toBe(false)
  })

  it('moves rules without touching the list it is given', () => {
    const rules = draftOf(detail()).rules
    const moved = moveRule(rules, rules[0]?.key ?? 0, 1)
    expect(words(rules)).toEqual(['dentist', 'lunch'])
    expect(words(moved)).toEqual(['lunch', 'dentist'])
  })
})
