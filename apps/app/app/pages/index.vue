<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// The root of a locale has no content of its own. A person who left a share link to sign in
// comes back here and goes on to the link.
const localePath = useLocalePath()
const pending = import.meta.client ? takePendingShare() : null
await navigateTo(
  pending ? { path: localePath('/shares/accept'), hash: `#${pending}` } : localePath('/calendars'),
  { replace: true },
)
</script>

<template>
  <div />
</template>
