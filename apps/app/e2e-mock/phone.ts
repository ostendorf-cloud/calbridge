// SPDX-License-Identifier: Elastic-2.0

import { expect, type Locator } from '@playwright/test'

export async function expectPhoneTarget(control: Locator) {
  await expect(control).toBeVisible()
  await expect
    .poll(async () => {
      const box = await control.boundingBox()
      return box ? Math.min(box.width, box.height) : 0
    })
    .toBeGreaterThanOrEqual(44)
}
