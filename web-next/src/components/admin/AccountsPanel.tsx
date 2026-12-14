import { useEffect, useMemo, useState } from 'react'
import {
  ArrowRightLeft,
  Building2,
  Images,
  KeyRound,
  Loader2,
  Pencil,
  Receipt,
  Trash2,
  UserPlus,
} from 'lucide-react'
import type {
  AccountStorage,
  AdminAccount,
  Plan,
  Sublocation,
  Video,
} from '@/lib/types'
import type { PlanDraft } from '@/lib/plans'
import type { BillingFilter } from '@/lib/billing'
import type { FormMsg } from '@/components/dashboardUi'
import { isPrivateCamera } from '@/lib/types'
import {
  ActionBtn,
  ClearableDateField,
  CreatePanel,
  DataList,
  FormField,
  FormFooter,
  ModalShell,
  PanelHeader,
  SelectField,
  ShorterRetentionConfirm,
  StatusBanner,
  ToggleRow,
  staggerStyle,
  useAutoHide,
} from '@/components/dashboardUi'
import Button, { buttonClasses } from '@/components/Button'
import Panel from '@/components/ui/Panel'
import AccountBillingDialog from '@/components/admin/AccountBillingDialog'
import NewCustomerDialog from '@/components/admin/NewCustomerDialog'
import { BillingStatePill } from '@/components/owner/ownerUi'
import {
  BILLING_FILTERS,
  billingFilterCounts,
  matchesBillingFilter,
  overSeatsColumn,
  stateColumn,
} from '@/lib/billing'
import {
  createAccount,
  deleteAccount,
  fetchAccountStorage,
  fetchAllAccounts,
  fetchPlans,
  moveSublocationToAccount,
  moveVideoToAccount,
  renameAccount,
  updateAccountPlan,
} from '@/lib/api'
import {
  RETENTION_RULES,
  effectiveRetention,
  needsRetentionConfirm,
  planChanges,
  planName,
  retentionLabel,
  retentionSentence,
} from '@/lib/plans'
import { formatBytes, photoCount, storageSummary } from '@/lib/capture'
import { errorText } from '@/lib/v1/http'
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
   here through /api/v1 for any account. So are the plan,
   the photo retention override and the project end date
   (DAN-586): each row shows the plan, and "Plan and
   photos" edits the three through the same PATCH.
   Each row also has a Storage line (DAN-585): the size
   of the account's archived photos from
   GET /staff/accounts/{id}/storage, with the per-camera
   breakdown in "Plan and photos".
   Billing (DAN-627): "New customer" sets up a sold
   customer in one call (NewCustomerDialog), each row
   shows the account's billing state, the list filters
   by it, and "Billing" opens AccountBillingDialog.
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

  // Each account's photo storage, by account id: absent while loading, null
  // when the archive has not been measured yet, 'failed' when it could not
  // be read. It is measured once a day, so one read per account is enough.
  const [storage, setStorage] = useState<StorageById>({})

  const loadStorage = async (list: Array<AdminAccount>) => {
    const queue = list.map((a) => a.account_id)
    let unmeasured = false
    const worker = async () => {
      for (;;) {
        const id = queue.shift()
        if (id === undefined) return
        let result: StorageState = null
        // The measurement covers the whole archive: once one account says
        // it has not been taken, the rest are not asked.
        if (!unmeasured) {
          try {
            result = await fetchAccountStorage(id, await getToken())
            if (result === null) unmeasured = true
          } catch {
            result = 'failed'
          }
        }
        setStorage((prev) => ({ ...prev, [id]: result }))
      }
    }
    await Promise.all(Array.from({ length: STORAGE_READS }, worker))
  }

  const load = async () => {
    try {
      const token = await getToken()
      const list = await fetchAllAccounts(token)
      setAccounts(list)
      setLoadError(null)
      void loadStorage(list)
    } catch (err) {
      setLoadError(
        err instanceof Error ? err.message : 'Failed to load accounts.',
      )
    } finally {
      setLoading(false)
    }
  }

  // What each plan gives, for the Plan column's names and the dialog's
  // options. If it cannot be read the column shows the plan ids and the
  // dialog says why it has no options.
  const [plans, setPlans] = useState<Array<Plan>>([])
  const [plansError, setPlansError] = useState<string | null>(null)

  // Fetch once on mount (see useAuth.ts on the isLoading-flicker loop).
  useEffect(() => {
    load()
    getToken()
      .then(fetchPlans)
      .then(setPlans)
      .catch((err: unknown) =>
        setPlansError(errorText(err, 'Failed to load the plans.')),
      )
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
  const [planning, setPlanning] = useState<AdminAccount | null>(null)
  const [removing, setRemoving] = useState<AdminAccount | null>(null)
  const [billing, setBilling] = useState<AdminAccount | null>(null)
  const [newCustomer, setNewCustomer] = useState(false)
  const [filter, setFilter] = useState<BillingFilter>('all')

  // The filter is applied here, not by the API: the whole list is already
  // loaded, and "hold ending" is a date, not a state the API filters by.
  // ("Over seats" is `GET /staff/accounts?over_seats=true` there.)
  const now = useMemo(() => new Date(), [accounts])
  const counts = useMemo(
    () => billingFilterCounts(accounts, now),
    [accounts, now],
  )
  const sorted = useMemo(
    () =>
      accounts
        .filter((a) => matchesBillingFilter(a, filter, now))
        .sort(
          (a, b) =>
            Number(a.personal) - Number(b.personal) ||
            a.name.localeCompare(b.name),
        ),
    [accounts, filter, now],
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
                placeholder="User id — leave blank to make yourself the admin"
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

        <div className="flex flex-wrap items-center justify-between gap-3">
          <div
            className="flex flex-wrap gap-1"
            role="group"
            aria-label="Filter by billing state"
          >
            {BILLING_FILTERS.map((f) => (
              <button
                key={f.value}
                type="button"
                onClick={() => setFilter(f.value)}
                aria-pressed={filter === f.value}
                className={`h-8 rounded-md border px-2.5 font-mono text-xs font-medium transition-colors ${
                  filter === f.value
                    ? 'border-accent bg-accent/10 text-accent-ink'
                    : 'border-border text-subtext1 hover:border-accent hover:text-text'
                }`}
              >
                {f.label}
                <span className="ml-1.5 text-subtext0">{counts[f.value]}</span>
              </button>
            ))}
          </div>
          <Button size="sm" onClick={() => setNewCustomer(true)}>
            <UserPlus size={15} />
            New customer
          </Button>
        </div>

        {loadError && (
          <p className="mb-0 rounded-lg bg-live/10 px-3.5 py-2.5 text-sm text-live">
            {loadError}
          </p>
        )}

        <DataList
          loading={loading}
          empty={!loadError && sorted.length === 0}
          emptyIcon={Building2}
          emptyText={
            filter === 'all' ? 'No accounts yet' : 'No accounts in this state'
          }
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
                <p
                  className="mb-0 mt-0.5 truncate text-xs text-subtext0"
                  data-testid="account-storage"
                  title={storageTitle(storage[a.account_id])}
                >
                  Storage: {storageWords(storage[a.account_id])}
                </p>
              </div>
              <div
                className="w-28 shrink-0 sm:w-40"
                title={retentionSentence(a.photo_retention, a.project_end_date)}
              >
                <p
                  className={`mb-0 truncate text-sm font-medium ${a.plan ? 'text-text' : 'text-subtext0'}`}
                >
                  {planName(a.plan, plans)}
                </p>
                <p className="mb-0 mt-0.5 truncate text-xs text-subtext0">
                  {a.photo_retention_override ? 'Custom: ' : ''}
                  {retentionLabel(a.photo_retention)}
                </p>
              </div>
              <BillingCell account={a} />
              <div className="flex shrink-0 items-center gap-1 opacity-0 transition-opacity duration-150 group-focus-within:opacity-100 group-hover:opacity-100">
                <ActionBtn
                  icon={Receipt}
                  onClick={() => setBilling(a)}
                  label={`Billing for ${a.personal ? 'this personal account' : a.name}`}
                />
                <ActionBtn
                  icon={Images}
                  onClick={() => setPlanning(a)}
                  label={`Plan and photos for ${a.personal ? 'this personal account' : a.name}`}
                />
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
      {planning && (
        <PlanModal
          account={planning}
          plans={plans}
          plansError={plansError}
          storage={storage[planning.account_id]}
          videos={videos}
          onClose={() => setPlanning(null)}
          onDone={async () => {
            setPlanning(null)
            setMsg({ text: 'Plan and photo settings saved.', ok: true })
            await load()
          }}
        />
      )}
      {billing && (
        <AccountBillingDialog
          account={billing}
          onChanged={() => void load()}
          onClose={() => setBilling(null)}
        />
      )}
      {newCustomer && (
        <NewCustomerDialog
          plans={plans}
          plansError={plansError}
          onCreated={() => void load()}
          onClose={() => setNewCustomer(false)}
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

/* ──── Billing state (DAN-627) ──── */

/** The State column: the state, and under it the date that matters next. */
function BillingCell({ account }: { account: AdminAccount }) {
  const { detail } = stateColumn(account)
  const over = overSeatsColumn(account)
  return (
    <div className="hidden w-36 shrink-0 md:block" data-testid="account-state">
      <BillingStatePill state={account.billing_state} />
      {over && (
        <p
          className="mb-0 mt-1 truncate font-mono text-[11px] font-medium text-live"
          title="More private cameras in service than it pays for. It can add and resume none; after 14 days the newest beyond its seats are stopped."
          data-testid="account-over-seats"
        >
          {over}
        </p>
      )}
      {detail && (
        <p className="mb-0 mt-1 truncate text-xs text-subtext0" title={detail}>
          {detail}
        </p>
      )}
    </div>
  )
}

/* ──── Storage ──── */

/** How many accounts' storage is read at once. */
const STORAGE_READS = 4

type StorageState = AccountStorage | null | 'failed'
type StorageById = Partial<Record<number, StorageState>>

/** When the archive was measured, in the viewer's own time. */
function measuredAt(iso: string): string {
  const at = new Date(iso)
  if (Number.isNaN(at.getTime())) return ''
  return at.toLocaleString(undefined, {
    month: 'short',
    day: 'numeric',
    hour: 'numeric',
    minute: '2-digit',
  })
}

/** The row's line: "3.2 GB · 12,400 photos · measured Dec 13, 3:00 AM". */
function storageWords(state: StorageState | undefined): string {
  if (state === 'failed') return 'could not be read'
  const words = storageSummary(state)
  if (!state) return words
  const at = measuredAt(state.measured_at)
  return at ? `${words} · measured ${at}` : words
}

function storageTitle(state: StorageState | undefined): string | undefined {
  if (!state || state === 'failed') return undefined
  return `Photos ${formatBytes(state.bytes)}, smaller copies ${formatBytes(state.thumb_bytes)}. The archive is measured once a day.`
}

/** The per-camera breakdown, in the "Plan and photos" dialog. */
function StorageBreakdown({
  state,
  videos,
}: {
  state: StorageState | undefined
  videos: Array<Video>
}) {
  const titles = useMemo(
    () => new Map(videos.map((v) => [v.video_id, v.title])),
    [videos],
  )
  return (
    <div
      className="rounded-lg border border-overlay0/60 px-3.5 py-3"
      data-testid="storage-breakdown"
    >
      <p className="mono-label mb-1">Storage</p>
      <p className="mb-0 text-sm text-text">{storageWords(state)}</p>
      {state && state !== 'failed' && state.cameras.length > 0 && (
        <ul className="mb-0 mt-2 max-h-48 list-none space-y-1 overflow-y-auto p-0">
          {state.cameras.map((c) => (
            <li
              key={c.video_id}
              className="flex items-baseline justify-between gap-3 text-xs text-subtext0"
            >
              <span className="min-w-0 truncate">
                {titles.get(c.video_id) ?? 'Deleted camera'}{' '}
                <span className="mono-label">#{c.video_id}</span>
              </span>
              <span className="shrink-0 text-right">
                {formatBytes(c.bytes)} &middot; {photoCount(c.frames)}
                {c.oldest_day && c.newest_day
                  ? ` · ${c.oldest_day} to ${c.newest_day}`
                  : ''}
              </span>
            </li>
          ))}
        </ul>
      )}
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

/* ──── Plan and photos (DAN-586) ──── */

/**
 * The account's plan, an optional photo retention rule in place of the
 * plan's, and the project end date, with one sentence saying what the draft
 * does. A change that keeps photos for less time is refused by the API
 * until confirmed; the confirm step then replaces the form.
 */
function PlanModal({
  account,
  plans,
  plansError,
  storage,
  videos,
  onClose,
  onDone,
}: {
  account: AdminAccount
  plans: Array<Plan>
  plansError: string | null
  storage: StorageState | undefined
  videos: Array<Video>
  onClose: () => void
  onDone: () => Promise<void>
}) {
  const { getToken } = useAuth()
  const [draft, setDraft] = useState<PlanDraft>({
    plan: account.plan,
    photo_retention_override: account.photo_retention_override,
    project_end_date: account.project_end_date,
  })
  const [busy, setBusy] = useState(false)
  const [msg, setMsg] = useState<FormMsg>(null)
  const [confirmReason, setConfirmReason] = useState<string | null>(null)
  const [confirmError, setConfirmError] = useState<string | null>(null)

  const name = account.personal ? 'this personal account' : account.name

  // The account's own plan stays an option even if the list did not load
  // or no longer has it.
  const planOptions = [
    { value: '', label: 'No plan' },
    ...plans.map((p) => ({ value: p.id, label: p.name })),
  ]
  if (account.plan && !plans.some((p) => p.id === account.plan)) {
    planOptions.push({
      value: account.plan,
      label: planName(account.plan, plans),
    })
  }

  const planRule = effectiveRetention(draft.plan, null, plans)
  const retentionOptions = [
    {
      value: '',
      label:
        planRule === 'unknown'
          ? 'Follow the plan'
          : `Follow the plan (${retentionLabel(planRule).toLowerCase()})`,
    },
    ...RETENTION_RULES.map((r) => ({ value: r, label: retentionLabel(r) })),
  ]

  const rule = effectiveRetention(
    draft.plan,
    draft.photo_retention_override,
    plans,
  )

  const save = async (confirmShorter: boolean) => {
    const change = planChanges(account, draft)
    if (Object.keys(change).length === 0) {
      onClose()
      return
    }
    setBusy(true)
    setMsg(null)
    setConfirmError(null)
    try {
      await updateAccountPlan(
        account.account_id,
        change,
        confirmShorter,
        await getToken(),
      )
      await onDone()
    } catch (err) {
      const text = errorText(err, 'Failed to save.')
      if (!confirmShorter && needsRetentionConfirm(err)) {
        setConfirmReason(text)
      } else if (confirmShorter) {
        setConfirmError(text)
      } else {
        setMsg({ text, ok: false })
      }
      setBusy(false)
    }
  }

  if (confirmReason !== null) {
    return (
      <ModalShell title="Plan and photos" onClose={onClose}>
        <ShorterRetentionConfirm
          reason={confirmReason}
          busy={busy}
          error={confirmError}
          onBack={() => {
            setConfirmReason(null)
            setConfirmError(null)
          }}
          onConfirm={() => void save(true)}
        />
      </ModalShell>
    )
  }

  return (
    <ModalShell title="Plan and photos" onClose={onClose}>
      <form
        onSubmit={(e) => {
          e.preventDefault()
          void save(false)
        }}
        className="space-y-4"
      >
        <p className="mb-0 text-sm text-subtext1">
          The plan of <span className="font-semibold text-text">{name}</span>{' '}
          decides how long its cameras' photos are kept.
        </p>
        {plansError && (
          <p
            role="alert"
            className="mb-0 rounded-lg bg-live/10 px-3.5 py-2.5 text-sm text-live"
          >
            {plansError}
          </p>
        )}
        <SelectField
          label="Plan"
          options={planOptions}
          selectedValue={draft.plan ?? ''}
          onSelect={(v) => setDraft({ ...draft, plan: String(v) || null })}
        />
        <SelectField
          label="Photo retention"
          options={retentionOptions}
          selectedValue={draft.photo_retention_override ?? ''}
          onSelect={(v) =>
            setDraft({ ...draft, photo_retention_override: String(v) || null })
          }
        />
        <ClearableDateField
          label="Project end date"
          value={draft.project_end_date ?? ''}
          onChange={(v) => setDraft({ ...draft, project_end_date: v || null })}
          hint="Empty while the project is running. A location's own end date wins for its cameras."
        />
        <p
          className="mb-0 rounded-lg bg-surface1/60 px-3.5 py-2.5 text-sm text-text"
          data-testid="retention-effect"
        >
          {retentionSentence(rule, draft.project_end_date)}
        </p>
        <StorageBreakdown state={storage} videos={videos} />
        <FormFooter msg={msg} submitting={busy} label="Save" />
      </form>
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
