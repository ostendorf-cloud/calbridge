// SPDX-License-Identifier: Elastic-2.0

import type { Schemas } from '@calbridge/api-client'

type Share = Schemas['Share']

/** The shares of one side that belong in one tile. */
export interface SharePerson {
  key: string
  side: Share['side']
  /** The name of the person, or the address while nobody accepted. Empty when the API knows neither. */
  name: string
  /** The address of an offer. The API gives no address of the person who shares with you. */
  email: string | null
  shares: [Share, ...Share[]]
}

/**
 * Groups the shares of one side. Offers go by address, upper and lower case the same. Received
 * shares go by name, the only thing the API gives, so two people with one name share a tile. A
 * received share without a name stands alone.
 */
export function sharePeople(shares: readonly Share[], side: Share['side']): SharePerson[] {
  const people = new Map<string, SharePerson>()
  for (const share of shares) {
    if (share.side !== side) continue
    const email = side === 'offered' ? (share.to_email?.trim() ?? '') : ''
    const own = side === 'offered' ? email.toLowerCase() : share.other_name
    const key = `${side}:${own || share.id}`
    const person = people.get(key)
    if (!person) {
      people.set(key, { key, side, name: share.other_name || email, email: email || null, shares: [share] })
      continue
    }
    person.shares.push(share)
    if (person.name === person.email && share.other_name) person.name = share.other_name
  }
  return [...people.values()]
}

/** The state of a tile: the first that applies to any share of the person. */
export type PersonState = 'trouble' | 'open' | 'source' | 'target' | 'done'

export function personState(person: Pick<SharePerson, 'side' | 'shares'>): PersonState {
  const any = (test: (share: Share) => boolean) => person.shares.some(test)
  if (any((share) => share.trouble || share.source_gone)) return 'trouble'
  if (person.side === 'offered' && any((share) => share.state === 'proposed')) return 'open'
  if (any((share) => !share.bound)) return 'source'
  if (person.side === 'received' && any((share) => !share.connected)) return 'target'
  return 'done'
}

/** The offer of a tile that holds nothing else, which the tile itself can withdraw. */
export function openOfferOf(person: Pick<SharePerson, 'side' | 'shares'>): Share | undefined {
  const [share, ...others] = person.shares
  return person.side === 'offered' && others.length === 0 && share.state === 'proposed' ? share : undefined
}
