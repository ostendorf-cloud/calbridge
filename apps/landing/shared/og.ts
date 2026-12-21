// SPDX-License-Identifier: Elastic-2.0

// The picture for link previews (Open Graph and Twitter card). One file for each language, in
// public/og, made by `task landing:og-images`. The size is the one the platforms ask for.

export const ogWidth = 1200
export const ogHeight = 630
export const ogDirectory = 'og'

export function ogName(locale: string): string {
  return `og-${locale}.png`
}

/** The path of the picture below the site, without the base path. */
export function ogPath(locale: string): string {
  return `/${ogDirectory}/${ogName(locale)}`
}
