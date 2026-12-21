// SPDX-License-Identifier: Elastic-2.0

const tokenPattern = /^[A-Za-z0-9_-]{1,128}$/

/**
 * Reads the token of an invitation or a share from the fragment of the address (`#<token>`).
 * It returns `null` for a fragment that is no token.
 */
export function readFragmentToken(hash: string): string | null {
  const text = hash.startsWith('#') ? hash.slice(1) : hash
  return tokenPattern.test(text) ? text : null
}
