// SPDX-License-Identifier: Elastic-2.0

import assert from 'node:assert/strict'
import { mkdir, mkdtemp, readFile, readdir, rm, writeFile } from 'node:fs/promises'
import { tmpdir } from 'node:os'
import { dirname, join } from 'node:path'
import { test } from 'node:test'
import { addDefaultLocaleRedirects } from '../build/default-locale.ts'

for (const base of ['/', '/nested/docs/']) {
  test(`redirects only published English routes below ${base}`, async (t) => {
    const root = await mkdtemp(join(tmpdir(), 'docs-'))
    t.after(() => rm(root, { recursive: true, force: true }))
    const routes = ['', 'guide', 'guide/page', 'api/accounts', 'guide/a&b']
    const excluded = [
      'de-DE/index.html',
      'de-DE/guide/page/index.html',
      'en-US/existing/index.html',
      'existing/index.html',
      '_nuxt/index.html',
      'assets/example/index.html',
      '404/index.html',
      '200.html',
      '404.html',
      '500.html',
      'guide/page/_payload.json',
    ]
    const files = [...routes.map((route) => join(route, 'index.html')), ...excluded]
    for (const file of files) {
      await mkdir(dirname(join(root, file)), { recursive: true })
      await writeFile(join(root, file), file)
    }

    await addDefaultLocaleRedirects(root, base)
    await addDefaultLocaleRedirects(root, base)
    for (const file of files) assert.equal(await readFile(join(root, file), 'utf8'), file)
    const aliases = (await readdir(join(root, 'en-US'), { recursive: true })).filter((file) =>
      file.endsWith('.html'),
    )
    assert.equal(aliases.length, routes.length + 1)
    for (const route of routes) {
      const html = await readFile(join(root, 'en-US', route, 'index.html'), 'utf8')
      assert.doesNotMatch(html, /<script/i)
      assert.equal(
        /http-equiv="refresh" content="0;url=([^"]+)"/.exec(html)?.[1],
        base + route.replaceAll('&', '%26'),
      )
    }
  })
}

test('keeps the base through both targets of a Duxt folder redirect', async (t) => {
  const root = await mkdtemp(join(tmpdir(), 'docs-'))
  t.after(() => rm(root, { recursive: true, force: true }))
  const redirect = (url: string) =>
    `<!DOCTYPE html><html><head><script>location.replace("${url}"+location.search+location.hash)</script><meta http-equiv="refresh" content="0; url=${url}"></head></html>`
  for (const prefix of ['', 'de-DE/']) {
    const folder = join(root, prefix, 'guide')
    await mkdir(folder, { recursive: true })
    await writeFile(join(folder, 'index.html'), redirect(`/${prefix}guide/start`))
  }
  await addDefaultLocaleRedirects(root, '/__ss_base__/')
  await addDefaultLocaleRedirects(root, '/__ss_base__/')

  for (const prefix of ['', 'de-DE/']) {
    const html = await readFile(join(root, prefix, 'guide/index.html'), 'utf8')
    assert.equal(html, redirect(`/__ss_base__/${prefix}guide/start`))
  }
})
