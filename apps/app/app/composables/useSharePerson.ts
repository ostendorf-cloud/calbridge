// SPDX-License-Identifier: Elastic-2.0

import type { Schemas } from '@calbridge/api-client'

/** A calendar of the account a share can point at: its source, or the target of its connection. */
export interface ShareCalendar {
  name: string
  color: string
  account: string
}

/** The words of the tile and the panel of a person. */
export function useSharePerson() {
  const { t } = useI18n()
  const { formatDay } = useFormat()

  const nameOf = (person: SharePerson) => person.name || t('shares.unnamed')

  /**
   * The line below the name. Received shares are only known to have the same name, so the line counts
   * the calendars and says nothing about one sender.
   */
  function below(person: SharePerson): string {
    if (person.side === 'received') return t('shares.count', person.shares.length)
    if (person.name !== person.email) return person.email ?? ''
    return t('shares.invited', { date: formatDay(person.shares[0].created_at) })
  }

  /** The calendar of one share. A received share never has the name of the sender's calendar. */
  function calendarText(share: Schemas['Share'], calendar?: ShareCalendar): string {
    if (calendar) return calendar.name
    return share.side === 'offered' && !share.bound ? t('shares.noSource') : t('shares.calendar')
  }
  return { nameOf, below, calendarText }
}
