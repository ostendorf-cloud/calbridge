// SPDX-License-Identifier: Elastic-2.0

/** The address that starts a sign-in. The browser opens it, because the answer is a redirect. */
export function signInStartUrl(apiUrl: string, provider: string, invitationToken?: string): string {
  const query = invitationToken ? `?invitation=${encodeURIComponent(invitationToken)}` : ''
  return `${apiUrl}/v1/auth/${encodeURIComponent(provider)}/start${query}`
}
