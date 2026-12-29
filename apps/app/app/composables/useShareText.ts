// SPDX-License-Identifier: Elastic-2.0

import type { Schemas } from '@calbridge/api-client'

export function useShareText(sources: () => { value: string; label: string }[] | undefined) {
  const { t } = useI18n()
  function who(share: Schemas['Share']) {
    return (share.side === 'offered' ? share.to_email : share.other_name) || t('shares.unnamed')
  }
  function remedy(share: Schemas['Share']) {
    if (share.source_gone && share.side === 'received')
      return share.connected ? t('shares.goneConnected') : t('shares.gone')
    if (!share.error_code) return t('connections.health.needs_attention')
    if (!share.source_calendar_id) return t(`connections.errorShort.${share.error_code}`)
    const source = {
      calendar:
        sources()?.find((c) => c.value === share.source_calendar_id)?.label ?? t('connections.create.source'),
      account: '',
    }
    if (share.source_gone) return t('shares.goneOffered', { calendar: source.calendar })
    const message = errorText({ code: share.error_code, calendar: 'source' }, source, source)
    return t(message.key, message.params)
  }
  return { who, remedy }
}
