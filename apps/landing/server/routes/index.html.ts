// SPDX-License-Identifier: Elastic-2.0

import brand from '../../shared/brand.json' with { type: 'json' }

export default defineEventHandler((event) => languageStartPage(event, brand.app.name))
