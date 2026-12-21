// SPDX-License-Identifier: Elastic-2.0

import { describe, expect, it } from 'vitest'
import { flushPromises } from '@vue/test-utils'
import { mountSuspended } from '@nuxt/test-utils/runtime'
import type { Schemas } from '@calbridge/api-client'
import IdentityList from '../../app/components/IdentityList.vue'

const google: Schemas['Identity'] = {
  id: '0197f2a0-0000-7000-8000-000000000001',
  provider: 'google',
  email: 'anna@example.org',
  created_at: '2026-01-02T10:00:00Z',
  last_used_at: '2026-12-20T09:00:00Z',
}
const passkey = (n: number): Schemas['Identity'] => ({
  id: `0197f2a0-0000-7000-8000-00000000010${n}`,
  provider: 'passkey',
  email: '',
  created_at: '2026-03-04T10:00:00Z',
  last_used_at: '2026-12-19T09:00:00Z',
})

const hint = 'Add at least two passkeys'

async function show(items: Schemas['Identity'][], passkeysSupported = true) {
  return mountSuspended(IdentityList, { props: { items, passkeysSupported } })
}

describe('IdentityList', () => {
  it('shows the e-mail of a provider and the dates of a passkey', async () => {
    const view = await show([google, passkey(1)])
    const rows = view.findAll('li')
    expect(rows[0]!.text()).toContain('anna@example.org')
    expect(rows[1]!.text()).toContain('Passkey')
    expect(rows[1]!.text()).toContain('Added')
    expect(rows[1]!.text()).toContain('last used')
  })

  it('has a remove button on a passkey only', async () => {
    const view = await show([google, passkey(1)])
    const rows = view.findAll('li')
    expect(rows[0]!.find('button').exists()).toBe(false)
    expect(rows[1]!.find('button').exists()).toBe(true)
  })

  it.each([
    ['no passkey', [google], true],
    ['one passkey', [google, passkey(1)], true],
    ['two passkeys', [google, passkey(1), passkey(2)], false],
  ])('the hint for %s is shown: %s', async (_name, items, shown) => {
    const view = await show(items)
    expect(view.text().includes(hint)).toBe(shown)
  })

  it('hides the hint and the add button when the browser cannot make passkeys', async () => {
    const view = await show([google], false)
    expect(view.text()).not.toContain(hint)
    expect(view.text()).not.toContain('Add a passkey')
  })

  it('emits add from the button', async () => {
    const view = await show([google])
    const add = view.findAll('button').find((b) => b.text().includes('Add a passkey'))!
    await add.trigger('click')
    expect(view.emitted('add')).toHaveLength(1)
  })

  it('asks before it emits remove', async () => {
    const view = await show([google, passkey(1)])
    await view.findAll('li')[1]!.find('button').trigger('click')
    await flushPromises()
    expect(view.emitted('remove')).toBeUndefined()
    const confirm = [...document.body.querySelectorAll('button')].find(
      (b) => b.textContent?.trim() === 'Remove passkey',
    )!
    confirm.click()
    await flushPromises()
    expect(view.emitted('remove')).toEqual([[passkey(1).id]])
  })
})
