import { useEffect, useId, useState } from 'react'
import { Ban, Check, Copy, KeyRound } from 'lucide-react'
import type { FormMsg } from '@/components/dashboardUi'
import type { ApiToken, ApiTokenStatus, CreatedApiToken } from '@/lib/apiV1'
import {
  ActionBtn,
  CreatePanel,
  DataList,
  FormField,
  FormFooter,
  ModalShell,
  PanelHeader,
  PanelHeaderStatic,
  staggerStyle,
  timeAgo,
  useAutoHide,
} from '@/components/dashboardUi'
import Button, { buttonClasses } from '@/components/Button'
import Panel from '@/components/ui/Panel'
import {
  TOKEN_SCOPES,
  createApiToken,
  fetchApiAccess,
  fetchApiTokens,
  revokeApiToken,
} from '@/lib/apiV1'
import { useAuth } from '@/hooks/useAuth'

/* ════════════════════════════════════════════════
   API Tokens Panel (DAN-584) — an account admin's
   view of the account's API tokens: list, create (the
   token is shown once), revoke. Everything goes
   through /api/v1. API access is part of a paid plan:
   while the account does not have it, the panel says
   so and offers nothing to create.
   ════════════════════════════════════════════════ */

const SUBTITLE =
  'Tokens let your own systems use the NationCam API for this account. A token is a secret for a server: never put one in a web page or an app people download.'

export default function ApiTokensPanel({
  accountId,
  accountName,
}: {
  accountId: number
  accountName: string
}) {
  const { getToken } = useAuth()

  /** null while loading; then whether the account's plan includes the API. */
  const [enabled, setEnabled] = useState<boolean | null>(null)
  const [tokens, setTokens] = useState<Array<ApiToken>>([])
  const [loading, setLoading] = useState(true)
  const [loadError, setLoadError] = useState<string | null>(null)

  const load = async () => {
    try {
      const session = await getToken()
      const on = await fetchApiAccess(accountId, session)
      setEnabled(on)
      // Revoked and expired tokens are still worth seeing when access is
      // off, but the list is only fetched once access exists: an account
      // that never had it has none.
      setTokens(on ? await fetchApiTokens(accountId, session) : [])
      setLoadError(null)
    } catch (err) {
      setLoadError(
        err instanceof Error ? err.message : 'Failed to load API tokens.',
      )
    } finally {
      setLoading(false)
    }
  }

  useEffect(() => {
    load()
  }, [accountId])

  const [rowMsg, setRowMsg] = useState<FormMsg>(null)
  useAutoHide(rowMsg, setRowMsg)
  const [showCreate, setShowCreate] = useState(false)
  const [created, setCreated] = useState<CreatedApiToken | null>(null)
  const [revoking, setRevoking] = useState<ApiToken | null>(null)

  if (enabled === false) {
    return (
      <div className="space-y-4">
        <PanelHeaderStatic title="API tokens" subtitle={SUBTITLE} />
        <Panel className="flex items-start gap-3">
          <KeyRound size={18} className="mt-0.5 shrink-0 text-subtext0" />
          <p className="mb-0 text-sm text-subtext1">
            API access is not part of {accountName}&rsquo;s plan. Contact
            NationCam to add it.
          </p>
        </Panel>
      </div>
    )
  }

  return (
    <>
      <div className="space-y-4">
        <PanelHeader
          title="API tokens"
          subtitle={SUBTITLE}
          showCreate={showCreate}
          onToggleCreate={() => setShowCreate(!showCreate)}
          createLabel="Create a token"
        />

        {created && (
          <TokenResult created={created} onDismiss={() => setCreated(null)} />
        )}

        {showCreate && !created && (
          <TokenForm
            accountId={accountId}
            onCreated={(t) => {
              setCreated(t)
              setShowCreate(false)
              load()
            }}
          />
        )}

        {loadError && (
          <p className="mb-0 rounded-lg bg-live/10 px-3.5 py-2.5 text-sm text-live">
            {loadError}
          </p>
        )}
        {rowMsg && (
          <p
            className={`mb-0 rounded-lg px-3.5 py-2.5 text-sm ${
              rowMsg.ok ? 'bg-teal/10 text-teal' : 'bg-live/10 text-live'
            }`}
          >
            {rowMsg.text}
          </p>
        )}

        <DataList
          loading={loading}
          empty={!loadError && tokens.length === 0}
          emptyIcon={KeyRound}
          emptyText="No tokens yet"
        >
          {tokens.map((t, i) => (
            <div
              key={t.id}
              className="flex items-center gap-4 px-4 py-4 transition-colors duration-150 hover:bg-surface1/40 sm:px-5"
              style={staggerStyle(i)}
            >
              <KeyRound
                size={18}
                className={`shrink-0 ${
                  t.status === 'active' ? 'text-accent' : 'text-subtext0'
                }`}
              />
              <div className="min-w-0 flex-1">
                <div className="flex flex-wrap items-center gap-2">
                  <p className="mb-0 truncate text-sm font-medium text-text">
                    {t.name}
                  </p>
                  <TokenStatusPill status={t.status} />
                  <span className="font-mono text-xs text-subtext0">
                    {t.hint}&hellip;
                  </span>
                </div>
                <p className="mb-0 mt-0.5 text-xs text-subtext0">
                  {usageText(t)}
                </p>
                <p className="mb-0 mt-1 font-mono text-[11px] break-words text-subtext0">
                  {t.scopes.join(' · ')}
                </p>
              </div>
              {t.status === 'active' && (
                <div className="flex shrink-0 items-center gap-1">
                  <ActionBtn
                    icon={Ban}
                    onClick={() => setRevoking(t)}
                    label={`Revoke ${t.name}`}
                    variant="danger"
                  />
                </div>
              )}
            </div>
          ))}
        </DataList>
      </div>

      {revoking && (
        <RevokeDialog
          accountId={accountId}
          token={revoking}
          onDone={(err) => {
            // A token revoked while its one-time reveal is still open is no
            // longer worth copying.
            if (!err && created?.id === revoking.id) setCreated(null)
            setRevoking(null)
            setRowMsg(
              err
                ? { text: err, ok: false }
                : { text: 'Token revoked.', ok: true },
            )
            load()
          }}
          onCancel={() => setRevoking(null)}
        />
      )}
    </>
  )
}

function usageText(t: ApiToken): string {
  const parts = [`Created ${new Date(t.created_at).toLocaleDateString()}`]
  if (t.status === 'revoked' && t.revoked_at) {
    parts.push(`revoked ${new Date(t.revoked_at).toLocaleDateString()}`)
  } else if (t.expires_at) {
    parts.push(
      `${t.status === 'expired' ? 'expired' : 'expires'} ${new Date(
        t.expires_at,
      ).toLocaleDateString()}`,
    )
  } else {
    parts.push('does not expire')
  }
  parts.push(
    t.last_used_at ? `last used ${timeAgo(t.last_used_at)}` : 'never used',
  )
  return parts.join(' · ')
}

function TokenStatusPill({ status }: { status: ApiTokenStatus }) {
  const label = { active: 'Active', expired: 'Expired', revoked: 'Revoked' }
  return (
    <span
      className={`inline-flex shrink-0 items-center rounded-md px-2 py-1 font-mono text-[11px] font-medium tracking-[0.02em] uppercase ${
        status === 'active'
          ? 'bg-teal/10 text-teal'
          : status === 'revoked'
            ? 'bg-live/10 text-live'
            : 'bg-surface2 text-subtext0'
      }`}
    >
      {label[status]}
    </span>
  )
}

/* ──── Create a token ──── */

function TokenForm({
  accountId,
  onCreated,
}: {
  accountId: number
  onCreated: (token: CreatedApiToken) => void
}) {
  const { getToken } = useAuth()
  const [name, setName] = useState('')
  const [scopes, setScopes] = useState<Array<string>>([])
  const [expires, setExpires] = useState('')
  const [submitting, setSubmitting] = useState(false)
  const [msg, setMsg] = useState<FormMsg>(null)

  const toggle = (scope: string) =>
    setScopes((cur) =>
      cur.includes(scope) ? cur.filter((s) => s !== scope) : [...cur, scope],
    )

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault()
    if (name.trim() === '') {
      setMsg({ text: 'Give the token a name.', ok: false })
      return
    }
    if (scopes.length === 0) {
      setMsg({ text: 'Pick at least one thing the token may do.', ok: false })
      return
    }
    // The token works through the end of the chosen day, local time.
    const expiresAt = expires
      ? new Date(`${expires}T23:59:59`).toISOString()
      : undefined
    setSubmitting(true)
    setMsg(null)
    try {
      const session = await getToken()
      onCreated(
        await createApiToken(
          accountId,
          { name: name.trim(), scopes, expires_at: expiresAt },
          session,
        ),
      )
    } catch (err) {
      setMsg({
        text: err instanceof Error ? err.message : 'Failed to create token.',
        ok: false,
      })
    } finally {
      setSubmitting(false)
    }
  }

  return (
    <CreatePanel>
      <form onSubmit={handleSubmit} className="space-y-4">
        <FormField
          label="Name"
          value={name}
          onChange={setName}
          placeholder="What will use it, e.g. Site reporting server"
        />
        <fieldset className="space-y-2">
          <legend className="mb-1 text-sm font-medium text-text">
            What it may do
          </legend>
          <p className="mb-2 text-xs text-subtext0">
            Pick only what it needs. Some of these cover parts of the API that
            are still being added.
          </p>
          <div className="grid gap-2 sm:grid-cols-2">
            {TOKEN_SCOPES.map((s) => (
              <label
                key={s.scope}
                className={`flex cursor-pointer items-start gap-2.5 rounded-md border px-3 py-2.5 transition-colors duration-150 ${
                  scopes.includes(s.scope)
                    ? 'border-accent/40 bg-accent/8'
                    : 'border-border-input bg-base'
                }`}
              >
                <input
                  type="checkbox"
                  checked={scopes.includes(s.scope)}
                  onChange={() => toggle(s.scope)}
                  className="mt-0.5 accent-(--color-accent)"
                />
                <span className="min-w-0">
                  <span className="block text-sm text-text">{s.label}</span>
                  <span className="block font-mono text-[11px] text-subtext0">
                    {s.scope}
                  </span>
                </span>
              </label>
            ))}
          </div>
        </fieldset>
        <FormField
          label="Expires (optional)"
          type="date"
          value={expires}
          onChange={setExpires}
        />
        <FormFooter msg={msg} submitting={submitting} label="Create token" />
      </form>
    </CreatePanel>
  )
}

/** The one-time reveal of a new token. The token lives only in this
 *  component's props: nothing writes it to storage, and dismissing drops it. */
function TokenResult({
  created,
  onDismiss,
}: {
  created: CreatedApiToken
  onDismiss: () => void
}) {
  const id = useId()
  const [copied, setCopied] = useState(false)

  const copy = () => {
    navigator.clipboard.writeText(created.token).catch(() => {})
    setCopied(true)
    setTimeout(() => setCopied(false), 2000)
  }

  return (
    <CreatePanel>
      <div className="space-y-3">
        <div className="flex items-center gap-2">
          <KeyRound size={16} className="text-accent" />
          <h3 className="mb-0 font-display text-body font-semibold text-text">
            Token &ldquo;{created.name}&rdquo; created
          </h3>
        </div>
        <label htmlFor={id} className="sr-only">
          API token
        </label>
        <div className="flex items-start gap-2 rounded-xl border border-border bg-base p-3">
          <code
            id={id}
            className="min-w-0 flex-1 font-mono text-xs break-all whitespace-pre-wrap text-text"
          >
            {created.token}
          </code>
          <button
            type="button"
            onClick={copy}
            className="flex h-7 w-7 shrink-0 items-center justify-center rounded-md border border-border-input text-subtext1 transition-colors duration-150 hover:border-accent hover:text-accent-ink"
            title={copied ? 'Copied!' : 'Copy token'}
            aria-label="Copy token"
          >
            {copied ? <Check size={14} /> : <Copy size={14} />}
          </button>
        </div>
        <p className="mb-0 text-xs text-subtext1">
          This is the only time the token is shown. Copy it now and store it
          somewhere safe; if you lose it, revoke it and create another. Send it
          as <code className="font-mono">Authorization: Bearer &hellip;</code>{' '}
          from your server.
        </p>
        <Button variant="secondary" size="sm" onClick={onDismiss}>
          Done
        </Button>
      </div>
    </CreatePanel>
  )
}

/* ──── Revoke ──── */

function RevokeDialog({
  accountId,
  token,
  onDone,
  onCancel,
}: {
  accountId: number
  token: ApiToken
  /** `err` is the API's message when revoking failed. */
  onDone: (err: string | null) => void
  onCancel: () => void
}) {
  const { getToken } = useAuth()
  const [busy, setBusy] = useState(false)

  const confirm = async () => {
    setBusy(true)
    try {
      const session = await getToken()
      await revokeApiToken(accountId, token.id, session)
      onDone(null)
    } catch (err) {
      onDone(err instanceof Error ? err.message : 'Failed to revoke token.')
    }
  }

  return (
    <ModalShell title="Revoke token" onClose={onCancel}>
      <p className="mb-5 text-sm text-subtext1">
        Revoke <span className="font-semibold text-text">{token.name}</span> (
        <span className="font-mono text-xs">{token.hint}&hellip;</span>)?
        Anything using it stops working immediately, and it cannot be restored.
      </p>
      <div className="flex gap-3">
        <Button
          variant="secondary"
          onClick={onCancel}
          disabled={busy}
          className="flex-1"
        >
          Cancel
        </Button>
        <button
          type="button"
          onClick={confirm}
          disabled={busy}
          className={buttonClasses({
            variant: 'primary',
            className:
              'flex-1 border-live! bg-live! text-white! hover:bg-live/90!',
          })}
        >
          {busy ? 'Revoking...' : 'Revoke'}
        </button>
      </div>
    </ModalShell>
  )
}
