// SPDX-License-Identifier: Elastic-2.0

import { describe, expect, it } from 'vitest'
import { checkCopy } from '../scripts/i18n-check-lib'

describe('product copy', () => {
  const check = (text: string) => checkCopy({ name: 'de-DE', messages: { 'hero.title': text } })
  it.each([
    'calbridge.',
    'Use calbridge!',
    'calbridge-Konto',
    'calbridges Kopien',
    'calbridgekonto',
    'Google/calbridge',
    'iCloud/calbridge sync',
    'https://calbridge.de and calbridge',
    '`calbridge` starts calbridge',
  ])('reports %s', (text) => {
    expect(check(text)).toMatchObject([{ where: 'de-DE: hero.title' }])
  })
  it.each([
    "@:{'app.name'}-Konto",
    'Calbridge.',
    '`calbridge`',
    '__Host-calbridge_session',
    'calbridge_pending_share',
    '@calbridge/theme',
    'ostendorf-cloud/calbridge',
    'github.com/ostendorf-cloud/calbridge/internal/share',
    'https://github.com/ostendorf-cloud/calbridge/blob/main/LICENSE',
    'info@calbridge.de',
    'Source available',
    'promise multitasking',
    'Copies are built from the source calendar',
    'Kopien aus den Quellen erstellen',
    'Events are built. Copies come from the source calendar',
    'Build a connection. Read the source code.',
    'Quellcode ansehen. Verbindung erstellen.',
  ])('allows %s', (text) => {
    expect(check(text)).toEqual([])
  })

  it.each([
    'Mise',
    '`task build`',
    'task',
    '`mise install`',
    'Build Calbridge from source',
    'Compile from the source code',
    'Building the source code',
    'Quellcode selbst kompilieren',
    'Kompilieren des Quellcodes',
    'aus dem Quellcode gebaute Version',
    'Aus dem Quellcode bauen',
    'Kompiliere Calbridge aus dem Quelltext',
  ])('rejects %s', (text) => {
    expect(check(text)).toHaveLength(1)
  })
})
