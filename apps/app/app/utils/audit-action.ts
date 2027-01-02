// SPDX-License-Identifier: Elastic-2.0

import { messageKey } from './message-key'

// The keys are declared with messageKey, so that the i18n check can see them. Each action has one
// sentence for what the person did and one for what the other side did.
const keys: Record<string, { you: string; other: string }> = {
  'share.offered': {
    you: messageKey('audit.action.share_offered.you'),
    other: messageKey('audit.action.share_offered.other'),
  },
  'share.accepted': {
    you: messageKey('audit.action.share_accepted.you'),
    other: messageKey('audit.action.share_accepted.other'),
  },
  'share.level_changed': {
    you: messageKey('audit.action.share_level_changed.you'),
    other: messageKey('audit.action.share_level_changed.other'),
  },
  'share.bound': {
    you: messageKey('audit.action.share_bound.you'),
    other: messageKey('audit.action.share_bound.other'),
  },
  'share.connected': {
    you: messageKey('audit.action.share_connected.you'),
    other: messageKey('audit.action.share_connected.other'),
  },
  'share.ended': {
    you: messageKey('audit.action.share_ended.you'),
    other: messageKey('audit.action.share_ended.other'),
  },
  'share.expired': {
    you: messageKey('audit.action.share_expired.you'),
    other: messageKey('audit.action.share_expired.other'),
  },
  'identity.added': {
    you: messageKey('audit.action.identity_added.you'),
    other: messageKey('audit.action.identity_added.other'),
  },
  'identity.removed': {
    you: messageKey('audit.action.identity_removed.you'),
    other: messageKey('audit.action.identity_removed.other'),
  },
  'identity.passkey_counter_rejected': {
    you: messageKey('audit.action.identity_passkey_counter_rejected.you'),
    other: messageKey('audit.action.identity_passkey_counter_rejected.other'),
  },
}

const generic = messageKey('audit.action.other')

/** The actions of the audit entries that have a text of their own. */
export const knownAuditActions: readonly string[] = Object.keys(keys)

/**
 * The message key that stands in for a person without a name. German declines it, so the form
 * depends on the sentence of `auditMessageKey`.
 */
export function someoneKey(action: string, byYou: boolean): string {
  if (action === 'share.expired' && byYou) return messageKey('audit.someoneTo')
  return byYou || action === 'share.expired' ? messageKey('audit.someoneWith') : messageKey('audit.someone')
}

/** The message key of the text of an audit entry. Any action the app does not know gets the generic text. */
export function auditMessageKey(action: string, byYou: boolean): string {
  if (!Object.hasOwn(keys, action)) return generic
  const entry = keys[action]!
  return byYou ? entry.you : entry.other
}
