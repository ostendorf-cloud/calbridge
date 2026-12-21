// SPDX-License-Identifier: Elastic-2.0

import { describe, expect, it, vi } from 'vitest'
import { defineComponent } from 'vue'
import { mountSuspended } from '@nuxt/test-utils/runtime'
import { useMutationCache } from '@pinia/colada'

// The app-specific password must not stay in a store: Pinia Colada keeps the variables of every
// mutation in its mutation cache.
describe('connect and replace of an iCloud account', () => {
  it('keep the password out of the mutation cache', async () => {
    const grant = { id: 'g1' }
    const post = vi.fn().mockResolvedValue({ data: grant })
    const put = vi.fn().mockResolvedValue({ data: grant })
    let mutations!: ReturnType<typeof useMutations>
    let entries!: () => unknown[]
    await mountSuspended(
      defineComponent({
        setup() {
          // The test has no API: the two methods the mutations call are fakes.
          Object.assign(useNuxtApp(), { $api: { POST: post, PUT: put } })
          mutations = useMutations()
          const mutationCache = useMutationCache()
          entries = () => mutationCache.getEntries()
          return () => null
        },
      }),
    )
    const credentials = { apple_id: 'anna@icloud.example', app_password: 'abcd-efgh-ijkl-mnop' }
    await mutations.connectICloud(credentials)
    await mutations.replaceICloudCredential('g1', credentials)
    expect(post).toHaveBeenCalledOnce()
    expect(put).toHaveBeenCalledOnce()
    expect(JSON.stringify(entries())).not.toContain('abcd-efgh-ijkl-mnop')
    expect(mutations.iCloudBusy.value).toBe(false)
  })
})
