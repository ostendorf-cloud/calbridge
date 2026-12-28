// SPDX-License-Identifier: Elastic-2.0

import { describe, expect, it } from 'vitest'
import { auditMessageKey, knownAuditActions } from '../app/utils/audit-action'
import en from '../i18n/locales/en-US.json'

describe('the message of an audit action', () => {
  it('has a key for every known action', () => {
    expect(knownAuditActions).toEqual([
      'share.offered',
      'share.accepted',
      'share.level_changed',
      'share.bound',
      'share.connected',
      'share.ended',
      'share.expired',
      'identity.added',
      'identity.removed',
      'identity.passkey_counter_rejected',
    ])
    for (const action of knownAuditActions) {
      const base = `audit.action.${action.replace('.', '_')}`
      expect(auditMessageKey(action, true)).toBe(`${base}.you`)
      expect(auditMessageKey(action, false)).toBe(`${base}.other`)
      for (const side of ['you', 'other']) {
        const [group, name] = [base.split('.')[2]!, side]
        expect(en.audit.action).toHaveProperty([group, name])
      }
    }
  })

  it('has the generic key for an unknown action', () => {
    for (const action of ['share.paused', '', 'constructor', 'toString', '__proto__']) {
      for (const byYou of [true, false]) expect(auditMessageKey(action, byYou)).toBe('audit.action.other')
    }
  })
})
