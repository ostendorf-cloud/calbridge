// SPDX-License-Identifier: Elastic-2.0

import { ApiError } from '@calbridge/api-client'

/**
 * The text for a failed request: the message of its error code, and for `share_limit_reached`
 * the name of the limit that stopped it.
 */
export function useFailureText() {
  const { t } = useI18n()
  return (error: unknown): string => {
    if (error instanceof ApiError) {
      if (error.code === 'share_limit_reached' && error.problem?.limit) {
        return t(`errors.limit.${error.problem.limit}`)
      }
      return t(errorMessageKey(error.code))
    }
    return t('errors.network')
  }
}
