import { API_BASE } from '@/lib/api'

/* ════════════════════════════════════════════════
   Client for the versioned API (`/api/v1`, DAN-584).
   v1 has its own error shape:
   `{ error: { code, message, request_id, fields } }`.
   New screens call v1 through this file; the older
   helpers in lib/api.ts stay on the unversioned routes
   until those move over.
   ════════════════════════════════════════════════ */

const V1 = `${API_BASE}/v1`

/** An error answer from v1. `message` is safe to show; `requestId` is what
 *  to quote when reporting a problem. */
export class ApiV1Error extends Error {
  status: number
  code: string
  requestId: string | null

  constructor(
    status: number,
    code: string,
    message: string,
    requestId: string | null,
  ) {
    super(message)
    this.name = 'ApiV1Error'
    this.status = status
    this.code = code
    this.requestId = requestId
  }
}

interface ErrorEnvelope {
  error?: {
    code?: string
    message?: string
    request_id?: string
    fields?: Array<{ field?: string; message?: string }>
  }
}

/** Turns a failed v1 response into an `ApiV1Error`. A validation failure
 *  shows its first field problem, which says more than "validation failed". */
export async function v1Error(res: Response): Promise<ApiV1Error> {
  const requestId = res.headers.get('X-Request-Id')
  let code = 'unknown'
  let message = res.statusText || `Request failed (${res.status})`
  try {
    const body = (await res.json()) as ErrorEnvelope
    if (body.error) {
      code = body.error.code ?? code
      message = body.error.message ?? message
      const first = body.error.fields?.[0]
      if (first?.message) {
        const where = first.field?.replace(/^body\./, '')
        message = where ? `${where}: ${first.message}` : first.message
      }
    }
  } catch {
    // Not JSON (a proxy error page, say): keep the status text.
  }
  if (res.status >= 500 && requestId) {
    message = `${message} (reference ${requestId})`
  }
  return new ApiV1Error(res.status, code, message, requestId)
}

async function v1<T>(
  method: 'GET' | 'POST' | 'PUT' | 'DELETE',
  path: string,
  token: string | null | undefined,
  body?: unknown,
): Promise<T> {
  const headers: Record<string, string> = { Accept: 'application/json' }
  if (body !== undefined) headers['Content-Type'] = 'application/json'
  if (token) headers['Authorization'] = `Bearer ${token}`
  const res = await fetch(`${V1}${path}`, {
    method,
    headers,
    body: body === undefined ? undefined : JSON.stringify(body),
  })
  if (!res.ok) throw await v1Error(res)
  if (res.status === 204) return undefined as T
  return res.json() as Promise<T>
}

/* ──── API tokens ──── */

/** The scopes an account token may hold, in the order the API lists them,
 *  with what each one lets the token do. */
export const TOKEN_SCOPES: Array<{ scope: string; label: string }> = [
  { scope: 'read:cameras', label: 'See cameras, their status and playback' },
  { scope: 'write:cameras', label: 'Add, change, pause and remove cameras' },
  { scope: 'read:locations', label: 'See locations' },
  { scope: 'write:locations', label: 'Add, change and remove locations' },
  { scope: 'read:archive', label: 'See stills and archived photos' },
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
