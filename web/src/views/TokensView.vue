<!--
Copyright 2026 Simon Ostendorf
SPDX-License-Identifier: Elastic-2.0
-->

<script setup lang="ts">
// TokensView is where a person mints and revokes the API tokens an MCP client
// signs in with. govue's GovueMcpAccess draws the section. This view owns
// every request and every error. See docs/calbridge-mcp.md.
//
// A token's secret exists in exactly one answer, the one that creates it.
// The view keeps it in one ref, hands it to the component and drops it on
// secret-hidden. It is never written to storage and never put on a row.
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import { isApiError, GovueMcpAccess, GovueNav, GovuePage } from '@ostendorf-cloud/govue'
import type { McpBusy, McpMint, McpProblem, McpToken } from '@ostendorf-cloud/govue'

import { apiClient, csrfToken } from '../api'
import { mcpEndpoint } from '../mcpEndpoint'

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

/** maxTokens is the server's live token cap, maxLiveTokens in
 *  internal/httpapi/tokens.go. */
const maxTokens = 10

/** lifetimes are the days a token may live. The server allows 1 to 365.
 *  The component starts on the middle one of the even list, 30. */
const lifetimes = [7, 30, 90, 365] as const

/** toolNames are the tools of internal/mcp/tools.go, in its order. */
const toolNames = [
  'list_topology',
  'list_connections',
  'list_calendars',
  'list_edges',
  'list_grants',
  'create_edge',
  'update_edge',
  'create_grant',
  'update_grant',
] as const

const scopeNames = ['read', 'write'] as const

const { t } = useI18n()
const router = useRouter()

const navItems = computed(() => [
  { href: '/', label: t('nav.home') },
  { href: '/canvas', label: t('nav.canvas') },
  { href: '/grants', label: t('nav.grants') },
  { href: '/tokens', label: t('nav.tokens'), current: true },
  { href: '/account', label: t('nav.account') },
])

const endpoint = mcpEndpoint()

const tools = computed(() =>
  toolNames.map((name) => ({ name, description: t(`tokens.tools.${name}`) })),
)

const scopes = computed(() =>
  scopeNames.map((name) => ({
    name,
    label: t(`tokens.scopes.${name}.label`),
    description: t(`tokens.scopes.${name}.description`),
  })),
)

const loading = ref(true)
const loadError = ref('')
const tokens = ref<McpToken[]>([])
const busy = ref<McpBusy>()
const problem = ref<McpProblem>()

/** limitReached is true once the owner holds maxTokens live tokens, the count the server
 *  checks a mint against: not revoked and not expired. govue's own doc counts an expired
 *  one too, but CountLiveAPITokens does not, so the form would stay hidden for a mint the
 *  server accepts. */
const limitReached = computed(() => {
  const now = Date.now()
  return (
    tokens.value.filter((token) => !token.revoked && Date.parse(token.expires) > now).length >=
    maxTokens
  )
})

/** secret is the one copy of a freshly minted token. It lives here only. */
const secret = ref('')

/** toToken maps the API's row onto the shape GovueMcpAccess takes. */
function toToken(dto: TokenDto): McpToken {
  return {
    id: dto.id,
    name: dto.name,
    scope: dto.scope,
    created: dto.created_at,
    expires: dto.expires_at,
    revoked: dto.revoked_at,
  }
}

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
    tokens.value = answer.tokens.map(toToken)
  } catch (error) {
    if (await leftForLogin(error)) {
      return
    }
    loadError.value = t('tokens.loadError')
  } finally {
    loading.value = false
  }
}

/** leftForLogin sends an expired session to the login page. */
async function leftForLogin(error: unknown): Promise<boolean> {
  if (isApiError(error) && error.isUnauthenticated) {
    await router.push({ name: 'login' })
    return true
  }
  return false
}

/** problemOf maps an error to the two the component knows. A 409 at the
 *  token cap is `failed` too: the component already shows the limit. */
function problemOf(error: unknown): McpProblem {
  return isApiError(error) && error.status === 429 ? 'rateLimited' : 'failed'
}

async function mint(request: McpMint): Promise<void> {
  busy.value = 'mint'
  problem.value = undefined
  try {
    const minted = await apiClient.post<MintedTokenDto>('/tokens', {
      name: request.name,
      scope: request.scope,
      expires_in_days: request.lifetime,
    })
    const { secret: value, ...row } = minted
    tokens.value = [toToken(row), ...tokens.value]
    secret.value = value
  } catch (error) {
    if (!(await leftForLogin(error))) {
      problem.value = problemOf(error)
    }
  } finally {
    busy.value = undefined
  }
}

async function revoke(id: string): Promise<void> {
  busy.value = 'revoke'
  problem.value = undefined
  try {
    await apiClient.del(`/tokens/${id}`)
    const revoked = new Date().toISOString()
    tokens.value = tokens.value.map((token) => (token.id === id ? { ...token, revoked } : token))
  } catch (error) {
    if (!(await leftForLogin(error))) {
      problem.value = problemOf(error)
    }
  } finally {
    busy.value = undefined
  }
}

function dropSecret(): void {
  secret.value = ''
}
</script>

<template>
  <GovuePage :title="t('tokens.title')" :lead="t('tokens.lead')">
    <GovueNav :items="navItems" :aria-label="t('nav.ariaLabel')" />

    <p v-if="loading">{{ t('tokens.loading') }}</p>

    <p v-else-if="loadError" role="alert" class="text-danger-text">{{ loadError }}</p>

    <p v-else-if="!endpoint" class="text-base text-text">{{ t('tokens.noEndpoint') }}</p>

    <GovueMcpAccess
      v-else
      :endpoint="endpoint"
      :tools="tools"
      :scopes="scopes"
      :tokens="tokens"
      :max-tokens="maxTokens"
      :limit-reached="limitReached"
      :lifetimes="lifetimes"
      :secret="secret"
      :busy="busy"
      :problem="problem"
      @mint="mint"
      @revoke="revoke"
      @secret-hidden="dropSecret"
    />
  </GovuePage>
</template>
