// SPDX-License-Identifier: Elastic-2.0

import { messageKey } from './message-key'

// The keys are declared with messageKey, so that the i18n check can see them.
const keys: Record<string, string> = {
  'share.offered': messageKey('audit.action.share_offered'),
  'share.accepted': messageKey('audit.action.share_accepted'),
  'share.level_changed': messageKey('audit.action.share_level_changed'),
  'share.ended': messageKey('audit.action.share_ended'),
  'share.expired': messageKey('audit.action.share_expired'),
  'identity.added': messageKey('audit.action.identity_added'),
  'identity.removed': messageKey('audit.action.identity_removed'),
}

/** The actions of the audit entries that have a text of their own. */
export const knownAuditActions: readonly string[] = Object.keys(keys)

/** The message key of the text of an audit entry. Any action the app does not know gets the generic text. */
export function auditMessageKey(action: string): string {
  return Object.hasOwn(keys, action) ? keys[action]! : messageKey('audit.action.other')
}
