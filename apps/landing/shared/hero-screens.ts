// SPDX-License-Identifier: Elastic-2.0

// The screenshots of the hero, in public/screens, made by `task landing:hero-screenshots`. The
// script and the component read the sizes from here, so the width and height attributes of the
// images always match the files.

export const heroWidths = [1440, 360] as const
export type HeroWidth = (typeof heroWidths)[number]

export const heroModes = ['light', 'dark'] as const
export type HeroMode = (typeof heroModes)[number]

export const heroDirectory = 'screens'

/** The viewport of the capture and the device scale of each width. 360 is taken at scale 2, to stay sharp on phones. */
export const heroViewports: Record<HeroWidth, { width: number; height: number; scale: number }> = {
  1440: { width: 1440, height: 900, scale: 1 },
  360: { width: 360, height: 720, scale: 2 },
}

export function heroScreenName(locale: string, mode: HeroMode, width: HeroWidth): string {
  return `hero-${locale}-${mode}-${width}.webp`
}

/** The path of a screenshot below the site, without the base path. */
export function heroScreenPath(locale: string, mode: HeroMode, width: HeroWidth): string {
  return `/${heroDirectory}/${heroScreenName(locale, mode, width)}`
}

/** The size of the file in pixels: the viewport times the device scale. */
export function heroScreenSize(width: HeroWidth): { width: number; height: number } {
  const { width: w, height: h, scale } = heroViewports[width]
  return { width: w * scale, height: h * scale }
}
