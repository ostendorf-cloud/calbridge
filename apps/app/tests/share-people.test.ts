// SPDX-License-Identifier: Elastic-2.0

import { describe, expect, it } from 'vitest'
import type { Schemas } from '@calbridge/api-client'
import { makeOpenOffers } from '../mock-api/fixtures'
import { initialsOf } from '../app/utils/initials'
import {
  acceptedByDifferentNames,
  endCalendarText,
  openOfferOf,
  personState,
  sharePeople,
} from '../app/utils/share-people'

type Share = Schemas['Share']
const share = (id: string, over: Partial<Share>): Share => ({ ...makeOpenOffers()[0]!, id, ...over })
const offered = (id: string, to_email: string, over: Partial<Share> = {}) => share(id, { to_email, ...over })
const accepted = { state: 'accepted', bound: true } as const
const received = (id: string, other_name: string, over: Partial<Share> = {}) =>
  share(id, { side: 'received', to_email: undefined, other_name, ...accepted, ...over })
const ids = (people: ReturnType<typeof sharePeople>) => people.map((p) => p.shares.map((s) => s.id))

describe('sharePeople', () => {
  it('puts offers to one address in one tile, whatever the case', () => {
    const people = sharePeople(
      [offered('1', 'Ben@Example.org'), offered('2', 'lee@example.org'), offered('3', 'ben@example.org')],
      'offered',
    )
    expect(ids(people)).toEqual([['1', '3'], ['2']])
    expect(people[0]).toMatchObject({ name: 'Ben@Example.org', email: 'Ben@Example.org' })
  })

  it('takes the name of a person who accepted one of two offers', () => {
    const [person, ...others] = sharePeople(
      [
        offered('1', 'ben@example.org'),
        offered('2', 'ben@example.org', { ...accepted, other_name: 'Ben Beispiel' }),
      ],
      'offered',
    )
    expect(others).toEqual([])
    expect(person).toMatchObject({ name: 'Ben Beispiel', email: 'ben@example.org' })
    expect(personState(person!)).toBe('open')
    expect(openOfferOf(person!)).toBeUndefined()
  })

  it('puts received shares of one name together and gives no address', () => {
    const people = sharePeople(
      [received('1', 'Alex'), received('2', 'Alex'), offered('3', 'a@example.org')],
      'received',
    )
    expect(ids(people)).toEqual([['1', '2']])
    expect(people[0]).toMatchObject({ name: 'Alex', email: null })
  })

  it('leaves every received share without a name alone', () => {
    expect(ids(sharePeople([received('1', ''), received('2', '')], 'received'))).toEqual([['1'], ['2']])
  })
})

describe('personState', () => {
  const state = (...shares: [Share, ...Share[]]) => personState({ side: shares[0].side, shares })
  it('takes the first state that applies to an offer', () => {
    const done = offered('1', 'b@example.org', accepted)
    const open = offered('2', 'b@example.org')
    expect(state(done)).toBe('done')
    expect(state(done, { ...done, bound: false })).toBe('source')
    expect(state(done, { ...done, bound: false }, open)).toBe('open')
    expect(state(open, { ...done, trouble: true })).toBe('trouble')
  })
  it('takes the first state that applies to a received share', () => {
    const done = received('1', 'Alex', { connected: true })
    expect(state(done)).toBe('done')
    expect(state(done, { ...done, connected: false })).toBe('target')
    expect(state(done, { ...done, connected: false }, { ...done, bound: false })).toBe('source')
    expect(state(done, { ...done, source_gone: true })).toBe('trouble')
  })
})

describe('openOfferOf', () => {
  it('is the one open offer of a tile', () => {
    const open = offered('1', 'b@example.org')
    expect(openOfferOf({ side: 'offered', shares: [open] })?.id).toBe('1')
    expect(openOfferOf({ side: 'offered', shares: [{ ...open, ...accepted }] })).toBeUndefined()
    expect(openOfferOf({ side: 'received', shares: [received('1', 'Alex')] })).toBeUndefined()
  })
})

describe('acceptedByDifferentNames', () => {
  const to = 'team@example.org'
  const named = (id: string, other_name: string) => offered(id, to, { ...accepted, other_name })
  it.each<[string, [Share, ...Share[]], boolean]>([
    ['different names', [named('1', 'Ben'), named('2', 'Cem')], true],
    ['different names beside an open offer', [offered('1', to), named('2', 'Ben'), named('3', 'Cem')], true],
    ['one name twice', [named('1', 'Ben'), named('2', ' Ben ')], false],
    ['a blank name', [named('1', 'Ben'), named('2', '  ')], false],
    ['one accepted and one open offer', [named('1', 'Ben'), offered('2', to)], false],
    [
      'a name on an offer nobody accepted',
      [named('1', 'Ben'), offered('2', to, { other_name: 'Cem' })],
      false,
    ],
    ['received shares', [received('1', 'Ben'), received('2', 'Cem')], false],
  ])('%s', (_, shares, differ) => {
    expect(acceptedByDifferentNames({ side: shares[0].side, shares })).toBe(differ)
  })

  it('looks at each address alone', () => {
    const people = sharePeople(
      [named('1', 'Ben'), offered('2', 'lee@example.org', { ...accepted, other_name: 'Cem' })],
      'offered',
    )
    expect(people.map(acceptedByDifferentNames)).toEqual([false, false])
  })
})

describe('endCalendarText', () => {
  const calendar = { name: 'Home', account: 'anna@example.org' }
  const params = { calendar: 'Home', account: 'anna@example.org' }
  it('names the source of an offer and the target of a received share', () => {
    expect(endCalendarText('offered', calendar)).toEqual({ key: 'end.source', params })
    expect(endCalendarText('received', calendar)).toEqual({ key: 'end.target', params })
  })
  it('says nothing about a calendar it does not know', () => {
    expect(endCalendarText('offered', undefined)).toBeUndefined()
    expect(endCalendarText('received', undefined)).toBeUndefined()
  })
})

describe('initialsOf', () => {
  it.each([
    ['Sam Muster', 'SM'],
    ['jo@example.net', 'JO'],
    ['ana.bell@example.net', 'AB'],
    ['Örn', 'ÖR'],
    ['X', 'X'],
    ['', ''],
  ])('%s gives %s', (name, letters) => {
    expect(initialsOf(name)).toBe(letters)
  })
})
