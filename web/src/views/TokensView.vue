<!--
Copyright 2026 Simon Ostendorf
SPDX-License-Identifier: Elastic-2.0
-->

<script setup lang="ts">
// TokensView is where a person mints and revokes the API tokens an MCP client
// signs in with. See docs/calbridge-mcp.md.
//
// A token's secret exists in exactly one answer, the one that creates it.
// The view keeps it in memory, shows it next to a sentence that says so, and
// drops it when the person dismisses it or leaves the page. It is never
// written to storage and never rendered from the list.
import { computed, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import {
  isApiError,
  GovueButton,
  GovueCard,
  GovueConfirmDialog,
  GovueEmptyState,
  GovueField,
  GovueInput,
  GovueNav,
  GovuePage,
  GovueSelect,
  useForm,
} from '@ostendorf-cloud/govue'
import type { FieldErrors } from '@ostendorf-cloud/govue'

import { apiClient, csrfToken } from '../api'

interface MeResponse {
  csrf_token: string
}

interface TokenDto {
  id: string
  name: string
  scope: 'read' | 'write'
  expires_at: string
  revoked_at: string | null
  created_at: string
}

interface MintedTokenDto extends TokenDto {
  secret: string
}

interface TokensResponse {
  tokens: TokenDto[]
}

const i18n = useI18n()
const { t } = i18n
const router = useRouter()

const navItems = computed(() => [
  { href: '/', label: t('nav.home') },
  { href: '/canvas', label: t('nav.canvas') },
  { href: '/grants', label: t('nav.grants') },
  { href: '/tokens', label: t('nav.tokens'), current: true },
])

const loading = ref(true)
const loadError = ref('')
const tokens = ref<TokenDto[]>([])

/** secret is the one copy of a freshly minted token. It lives here only. */
const secret = ref('')
const secretName = ref('')

onMounted(load)

/** load obtains the CSRF token from GET /api/v1/me first, the same way the
 *  other views do, since a bookmark or a reload reaches this view directly. */
async function load(): Promise<void> {
  loading.value = true
  loadError.value = ''
  try {
    const me = await apiClient.get<MeResponse>('/me')
    csrfToken.value = me.csrf_token
    const answer = await apiClient.get<TokensResponse>('/tokens')
    tokens.value = answer.tokens
  } catch (error) {
    if (isApiError(error) && error.isUnauthenticated) {
      await router.push({ name: 'login' })
      return
    }
    loadError.value = t('tokens.loadError')
  } finally {
    loading.value = false
  }
}

function isRevoked(token: TokenDto): boolean {
  return token.revoked_at !== null
}

function isExpired(token: TokenDto): boolean {
  return new Date(token.expires_at).getTime() <= Date.now()
}

function statusLabel(token: TokenDto): string {
  if (isRevoked(token)) {
    return t('tokens.status.revoked')
  }
  if (isExpired(token)) {
    return t('tokens.status.expired')
  }
  return t('tokens.status.active')
}

function formatDate(value: string): string {
  return new Intl.DateTimeFormat(i18n.locale.value, { dateStyle: 'medium' }).format(new Date(value))
}

const scopeOptions = computed(() => [
  { value: 'read', label: t('tokens.scope.read') },
  { value: 'write', label: t('tokens.scope.write') },
])

const lifetimeOptions = computed(() =>
  [7, 30, 90, 365].map((days) => ({
    value: String(days),
    label: t('tokens.lifetimeDays', { days }),
  })),
)

interface MintFormFields {
  name: string
  scope: string
  days: string
}

const mintForm = useForm<MintFormFields>({
  initial: { name: '', scope: 'read', days: '30' },
  validate: (values) => {
    const errors: FieldErrors<MintFormFields> = {}
    if (values.name.trim() === '') {
      errors.name = t('tokens.form.validation.name')
    }
    if (!values.scope) {
      errors.scope = t('tokens.form.validation.scope')
    }
    if (!values.days) {
      errors.days = t('tokens.form.validation.days')
    }
    return errors
  },
  submit: async (values) => {
    const minted = await apiClient.post<MintedTokenDto>('/tokens', {
      name: values.name.trim(),
      scope: values.scope,
      expires_in_days: Number(values.days),
    })
    const { secret: value, ...row } = minted
    secret.value = value
    secretName.value = row.name
    tokens.value = [row, ...tokens.value]
    mintForm.reset()
  },
})

function dismissSecret(): void {
  secret.value = ''
  secretName.value = ''
}

/* ---- revocation ---- */
const revokeDialogOpen = ref(false)
const revokeError = ref('')
const revokeLoading = ref(false)
const revokeTarget = ref<TokenDto | undefined>(undefined)

watch(revokeDialogOpen, (open) => {
  if (!open) {
    revokeTarget.value = undefined
  }
})

function askRevoke(token: TokenDto): void {
  revokeError.value = ''
  revokeTarget.value = token
  revokeDialogOpen.value = true
}

async function confirmRevoke(): Promise<void> {
  const target = revokeTarget.value
  if (!target) {
    return
  }
  revokeLoading.value = true
  revokeError.value = ''
  try {
    await apiClient.del(`/tokens/${target.id}`)
    tokens.value = tokens.value.map((token) =>
      token.id === target.id ? { ...token, revoked_at: new Date().toISOString() } : token,
    )
    revokeDialogOpen.value = false
  } catch (error) {
    revokeError.value = isApiError(error) ? error.message : t('tokens.unexpectedError')
  } finally {
    revokeLoading.value = false
  }
}
</script>

<template>
  <GovuePage :title="t('tokens.title')" :lead="t('tokens.lead')">
    <GovueNav :items="navItems" :aria-label="t('nav.ariaLabel')" />

    <p v-if="loading">{{ t('tokens.loading') }}</p>

    <p v-else-if="loadError" role="alert" class="text-danger-text">{{ loadError }}</p>

    <template v-else>
      <GovueCard v-if="secret" :title="t('tokens.secret.title', { name: secretName })">
        <div role="status" class="flex flex-col gap-3">
          <p class="text-sm text-text">{{ t('tokens.secret.once') }}</p>
          <code
            data-testid="token-secret"
            class="block break-all rounded-md border border-border bg-surface p-3 text-sm"
            >{{ secret }}</code
          >
          <GovueButton type="button" variant="secondary" @click="dismissSecret">
            {{ t('tokens.secret.dismiss') }}
          </GovueButton>
        </div>
      </GovueCard>

      <GovueCard :title="t('tokens.form.title')">
        <form class="grid gap-4 sm:grid-cols-2" novalidate @submit.prevent="mintForm.handleSubmit">
          <GovueField :label="t('tokens.form.name')" :error="mintForm.errorOf('name')" required>
            <GovueInput v-model="mintForm.values.name" @blur="mintForm.blur('name')" />
          </GovueField>

          <GovueField :label="t('tokens.form.scope')" :error="mintForm.errorOf('scope')" required>
            <GovueSelect v-model="mintForm.values.scope" :options="scopeOptions" />
          </GovueField>

          <GovueField :label="t('tokens.form.days')" :error="mintForm.errorOf('days')" required>
            <GovueSelect v-model="mintForm.values.days" :options="lifetimeOptions" />
          </GovueField>

          <p
            v-if="mintForm.problem.value"
            role="alert"
            class="text-sm text-danger-text sm:col-span-2"
          >
            {{ mintForm.problem.value }}
          </p>

          <GovueButton
            type="submit"
            variant="primary"
            :loading="mintForm.submitting.value"
            class="sm:col-span-2"
          >
            {{ t('tokens.form.submit') }}
          </GovueButton>
        </form>
      </GovueCard>

      <GovueCard :title="t('tokens.list.title')">
        <GovueEmptyState
          v-if="tokens.length === 0"
          :title="t('tokens.list.emptyTitle')"
          :description="t('tokens.list.emptyDescription')"
        />
        <ul v-else class="flex flex-col gap-2">
          <li
            v-for="token in tokens"
            :key="token.id"
            class="flex flex-col gap-2 rounded-md border border-border p-3 sm:flex-row sm:items-center sm:justify-between"
          >
            <div>
              <p class="text-sm font-medium text-text">{{ token.name }}</p>
              <p class="text-sm text-text-muted">
                {{ t(`tokens.scope.${token.scope}`) }} · {{ statusLabel(token) }} ·
                {{ t('tokens.list.expires', { date: formatDate(token.expires_at) }) }}
              </p>
            </div>
            <GovueButton
              v-if="!isRevoked(token)"
              type="button"
              variant="danger"
              @click="askRevoke(token)"
            >
              {{ t('tokens.revoke') }}
            </GovueButton>
          </li>
        </ul>
      </GovueCard>

      <p v-if="revokeError" role="alert" class="text-sm text-danger-text">{{ revokeError }}</p>
    </template>

    <GovueConfirmDialog
      v-model:open="revokeDialogOpen"
      :title="t('tokens.revokeDialog.title')"
      :message="t('tokens.revokeDialog.message')"
      :subject="revokeTarget?.name ?? ''"
      :confirm-label="t('tokens.revokeDialog.confirm')"
      :cancel-label="t('tokens.revokeDialog.cancel')"
      :loading="revokeLoading"
      @confirm="confirmRevoke"
    />
  </GovuePage>
</template>
