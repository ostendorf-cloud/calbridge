// SPDX-License-Identifier: Elastic-2.0

// A correction of the head that the duxt layer writes. It runs on the server and in the browser, so
// the head the crawler reads and the head the browser keeps agree. It leaves every other tag as it is.
//
// The layer writes the Markdown twin of a page (`rel="alternate" type="text/markdown"`) and the
// pointer to `llms.txt` (`rel="describedby"`) as root paths. Below a base path such as /docs they
// would point at the root of the host, so the base path is added.
export default defineNuxtPlugin({
  name: 'head-fixes',
  setup() {
    const base = useRuntimeConfig().app.baseURL.replace(/\/+$/, '')
    injectHead().hooks.hook('tags:resolve', ({ tags }) => {
      for (let index = tags.length - 1; index >= 0; index--) {
        const tag = tags[index]
        if (!tag || tag.tag !== 'link') continue
        const props = tag.props
        const href = props.href
        const twin = props.rel === 'alternate' && props.type === 'text/markdown'
        const pointer = props.rel === 'describedby'
        if (
          base !== '' &&
          (twin || pointer) &&
          typeof href === 'string' &&
          href.startsWith('/') &&
          !href.startsWith(`${base}/`)
        ) {
          props.href = `${base}${href}`
        }
      }
    })
  },
})
