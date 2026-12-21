// SPDX-License-Identifier: Elastic-2.0

// The links to the imprint and the privacy policy that the operator sets when the image runs. The
// build writes a placeholder into the public settings of the site, and the file server writes the
// address into the HTML when it starts, so the page a browser or a crawler gets is complete and
// the page the browser renders agrees with it. No value means no link: the footer of duxt shows a
// link for each address it finds.

export interface LegalLinks {
  imprint?: string
  privacyPolicy?: string
}

function link(value: unknown): string | undefined {
  if (typeof value !== 'string' || value.trim() === '') return undefined
  try {
    const url = new URL(value)
    // The address stays as the operator wrote it: the file server swaps the placeholder in the HTML
    // for exactly this text, so a normalized form would differ from the page.
    return url.protocol === 'http:' || url.protocol === 'https:' ? value.trim() : undefined
  } catch {
    return undefined
  }
}

/** Reads the public settings of the site. A bad value is dropped, so no script address becomes a link. */
export function parseLegalLinks(value: unknown): LegalLinks {
  if (typeof value !== 'object' || value === null) return {}
  const source = value as Record<string, unknown>
  const result: LegalLinks = {}
  const imprint = link(source.imprint)
  const privacyPolicy = link(source.privacyPolicy)
  if (imprint !== undefined) result.imprint = imprint
  if (privacyPolicy !== undefined) result.privacyPolicy = privacyPolicy
  return result
}
