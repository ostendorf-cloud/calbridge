// SPDX-License-Identifier: Elastic-2.0

import { expect, test, type Page } from '@playwright/test'

const article = '/getting-started/what-calbridge-does'
const install = '/getting-started/install-with-helm'
const english = {
  prefix: '',
  menu: 'Change language',
  language: 'English (US)',
  sidebar: 'Documentation',
  breadcrumb: 'Breadcrumb',
  pagination: 'Page navigation',
  section: 'Getting started',
  article: 'What Calbridge does',
  install: 'Install Calbridge with Helm',
}
const german = {
  prefix: '/de-DE',
  menu: 'Sprache wechseln',
  language: 'Deutsch',
  sidebar: 'Dokumentation',
  breadcrumb: 'Navigationspfad',
  pagination: 'Seitennavigation',
  section: 'Erste Schritte',
  article: 'Was Calbridge macht',
  install: 'Calbridge mit Helm installieren',
}

async function hydrated(page: Page) {
  await page.waitForFunction(() => {
    const app = window as Window & { useNuxtApp?: () => { isHydrating: boolean } }
    return app.useNuxtApp?.().isHydrating === false
  })
}

async function switchLanguage(page: Page, from: typeof english, to: typeof english) {
  await page.getByRole('button', { name: from.menu }).click()
  await page.getByRole('menuitem', { name: to.language }).click()
}

function navigation(page: Page, name: string) {
  return page.getByRole('navigation', { name, exact: true })
}

async function checkArticle(page: Page, locale: typeof english) {
  await expect(page).toHaveURL(locale.prefix + article)
  await expect(page.getByRole('heading', { level: 1, name: locale.article })).toBeVisible()
  const sidebar = navigation(page, locale.sidebar)
  await expect(sidebar.getByRole('link', { name: locale.article })).toHaveAttribute(
    'href',
    locale.prefix + article,
  )
  await expect(sidebar.getByRole('link', { name: locale.install })).toHaveAttribute(
    'href',
    locale.prefix + install,
  )
  const trail = navigation(page, locale.breadcrumb)
  await expect(sidebar.getByRole('button', { name: locale.section })).toBeVisible()
  await expect(trail).toContainText(locale.article)
  const next = navigation(page, locale.pagination).getByRole('link', { name: locale.install })
  await expect(next).toHaveAttribute('href', locale.prefix + install)
  return next
}

test('switches the article and navigation in the same window', async ({ page }) => {
  await page.goto(article)
  await hydrated(page)
  const marker = await page.evaluate(() => {
    const value = crypto.randomUUID()
    Object.assign(window, { marker: value })
    return value
  })
  for (const [from, to] of [
    [english, german],
    [german, english],
  ]) {
    await switchLanguage(page, from, to)
    const next = await checkArticle(page, to)
    await expect.poll(() => page.evaluate(() => Reflect.get(window, 'marker'))).toBe(marker)
    await next.click()
    await expect(page).toHaveURL(to.prefix + install)
    const previous = navigation(page, to.pagination).getByRole('link', { name: to.article })
    await expect(previous).toHaveAttribute('href', to.prefix + article)
    await previous.click()
    await expect(page).toHaveURL(to.prefix + article)
  }
})
