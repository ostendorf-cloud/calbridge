// SPDX-License-Identifier: Elastic-2.0

// `task landing:hero-screenshots`: takes the screenshots of the hero.
//
// They show the connections view of the built web app (apps/app/.output/public) on its mock API,
// so they need no server, database or provider. It is the real interface with example data. One file
// for each language, color mode and width, as WebP in public/screens. The files are committed. Run it
// again after a visible change to the connections view.
import { spawn } from 'node:child_process'
import { mkdir } from 'node:fs/promises'
import { join } from 'node:path'
import { fileURLToPath } from 'node:url'
import { chromium } from '@playwright/test'
import sharp from 'sharp'
import {
  heroModes,
  heroScreenName,
  heroViewports,
  heroWidths,
  type HeroMode,
  type HeroWidth,
} from '../shared/hero-screens.ts'
import { locales } from '../shared/settings.ts'

const outDir = fileURLToPath(new URL('../public/screens', import.meta.url))
const appDir = fileURLToPath(new URL('../../app', import.meta.url))
const port = 4374
const origin = `http://127.0.0.1:${port}`

async function waitForServer(): Promise<void> {
  for (let attempt = 0; attempt < 100; attempt++) {
    try {
      if ((await fetch(`${origin}/healthz`)).ok) return
    } catch {
      // Not up yet.
    }
    await new Promise((resolve) => setTimeout(resolve, 100))
  }
  throw new Error(`the mock API did not answer on ${origin}`)
}

const server = spawn('node', ['mock-api/server.ts'], {
  cwd: appDir,
  env: { ...process.env, MOCK_API_PORT: String(port), MOCK_STATIC_DIR: '.output/public' },
  stdio: ['ignore', 'inherit', 'inherit'],
})

try {
  await waitForServer()
  await mkdir(outDir, { recursive: true })
  const browser = await chromium.launch()
  try {
    for (const locale of locales) {
      for (const mode of heroModes) {
        for (const width of heroWidths) {
          await capture(browser, locale, mode, width)
        }
      }
    }
  } finally {
    await browser.close()
  }
} finally {
  server.kill()
}

async function capture(
  browser: Awaited<ReturnType<typeof chromium.launch>>,
  locale: string,
  mode: HeroMode,
  width: HeroWidth,
) {
  const reset = await fetch(`${origin}/__mock/reset`, { method: 'POST' })
  if (!reset.ok) throw new Error(`reset of the mock API failed: ${reset.status}`)
  const { width: w, height: h, scale } = heroViewports[width]
  const context = await browser.newContext({
    viewport: { width: w, height: h },
    deviceScaleFactor: scale,
    colorScheme: mode,
    reducedMotion: 'reduce',
    baseURL: origin,
  })
  try {
    const page = await context.newPage()
    // Two minutes after the last sync of the demo data, so a picture does not change with the day.
    await page.clock.setFixedTime('2026-12-21T08:32:00Z')
    // The wide picture shows the graph, the narrow one the tiles.
    await page.goto(`/${locale}/connections${width === 1440 ? '?view=graph' : ''}`)
    if (width === 1440) {
      await page.getByRole('group', { name: /^(Graph of your calendars|Grafik deiner Kalender)/ }).waitFor()
    } else {
      await page.getByRole('list', { name: /^(Connections|Verbindungen)$/ }).waitFor()
    }
    const dark = await page.locator('html').evaluate((html) => html.classList.contains('dark'))
    if (dark !== (mode === 'dark'))
      throw new Error(`${locale} ${mode} ${width}: the color mode did not apply`)
    await page.waitForLoadState('networkidle')
    const png = await page.screenshot({ type: 'png' })
    const target = join(outDir, heroScreenName(locale, mode, width))
    await sharp(png).webp({ quality: 82 }).toFile(target)
    console.log(`hero-screenshots: ${locale} ${mode} ${width} -> ${target}`)
  } finally {
    await context.close()
  }
}
