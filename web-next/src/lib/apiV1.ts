import { v1 } from '@/lib/v1/http'

export { ApiV1Error, v1Error } from '@/lib/v1/http'

/* ════════════════════════════════════════════════
   Client for the versioned API (`/api/v1`, DAN-584).
   v1 has its own error shape:
   `{ error: { code, message, request_id, fields } }`.
   API tokens and the API-access switch live here; the
   rest of the app's calls are in lib/api.ts. Both use
   the transport in lib/v1/http.ts.
   ════════════════════════════════════════════════ */

/* ──── API tokens ──── */

/** The scopes an account token may hold, in the order the API lists them,
 *  with what each one lets the token do. */
export const TOKEN_SCOPES: Array<{ scope: string; label: string }> = [
  { scope: 'read:cameras', label: 'See cameras, their status and playback' },
  { scope: 'write:cameras', label: 'Add, change, pause and remove cameras' },
  { scope: 'read:locations', label: 'See locations' },
  { scope: 'write:locations', label: 'Add, change and remove locations' },
  { scope: 'read:archive', label: 'See stills and archived photos' },
  {
    scope: 'read:weather',
    label: 'See weather, lightning and alerts at locations',
  },
  { scope: 'read:members', label: 'See members and invites' },
  { scope: 'write:members', label: 'Invite, change and remove members' },
  { scope: 'read:tokens', label: 'See this list of tokens (never the tokens)' },
  { scope: 'read:webhooks', label: 'See webhook subscriptions' },
  { scope: 'write:webhooks', label: 'Change webhook subscriptions' },
]

export type ApiTokenStatus = 'active' | 'expired' | 'revoked'

/** One account API token as the API shows it: never the token itself. */
export interface ApiToken {
  id: number
  name: string
  /** The first characters of the token, to tell tokens apart. */
  hint: string
  scopes: Array<string>
  status: ApiTokenStatus
  created_by: string
  created_at: string
  expires_at?: string
  last_used_at?: string
  revoked_at?: string
}

/** `POST …/tokens` — `token` is returned this once only. */
export interface CreatedApiToken extends ApiToken {
  token: string
}

export interface ApiTokenInput {
  name: string
  scopes: Array<string>
  /** ISO 8601; leave out for a token that does not expire. */
  expires_at?: string
}

/** `GET /v1/accounts/{id}/api-access` — whether the account's plan includes
 *  the API. Any member may read it. */
export async function fetchApiAccess(
  accountId: number,
  token?: string | null,
): Promise<boolean> {
  const res = await v1<{ enabled: boolean }>(
    'GET',
    `/accounts/${accountId}/api-access`,
    token,
  )
  return res.enabled
}

/** `PUT /v1/accounts/{id}/api-access` — NationCam staff only. */
export async function setApiAccess(
  accountId: number,
  enabled: boolean,
  token?: string | null,
): Promise<boolean> {
  const res = await v1<{ enabled: boolean }>(
    'PUT',
    `/accounts/${accountId}/api-access`,
    token,
    { enabled },
  )
  return res.enabled
}

/** `GET /v1/accounts/{id}/tokens` — newest first, revoked ones included. */
export async function fetchApiTokens(
  accountId: number,
  token?: string | null,
): Promise<Array<ApiToken>> {
  const res = await v1<{ data: Array<ApiToken> }>(
    'GET',
    `/accounts/${accountId}/tokens`,
    token,
  )
  return res.data
}

export function createApiToken(
  accountId: number,
  input: ApiTokenInput,
  token?: string | null,
): Promise<CreatedApiToken> {
  return v1<CreatedApiToken>(
    'POST',
    `/accounts/${accountId}/tokens`,
    token,
    input,
  )
}

/** The token stops working at once and cannot be restored. */
export function revokeApiToken(
  accountId: number,
  tokenId: number,
  token?: string | null,
): Promise<void> {
  return v1<void>('DELETE', `/accounts/${accountId}/tokens/${tokenId}`, token)
}
