// SPDX-License-Identifier: Elastic-2.0

import { expect, it } from 'vitest'
import { defineComponent, h } from 'vue'
import { mountSuspended } from '@nuxt/test-utils/runtime'
import LegalLinks from '../../app/components/LegalLinks.vue'

it('keeps the build visible when the legal row has no destinations', async () => {
  const wrapper = await mountSuspended(
    defineComponent({
      setup() {
        Object.assign(useNuxtApp(), { $settings: { imprint_url: '', privacy_url: '' } })
        return () => h(LegalLinks)
      },
    }),
  )
  expect(wrapper.findAll('a')).toHaveLength(0)
  expect(wrapper.get('[aria-hidden="true"]').text()).toBe('dev')
  expect(wrapper.get('.sr-only').text()).toBe('Development build dev')
})
