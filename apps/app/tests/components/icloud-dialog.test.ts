// SPDX-License-Identifier: Elastic-2.0

import { afterEach, describe, expect, it, vi } from 'vitest'
import { flushPromises } from '@vue/test-utils'
import { mountSuspended } from '@nuxt/test-utils/runtime'
import { ApiError } from '@calbridge/api-client'
import type { Schemas } from '@calbridge/api-client'
import ICloudDialog from '../../app/components/ICloudDialog.vue'

// The dialog is teleported to the body, so the elements are found there by their role and label,
// the way a person using a screen reader finds them.

const grant: Schemas['Grant'] = {
  id: '0197f2a0-0000-7000-8000-000000000013',
  provider: 'icloud',
  email: 'anna@icloud.example',
  status: 'needs_attention',
  status_reason: 'reauthorize',
  poll_interval_seconds: 900,
  created_at: '2026-12-04T09:00:00Z',
  calendars: [],
}

function apiError(status: number, code: Schemas['ErrorCode']) {
  return new ApiError(code, status, code, { type: 'about:blank', title: code, status, code })
}

type Submit = (input: Schemas['ICloudCredentials']) => Promise<Schemas['Grant']>

function field(label: string): HTMLInputElement | HTMLSelectElement {
  const found = [...document.body.querySelectorAll('label')].find((l) => l.textContent?.trim() === label)
  const control = found && document.getElementById(found.htmlFor)
  if (!(control instanceof HTMLInputElement || control instanceof HTMLSelectElement)) {
    throw new Error(`no field with the label ${label}`)
  }
  return control
}

function button(name: string): HTMLButtonElement {
  const found = [...document.body.querySelectorAll('button')].find((b) => b.textContent?.trim() === name)
  if (!found) throw new Error(`no button ${name}`)
  return found
}

async function type(label: string, value: string) {
  const control = field(label)
  control.value = value
  control.dispatchEvent(new Event('input', { bubbles: true }))
  await flushPromises()
}

async function press(name: string) {
  button(name).click()
  await flushPromises()
}

async function show(submit: Submit, withGrant: Schemas['Grant'] | null = null) {
  return mountSuspended(ICloudDialog, {
    props: { open: true, grant: withGrant, submit },
    attachTo: document.body,
  })
}

const alert = () => document.body.querySelector('[role="alert"]')
const fieldErrors = () => document.body.querySelectorAll('[aria-invalid="true"]')

afterEach(() => {
  document.body.innerHTML = ''
})

describe('connect mode', () => {
  it('shows two field errors for an empty submit and sends nothing', async () => {
    const submit = vi.fn<Submit>()
    await show(submit)
    await press('Connect')
    expect(fieldErrors()).toHaveLength(2)
    expect(submit).not.toHaveBeenCalled()
  })

  it('refuses an Apple ID that is no e-mail address and a password that is too long', async () => {
    const submit = vi.fn<Submit>()
    await show(submit)
    await type('Apple ID', 'anna')
    await type('App-specific password', 'x'.repeat(129))
    await press('Connect')
    expect(fieldErrors()).toHaveLength(2)
    expect(submit).not.toHaveBeenCalled()
  })

  it('sends the Apple ID, the password and the interval of 15 minutes', async () => {
    const submit = vi.fn<Submit>().mockResolvedValue(grant)
    const wrapper = await show(submit)
    await type('Apple ID', ' anna@icloud.example ')
    await type('App-specific password', 'abcd-efgh-ijkl-mnop')
    await press('Connect')
    expect(submit).toHaveBeenCalledExactlyOnceWith({
      apple_id: 'anna@icloud.example',
      app_password: 'abcd-efgh-ijkl-mnop',
      poll_interval_seconds: 900,
    })
    expect(wrapper.emitted('connected')).toEqual([[grant]])
    expect(wrapper.emitted('update:open')).toEqual([[false]])
  })

  it('has a password field the browser does not fill or keep, and the help link of the language', async () => {
    await show(vi.fn<Submit>())
    const password = field('App-specific password')
    expect(password.getAttribute('type')).toBe('password')
    expect(password.getAttribute('autocomplete')).toBe('new-password')
    const link = [...document.body.querySelectorAll('a')].find(
      (a) => a.textContent?.trim() === 'How Apple explains app-specific passwords',
    )
    expect(link?.getAttribute('href')).toBe('https://support.apple.com/en-us/102654')
    expect(link?.getAttribute('target')).toBe('_blank')
    expect(link?.getAttribute('rel')).toBe('noopener noreferrer')
  })
})

describe('replace mode', () => {
  it('fixes the Apple ID to the account, has no interval and sends the new password', async () => {
    const submit = vi.fn<Submit>().mockResolvedValue({ ...grant, status: 'ok', status_reason: null })
    const wrapper = await show(submit, grant)
    const appleId = field('Apple ID')
    expect(appleId.value).toBe('anna@icloud.example')
    expect(appleId.hasAttribute('readonly')).toBe(true)
    expect(
      [...document.body.querySelectorAll('label')].some((l) => l.textContent?.trim() === 'Read every'),
    ).toBe(false)
    await type('App-specific password', 'wxyz-wxyz-wxyz-wxyz')
    await press('Replace password')
    expect(submit).toHaveBeenCalledExactlyOnceWith({
      apple_id: 'anna@icloud.example',
      app_password: 'wxyz-wxyz-wxyz-wxyz',
    })
    expect(wrapper.emitted('replaced')).toHaveLength(1)
  })
})

describe('a failed request', () => {
  it('shows the message, keeps the Apple ID and empties the password', async () => {
    const submit = vi.fn<Submit>().mockRejectedValue(apiError(422, 'icloud_credential_rejected'))
    const wrapper = await show(submit)
    await type('Apple ID', 'anna@icloud.example')
    await type('App-specific password', 'abcd-efgh-ijkl-mnop')
    await press('Connect')
    expect(alert()?.textContent).toContain('iCloud did not accept the Apple ID or the app-specific password.')
    expect(field('Apple ID').value).toBe('anna@icloud.example')
    expect(field('App-specific password').value).toBe('')
    expect(wrapper.emitted('connected')).toBeUndefined()
  })

  it('says in the words of iCloud that it did not answer', async () => {
    const submit = vi.fn<Submit>().mockRejectedValue(apiError(502, 'provider_unavailable'))
    await show(submit)
    await type('Apple ID', 'anna@icloud.example')
    await type('App-specific password', 'abcd-efgh-ijkl-mnop')
    await press('Connect')
    expect(alert()?.textContent).toContain('iCloud did not answer. Try again in a few minutes.')
  })
})
