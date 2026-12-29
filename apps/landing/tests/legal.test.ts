// SPDX-License-Identifier: Elastic-2.0

import { describe, expect, it } from 'vitest'
import { browserStorage, privacySections } from '../app/legal/text'

// The German text is the binding one, so the English one has to say the same: the same sections and
// paragraphs with the same names of cookies and of what the browser stores.
const names = (paragraphs: readonly string[]) =>
  paragraphs.map((text) =>
    [...text.matchAll(/[„"]((?:__Host-|calbridge_|duxt|nuxt|content_|sidebar_|ui-)[A-Za-z0-9_:-]*)[“"]/g)]
      .map((match) => match[1])
      .sort(),
  )
const german = privacySections['de-DE']
const english = privacySections['en-US']

describe('the own text of the privacy page', () => {
  it('has the sections of this product in both languages', () => {
    expect(german.map((section) => section.id)).toEqual([
      'scope',
      'account',
      'sign-in',
      'calendars',
      'copies',
      'providers',
      'shares',
      'third-parties',
      'activity',
      'deletion',
      'backups-and-logs',
      'cookies',
    ])
    expect(english.map((section) => section.id)).toEqual(german.map((section) => section.id))
  })

  it.each([
    {
      locale: 'de-DE',
      sections: german,
      missing: 'erstmals fehlte',
      retained: 'bleiben die Kopien, bis Sie handeln',
    },
    {
      locale: 'en-US',
      sections: english,
      missing: 'first went missing',
      retained: 'copies stay until you act',
    },
  ])('explains missing calendars and retained copies in $locale', ({ sections, missing, retained }) => {
    expect(sections.find((section) => section.id === 'calendars')?.paragraphs.join(' ')).toContain(missing)
    expect(sections.find((section) => section.id === 'copies')?.paragraphs.join(' ')).toContain(retained)
  })

  it('describes private pictures, export and erasure in both languages', () => {
    for (const [sections, words] of [
      [german, ['Nur Sie', 'JPEG', 'Export', 'löschen']],
      [english, ['Only you', 'JPEG', 'export', 'delete']],
    ] as const) {
      const account = sections.find((s) => s.id === 'account')?.paragraphs.join(' ')
      for (const word of words) expect(account).toContain(word)
    }
  })

  it('has the same paragraphs and names in each section', () => {
    for (const [index, section] of german.entries()) {
      expect(english[index]!.paragraphs, section.id).toHaveLength(section.paragraphs.length)
      expect(names(english[index]!.paragraphs), section.id).toEqual(names(section.paragraphs))
    }
    expect(names(german.flatMap((section) => section.paragraphs)).flat()).toHaveLength(9)
  })

  it('has the same paragraphs and names on the browser storage', () => {
    expect(browserStorage['en-US']).toHaveLength(browserStorage['de-DE'].length)
    expect(names(browserStorage['en-US'])).toEqual(names(browserStorage['de-DE']))
    expect(names(browserStorage['de-DE']).flat()).toHaveLength(6)
  })
})
