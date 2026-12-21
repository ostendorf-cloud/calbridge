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
      'share.ended',
      'share.expired',
      'identity.added',
      'identity.removed',
    ])
    for (const action of knownAuditActions) {
      const key = auditMessageKey(action)
      expect(key).toBe(`audit.action.${action.replace('.', '_')}`)
      expect(en.audit.action).toHaveProperty(key.slice('audit.action.'.length))
    }
  })

  it('has the generic key for an unknown action', () => {
    for (const action of ['share.paused', '', 'constructor', 'toString', '__proto__']) {
      expect(auditMessageKey(action)).toBe('audit.action.other')
    }
  })
})
