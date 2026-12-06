<!--
Copyright 2026 Simon Ostendorf
SPDX-License-Identifier: Elastic-2.0
-->

<script setup lang="ts">
// AccountView is where a person links and unlinks the sign-in providers of
// their account. govue's GovueAccountView draws the page and owns its
// requests: the info, the link start and the unlink, which asks for the
// current password. The server mounts only the OIDC control, so the password,
// email and delete sections stay off.
//
// The provider sends the browser back to /account?link=done or
// ?link=failed. GovueOidcLink reads that itself and shows the note.
//
// Like the other signed-in views, this one proves the session with
// GET /api/v1/me first. That call also hands back the request protector token
// the account page's unsafe requests need.
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import { GovueAccountView, GovueNav, GovuePage, isApiError } from '@ostendorf-cloud/govue'

import { apiClient, csrfToken } from '../api'

interface MeResponse {
  csrf_token: string
}

const { t } = useI18n()
const router = useRouter()

const navItems = computed(() => [
  { href: '/', label: t('nav.home') },
  { href: '/canvas', label: t('nav.canvas') },
  { href: '/grants', label: t('nav.grants') },
  { href: '/tokens', label: t('nav.tokens') },
  { href: '/account', label: t('nav.account'), current: true },
])

const loading = ref(true)
const loadError = ref('')

onMounted(async () => {
  try {
    const me = await apiClient.get<MeResponse>('/me')
    csrfToken.value = me.csrf_token
  } catch (error) {
    if (isApiError(error) && error.isUnauthenticated) {
      // Stay on the loading text: the account page must not mount and ask
      // for its info with a session that is gone.
      await router.push({ name: 'login' })
      return
    }
    loadError.value = t('account.loadError')
  }
  loading.value = false
})
</script>

<template>
  <GovuePage :title="t('account.title')" :lead="t('account.lead')">
    <GovueNav :items="navItems" :aria-label="t('nav.ariaLabel')" />

    <p v-if="loading">{{ t('account.loading') }}</p>

    <p v-else-if="loadError" role="alert" class="text-danger-text">{{ loadError }}</p>

    <GovueAccountView v-else :client="apiClient" />
  </GovuePage>
</template>
