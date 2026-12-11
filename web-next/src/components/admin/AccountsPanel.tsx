import { useEffect, useMemo, useState } from 'react'
import {
  ArrowRightLeft,
  Building2,
  KeyRound,
  Loader2,
  Pencil,
  Trash2,
} from 'lucide-react'
import type { AdminAccount, Sublocation, Video } from '@/lib/types'
import type { FormMsg } from '@/components/dashboardUi'
import { isPrivateCamera } from '@/lib/types'
import {
  ActionBtn,
  CreatePanel,
  DataList,
  FormField,
  FormFooter,
  ModalShell,
  PanelHeader,
  SelectField,
  StatusBanner,
  ToggleRow,
  staggerStyle,
  useAutoHide,
} from '@/components/dashboardUi'
import Button, { buttonClasses } from '@/components/Button'
import Panel from '@/components/ui/Panel'
import {
  createAccount,
  deleteAccount,
  fetchAllAccounts,
  moveSublocationToAccount,
  moveVideoToAccount,
  renameAccount,
} from '@/lib/api'
import { fetchApiAccess, setApiAccess as putApiAccess } from '@/lib/apiV1'
import { useAuth } from '@/hooks/useAuth'

/* ════════════════════════════════════════════════
   Accounts Panel (DAN-382) — NationCam staff only.
   Lists every account (GET /staff/accounts), creates a
   customer account with an optional first admin
   (POST /staff/accounts), renames (PATCH) or deletes
   (DELETE /staff/accounts/{id}) a customer account,
   and moves an existing camera
   (PUT /cameras/{id}/account) or location with its
   cameras (PUT /locations/{id}/account) into one.
   Personal accounts get neither rename nor delete:
   the API refuses both. API access (DAN-584), the paid
   switch that lets an account hold API tokens, is set
   here through /api/v1 for any account.
   ════════════════════════════════════════════════ */

export default function AccountsPanel({
  videos,
  sublocations,
}: {
  videos: Array<Video>
  sublocations: Array<Sublocation>
}) {
  const { getToken } = useAuth()

  const [accounts, setAccounts] = useState<Array<AdminAccount>>([])
  const [loading, setLoading] = useState(true)
  const [loadError, setLoadError] = useState<string | null>(null)

  const load = async () => {
    try {
      const token = await getToken()
      setAccounts(await fetchAllAccounts(token))
      setLoadError(null)
    } catch (err) {
      setLoadError(
        err instanceof Error ? err.message : 'Failed to load accounts.',
      )
    } finally {
      setLoading(false)
    }
  }

  // Fetch once on mount (see useAuth.ts on the isLoading-flicker loop).
  useEffect(() => {
    load()
  }, [])

  const [showCreate, setShowCreate] = useState(false)
  const [name, setName] = useState('')
  const [adminUserId, setAdminUserId] = useState('')
  const [submitting, setSubmitting] = useState(false)
  const [msg, setMsg] = useState<FormMsg>(null)
  useAutoHide(msg, setMsg)

  const handleCreate = async (e: React.FormEvent) => {
    e.preventDefault()
    if (!name.trim()) {
      setMsg({ text: 'Account name is required.', ok: false })
      return
    }
    setSubmitting(true)
    setMsg(null)
    try {
      const token = await getToken()
      await createAccount(
        {
          name: name.trim(),
          admin_user_id: adminUserId.trim() || undefined,
        },
        token,
      )
      setMsg({ text: 'Account created.', ok: true })
      setName('')
      setAdminUserId('')
      setShowCreate(false)
      await load()
    } catch (err) {
      setMsg({
        text: err instanceof Error ? err.message : 'Failed to create account.',
        ok: false,
      })
    } finally {
      setSubmitting(false)
    }
  }

  const [renaming, setRenaming] = useState<AdminAccount | null>(null)
  const [apiAccess, setApiAccess] = useState<AdminAccount | null>(null)
  const [removing, setRemoving] = useState<AdminAccount | null>(null)

  const sorted = useMemo(
    () =>
      [...accounts].sort(
        (a, b) =>
          Number(a.personal) - Number(b.personal) ||
          a.name.localeCompare(b.name),
      ),
    [accounts],
  )

  return (
    <div className="space-y-6">
      <div className="space-y-4">
        <PanelHeader
          title="Accounts"
          subtitle="Customer accounts share their cameras and locations between members. Personal accounts are created automatically."
          showCreate={showCreate}
          onToggleCreate={() => {
            setShowCreate(!showCreate)
            setMsg(null)
          }}
          createLabel="Create Account"
        />

        {showCreate && (
          <CreatePanel>
            <form onSubmit={handleCreate} className="space-y-4">
              <FormField
                label="Account name"
                value={name}
                onChange={setName}
                placeholder="e.g. Venice Marina"
              />
              <FormField
                label="First admin user id (optional)"
                value={adminUserId}
                onChange={setAdminUserId}
                placeholder="Logto sub — leave blank to make yourself the admin"
              />
              <FormFooter
                msg={msg}
                submitting={submitting}
                label="Create account"
              />
            </form>
          </CreatePanel>
        )}

        {!showCreate && msg && <StatusBanner msg={msg} />}
        {loadError && (
          <p className="mb-0 rounded-lg bg-live/10 px-3.5 py-2.5 text-sm text-live">
            {loadError}
          </p>
        )}

        <DataList
          loading={loading}
          empty={!loadError && sorted.length === 0}
          emptyIcon={Building2}
          emptyText="No accounts yet"
        >
          {sorted.map((a, i) => (
            <div
              key={a.account_id}
              className="group flex items-center gap-4 px-4 py-4 transition-colors duration-150 hover:bg-surface1/40 sm:px-5"
              style={staggerStyle(i)}
            >
              <Building2 size={18} className="shrink-0 text-accent" />
              <div className="min-w-0 flex-1">
                <div className="flex flex-wrap items-center gap-2">
                  <p className="mb-0 truncate font-display text-sm font-semibold text-text sm:text-body">
                    {a.personal ? 'Personal' : a.name}
                  </p>
                  <span className="mono-label">#{a.account_id}</span>
                </div>
                <p className="mb-0 mt-0.5 truncate text-xs text-subtext0">
                  {a.personal && a.personal_owner_id
                    ? `${a.personal_owner_id} · `
                    : ''}
                  {a.member_count} member{a.member_count === 1 ? '' : 's'}{' '}
                  &middot; {a.sublocation_count} location
                  {a.sublocation_count === 1 ? '' : 's'} &middot;{' '}
                  {a.video_count} camera{a.video_count === 1 ? '' : 's'}
                </p>
              </div>
              <div className="flex shrink-0 items-center gap-1 opacity-0 transition-opacity duration-150 group-focus-within:opacity-100 group-hover:opacity-100">
                <ActionBtn
                  icon={KeyRound}
                  onClick={() => setApiAccess(a)}
                  label={`API access for ${a.personal ? 'this personal account' : a.name}`}
                />
                {!a.personal && (
                  <>
                    <ActionBtn
                      icon={Pencil}
                      onClick={() => setRenaming(a)}
                      label={`Rename ${a.name}`}
                    />
                    <ActionBtn
                      icon={Trash2}
                      onClick={() => setRemoving(a)}
                      label={`Delete ${a.name}`}
                      variant="danger"
                    />
                  </>
                )}
              </div>
            </div>
          ))}
        </DataList>
      </div>

      {renaming && (
        <RenameAccountModal
          account={renaming}
          onClose={() => setRenaming(null)}
          onDone={async () => {
            setRenaming(null)
            setMsg({ text: 'Account renamed.', ok: true })
            await load()
          }}
        />
      )}
      {apiAccess && (
        <ApiAccessModal
          account={apiAccess}
          onClose={() => setApiAccess(null)}
        />
      )}
      {removing && (
        <DeleteAccountModal
          account={removing}
          onClose={() => setRemoving(null)}
          onDone={async () => {
            setRemoving(null)
            setMsg({ text: 'Account deleted.', ok: true })
            await load()
          }}
        />
      )}

      <MovePanel
        accounts={accounts}
        videos={videos}
        sublocations={sublocations}
        onMoved={load}
      />
    </div>
  )
}

/* ──── API access ──── */

/** The paid switch. Reads the current state when opened (the account list
 *  does not carry it) and saves each change at once. */
function ApiAccessModal({
  account,
  onClose,
}: {
  account: AdminAccount
  onClose: () => void
}) {
  const { getToken } = useAuth()
  const [enabled, setEnabled] = useState<boolean | null>(null)
  const [saving, setSaving] = useState(false)
  const [msg, setMsg] = useState<FormMsg>(null)

  useEffect(() => {
    getToken()
      .then((session) => fetchApiAccess(account.account_id, session))
      .then(setEnabled)
      .catch((err: unknown) =>
        setMsg({
          text: err instanceof Error ? err.message : 'Failed to load.',
          ok: false,
        }),
      )
  }, [account.account_id])

  const change = async (next: boolean) => {
    if (saving) return
    setSaving(true)
    setMsg(null)
    try {
      const on = await putApiAccess(account.account_id, next, await getToken())
      setEnabled(on)
      setMsg({
        text: on ? 'API access is on.' : 'API access is off.',
        ok: true,
      })
    } catch (err) {
      setMsg({
        text: err instanceof Error ? err.message : 'Failed to save.',
        ok: false,
      })
    } finally {
      setSaving(false)
    }
  }

  const name = account.personal ? 'this personal account' : account.name

  return (
    <ModalShell title="API access" onClose={onClose}>
      <div className="space-y-4">
        <p className="mb-0 text-sm text-subtext1">
          API access is part of a paid plan. While it is on, an admin of{' '}
          <span className="font-semibold text-text">{name}</span> can create API
          tokens from their dashboard.
        </p>
        {enabled === null ? (
          !msg && (
            <p className="mb-0 flex items-center gap-2 text-sm text-subtext0">
              <Loader2 size={15} className="animate-spin" />
              Loading...
            </p>
          )
        ) : (
          <ToggleRow
            label="API access"
            description={
              enabled
                ? 'On. Turning it off stops every token of this account at once.'
                : 'Off. The account cannot create tokens, and any it has do not work.'
            }
            checked={enabled}
            onChange={change}
          />
        )}
        {msg && <StatusBanner msg={msg} />}
        <Button variant="secondary" onClick={onClose} className="w-full">
          Done
        </Button>
      </div>
    </ModalShell>
  )
}

/* ──── Rename an account ──── */

function RenameAccountModal({
  account,
  onClose,
  onDone,
}: {
  account: AdminAccount
  onClose: () => void
  onDone: () => Promise<void>
}) {
  const { getToken } = useAuth()
  const [name, setName] = useState(account.name)
  const [busy, setBusy] = useState(false)
  const [msg, setMsg] = useState<FormMsg>(null)

  const submit = async (e: React.FormEvent) => {
    e.preventDefault()
    const next = name.trim()
    if (!next) {
      setMsg({ text: 'Account name is required.', ok: false })
      return
    }
    if (next === account.name) {
      onClose()
      return
    }
    setBusy(true)
    setMsg(null)
    try {
      const token = await getToken()
      await renameAccount(account.account_id, next, token)
      await onDone()
    } catch (err) {
      setMsg({
        text: err instanceof Error ? err.message : 'Failed to rename account.',
        ok: false,
      })
      setBusy(false)
    }
  }

  return (
    <ModalShell title="Rename account" onClose={onClose}>
      <form onSubmit={submit} className="space-y-4">
        <FormField
          label="Account name"
          value={name}
          onChange={setName}
          placeholder="e.g. Venice Marina"
        />
        <p className="mb-0 text-xs text-subtext1">
          Members see the new name on their dashboard. Nothing else changes.
        </p>
        <FormFooter msg={msg} submitting={busy} label="Save name" />
      </form>
    </ModalShell>
  )
}

/* ──── Delete an account ──── */

function countLabel(n: number, noun: string): string {
  return `${n} ${noun}${n === 1 ? '' : 's'}`
}

function DeleteAccountModal({
  account,
  onClose,
  onDone,
}: {
  account: AdminAccount
  onClose: () => void
  onDone: () => Promise<void>
}) {
  const { getToken } = useAuth()
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)

  // The list's counts say up front whether the API will refuse; the API
  // still decides, and its 409 reason is shown if the list was stale.
  const owns = account.sublocation_count > 0 || account.video_count > 0

  const confirm = async () => {
    setBusy(true)
    setError(null)
    try {
      const token = await getToken()
      await deleteAccount(account.account_id, token)
      await onDone()
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to delete account.')
      setBusy(false)
    }
  }

  return (
    <ModalShell title="Delete account" onClose={onClose}>
      <div className="space-y-4">
        {owns ? (
          <p className="mb-0 text-sm text-subtext1">
            <span className="font-semibold text-text">{account.name}</span>{' '}
            still owns {countLabel(account.sublocation_count, 'location')} and{' '}
            {countLabel(account.video_count, 'camera')}, so it cannot be deleted
            yet. Move them to another account with the forms below this list, or
            delete them, then come back.
          </p>
        ) : (
          <>
            <p className="mb-0 text-sm text-subtext1">
              Delete{' '}
              <span className="font-semibold text-text">{account.name}</span>?
              This cannot be undone.
            </p>
            <ul className="mb-0 list-disc space-y-1 pl-5 text-sm text-subtext1">
              <li>
                Its {countLabel(account.member_count, 'member')} lose
                {account.member_count === 1 ? 's' : ''} access to the account.
              </li>
              <li>Invite links that have not been used stop working.</li>
              <li>No camera or location is deleted: the account owns none.</li>
            </ul>
          </>
        )}
        {error && (
          <p
            role="alert"
            className="mb-0 rounded-lg bg-live/10 px-3.5 py-2.5 text-sm text-live"
          >
            {error}
          </p>
        )}
        <div className="flex gap-3">
          <Button
            variant="secondary"
            onClick={onClose}
            disabled={busy}
            className="flex-1"
          >
            {owns ? 'Close' : 'Cancel'}
          </Button>
          {!owns && (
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
              {busy && <Loader2 size={14} className="animate-spin" />}
              {busy ? 'Deleting...' : 'Delete account'}
            </button>
          )}
        </div>
      </div>
    </ModalShell>
  )
}

/* ──── Move a camera or location into an account ──── */

function accountLabel(a: AdminAccount): string {
  return `${a.personal ? 'Personal' : a.name} (#${a.account_id})`
}

function MovePanel({
  accounts,
  videos,
  sublocations,
  onMoved,
}: {
  accounts: Array<AdminAccount>
  videos: Array<Video>
  sublocations: Array<Sublocation>
  onMoved: () => Promise<void>
}) {
  const { getToken } = useAuth()

  const accountOptions = accounts.map((a) => ({
    value: a.account_id,
    label: accountLabel(a),
  }))
  const videoOptions = [...videos]
    .sort((a, b) => a.title.localeCompare(b.title))
    .map((v) => ({
      value: v.video_id,
      label:
        (v.sublocation_name ? `${v.title} — ${v.sublocation_name}` : v.title) +
        (isPrivateCamera(v) ? ' (private)' : ''),
    }))
  const locationOptions = [...sublocations]
    .sort((a, b) => a.name.localeCompare(b.name))
    .map((s) => ({
      value: s.sublocation_id,
      label: s.visibility === 'private' ? `${s.name} (private)` : s.name,
    }))

  const [videoId, setVideoId] = useState<number | ''>('')
  const [videoAccount, setVideoAccount] = useState<number | ''>('')
  const [videoBusy, setVideoBusy] = useState(false)
  const [videoMsg, setVideoMsg] = useState<FormMsg>(null)
  useAutoHide(videoMsg, setVideoMsg)

  const [locationId, setLocationId] = useState<number | ''>('')
  const [locationAccount, setLocationAccount] = useState<number | ''>('')
  const [locationBusy, setLocationBusy] = useState(false)
  const [locationMsg, setLocationMsg] = useState<FormMsg>(null)
  useAutoHide(locationMsg, setLocationMsg)

  const moveVideo = async (e: React.FormEvent) => {
    e.preventDefault()
    if (!videoId || !videoAccount) {
      setVideoMsg({ text: 'Pick a camera and an account.', ok: false })
      return
    }
    setVideoBusy(true)
    setVideoMsg(null)
    try {
      const token = await getToken()
      await moveVideoToAccount(Number(videoId), Number(videoAccount), token)
      setVideoMsg({ text: 'Camera moved.', ok: true })
      setVideoId('')
      await onMoved()
    } catch (err) {
      setVideoMsg({
        text: err instanceof Error ? err.message : 'Failed to move camera.',
        ok: false,
      })
    } finally {
      setVideoBusy(false)
    }
  }

  const moveLocation = async (e: React.FormEvent) => {
    e.preventDefault()
    if (!locationId || !locationAccount) {
      setLocationMsg({ text: 'Pick a location and an account.', ok: false })
      return
    }
    setLocationBusy(true)
    setLocationMsg(null)
    try {
      const token = await getToken()
      await moveSublocationToAccount(
        Number(locationId),
        Number(locationAccount),
        token,
      )
      setLocationMsg({ text: 'Location and its cameras moved.', ok: true })
      setLocationId('')
      await onMoved()
    } catch (err) {
      setLocationMsg({
        text: err instanceof Error ? err.message : 'Failed to move location.',
        ok: false,
      })
    } finally {
      setLocationBusy(false)
    }
  }

  return (
    <div className="grid gap-4 lg:grid-cols-2">
      <Panel padding="lg">
        <form onSubmit={moveVideo} className="space-y-4">
          <div className="flex items-center gap-2">
            <ArrowRightLeft size={16} className="text-accent" />
            <h3 className="mb-0 font-display text-body font-semibold text-text">
              Move a camera
            </h3>
          </div>
          <SelectField
            label="Camera"
            options={videoOptions}
            selectedValue={videoId}
            onSelect={(v) => setVideoId(Number(v))}
          />
          <SelectField
            label="Into account"
            options={accountOptions}
            selectedValue={videoAccount}
            onSelect={(v) => setVideoAccount(Number(v))}
          />
          <MoveFooter msg={videoMsg} busy={videoBusy} label="Move camera" />
        </form>
      </Panel>
      <Panel padding="lg">
        <form onSubmit={moveLocation} className="space-y-4">
          <div className="flex items-center gap-2">
            <ArrowRightLeft size={16} className="text-accent" />
            <h3 className="mb-0 font-display text-body font-semibold text-text">
              Move a location
            </h3>
          </div>
          <SelectField
            label="Location"
            options={locationOptions}
            selectedValue={locationId}
            onSelect={(v) => setLocationId(Number(v))}
          />
          <SelectField
            label="Into account"
            options={accountOptions}
            selectedValue={locationAccount}
            onSelect={(v) => setLocationAccount(Number(v))}
          />
          <p className="mb-0 text-xs text-subtext1">
            Every camera in the location moves with it, and members' now-stale
            camera picks are dropped.
          </p>
          <MoveFooter
            msg={locationMsg}
            busy={locationBusy}
            label="Move location"
          />
        </form>
      </Panel>
    </div>
  )
}

function MoveFooter({
  msg,
  busy,
  label,
}: {
  msg: FormMsg
  busy: boolean
  label: string
}) {
  return (
    <div className="flex flex-col-reverse items-stretch gap-3 sm:flex-row sm:items-center sm:justify-between">
      <div className="flex-1">{msg && <StatusBanner msg={msg} />}</div>
      <Button type="submit" disabled={busy} className="shrink-0">
        {busy ? 'Moving...' : label}
      </Button>
    </div>
  )
}
