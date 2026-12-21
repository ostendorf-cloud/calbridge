// SPDX-License-Identifier: Elastic-2.0

const key = 'calbridge_pending_share'

/**
 * Keeps the token of a share link in this tab while the person signs in. The sign-in ends on the
 * start page, so the token cannot travel in the return address. It stays in `sessionStorage`,
 * which belongs to this tab and ends with it, and `takePendingShare` removes it on first use.
 */
export function keepPendingShare(token: string): void {
  try {
    sessionStorage.setItem(key, token)
  } catch {
    // Without storage the person opens the link again after the sign-in.
  }
}

/** Returns the kept token and forgets it. A value that is no token is dropped. */
export function takePendingShare(): string | null {
  try {
    const token = sessionStorage.getItem(key)
    sessionStorage.removeItem(key)
    return token !== null && /^[A-Za-z0-9_-]{1,128}$/.test(token) ? token : null
  } catch {
    return null
  }
}
