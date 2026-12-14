import { useState } from 'react'
import { Link } from '@tanstack/react-router'
import { ArrowRight, LogOut, Receipt } from 'lucide-react'
import type { MyAccount, OwnerSublocation, OwnerVideo } from '@/lib/types'
import Button, { buttonClasses } from '@/components/Button'
import { ModalShell } from '@/components/dashboardUi'
import Panel from '@/components/ui/Panel'
import MyLocationsPanel from '@/components/owner/MyLocationsPanel'
import MyCamerasPanel from '@/components/owner/MyCamerasPanel'
import MembersPanel from '@/components/owner/MembersPanel'
import ApiTokensPanel from '@/components/owner/ApiTokensPanel'
import { RolePill } from '@/components/owner/ownerUi'
import { removeAccountMember } from '@/lib/api'
import { formatDay, retentionShort } from '@/lib/plans'
import { isBilled } from '@/lib/billing'
import { isPayingAccount, isUnpaidAccount } from '@/lib/onboarding'
import { useAuth } from '@/hooks/useAuth'

/* ════════════════════════════════════════════════
   Account Section (DAN-382) — one account on the
   owner dashboard: its name and the caller's role, a
   per-account limits line, the locations and cameras
   panels (read-only for a viewer), and, for an account
   admin, the Members and API tokens panels. `account` is null for a
   brand-new user with no personal account yet: the
   section then offers the add forms, and the API
   creates the personal account on the first location.
   An account that is billed (DAN-627) also gets a
   "Billing" link to /dashboard/billing/$accountId; an
   account nobody bills shows nothing of it. A company
   account that has not been paid for yet is a shell
   (the API refuses locations and cameras on it): it
   shows its people and a link to /dashboard/start
   instead of the two empty panels.
   ════════════════════════════════════════════════ */

export default function AccountSection({
  account,
  videos,
  locations,
  maxCameras,
  currentUserId,
  loading,
  loadError,
  onChanged,
}: {
  account: MyAccount | null
  /** Every camera the caller can see (GET /accounts/{id}/cameras). */
  videos: Array<OwnerVideo>
  /** Every location the caller can see (GET /accounts/{id}/locations). */
  locations: Array<OwnerSublocation>
  /** The per-account camera cap, from GET /accounts: the cameras the
   *  account pays for when `limits.from_plan`, else the fixed limit. */
  maxCameras: number | null
  currentUserId: string | null
  loading: boolean
  loadError: string | null
  /** Re-fetch accounts, cameras and locations after a write. */
  onChanged: () => Promise<void>
}) {
  const accountId = account?.account_id ?? null
  const isAdmin = account === null || account.role === 'admin'
  const name = account === null || account.personal ? 'Personal' : account.name

  const myVideos = videos.filter((v) => v.account_id === accountId)
  const myLocations = locations.filter((s) => s.account_id === accountId)

  const [confirmLeave, setConfirmLeave] = useState(false)

  const cameraCount = account?.video_count ?? 0
  const locationCount = account?.sublocation_count ?? 0
  const limits = [
    isAdmin && maxCameras !== null
      ? `${cameraCount} of ${maxCameras} cameras${account?.limits?.from_plan ? ' on your plan' : ''}`
      : `${cameraCount} camera${cameraCount === 1 ? '' : 's'}`,
    `${locationCount} location${locationCount === 1 ? '' : 's'}`,
  ].join(' · ')

  const paying = isPayingAccount(account)
  const unpaid = isUnpaidAccount(account)

  // Read-only (DAN-586): only NationCam staff change a plan. Nothing is
  // shown for an account with no plan.
  const plan = account?.plan
  const planLine = plan
    ? [
        `${plan.name} plan`,
        retentionShort(plan.photo_retention),
        plan.project_end_date
          ? `Project ends ${formatDay(plan.project_end_date)}`
          : '',
      ]
        .filter(Boolean)
        .join(' · ')
    : ''

  return (
    <section className="space-y-6" aria-label={`${name} account`}>
      <Panel className="flex flex-wrap items-center gap-3">
        <div className="min-w-0 flex-1">
          <div className="flex flex-wrap items-center gap-2">
            <h2 className="mb-0 font-display text-h3">{name}</h2>
            <RolePill role={isAdmin ? 'admin' : 'viewer'} />
            {!isAdmin && <span className="mono-label">View only</span>}
          </div>
          <p className="mono-label mb-0 mt-1">{limits}</p>
          {planLine && (
            <p className="mb-0 mt-1 text-xs text-subtext1">{planLine}</p>
          )}
        </div>
        {account !== null && isBilled(account.billing.state) && (
          <Link
            to="/dashboard/billing/$accountId"
            params={{ accountId: String(account.account_id) }}
            className={buttonClasses({ variant: 'secondary', size: 'sm' })}
          >
            <Receipt size={14} />
            Billing
          </Link>
        )}
        {account !== null && !account.personal && (
          <Button
            variant="secondary"
            size="sm"
            onClick={() => setConfirmLeave(true)}
          >
            <LogOut size={14} />
            Leave account
          </Button>
        )}
      </Panel>

      {unpaid && account !== null ? (
        <Panel className="flex flex-wrap items-center gap-3">
          <div className="min-w-0 flex-1" data-testid="account-unpaid">
            <p className="mb-0 text-sm font-medium text-text">
              This account is not on a plan yet
            </p>
            <p className="mb-0 text-xs text-subtext1">
              It can hold people and invitations. Locations and cameras come
              once it is on a plan.
            </p>
          </div>
          {isAdmin && (
            <Link
              to="/dashboard/start"
              search={{ account: account.account_id }}
              className={buttonClasses({ variant: 'primary', size: 'sm' })}
            >
              Finish setting up
              <ArrowRight size={14} />
            </Link>
          )}
        </Panel>
      ) : (
        <>
          <MyLocationsPanel
            locations={myLocations}
            accountId={accountId}
            canEdit={isAdmin}
            paying={paying}
            loading={loading}
            loadError={loadError}
            onChanged={onChanged}
          />
          <MyCamerasPanel
            videos={myVideos}
            locations={myLocations}
            canEdit={isAdmin}
            loading={loading}
            loadError={loadError}
            onChanged={onChanged}
          />
        </>
      )}
      {account !== null && isAdmin && (
        <MembersPanel
          accountId={account.account_id}
          accountName={name}
          cameras={myVideos}
          currentUserId={currentUserId}
        />
      )}
      {account !== null && isAdmin && (
        <ApiTokensPanel accountId={account.account_id} accountName={name} />
      )}

      {confirmLeave && account !== null && currentUserId && (
        <LeaveDialog
          accountId={account.account_id}
          accountName={name}
          userId={currentUserId}
          onLeft={async () => {
            setConfirmLeave(false)
            await onChanged()
          }}
          onCancel={() => setConfirmLeave(false)}
        />
      )}
    </section>
  )
}

function LeaveDialog({
  accountId,
  accountName,
  userId,
  onLeft,
  onCancel,
}: {
  accountId: number
  accountName: string
  userId: string
  onLeft: () => Promise<void>
  onCancel: () => void
}) {
  const { getToken } = useAuth()
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)

  const confirm = async () => {
    setBusy(true)
    setError(null)
    try {
      const token = await getToken()
      await removeAccountMember(accountId, userId, token)
      await onLeft()
    } catch (err) {
      // e.g. 409: you are the last admin of the account.
      setError(err instanceof Error ? err.message : 'Failed to leave.')
      setBusy(false)
    }
  }

  return (
    <ModalShell title="Leave account" onClose={onCancel}>
      <p className="mb-4 text-sm text-subtext1">
        Leave <span className="font-semibold text-text">{accountName}</span>?
        You lose access to its cameras and locations until someone invites you
        again.
      </p>
      {error && (
        <p
          role="alert"
          className="mb-4 rounded-r-md border-l-2 border-live bg-live-glow px-3 py-2 text-sm font-medium text-text"
        >
          {error}
        </p>
      )}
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
          {busy ? 'Leaving...' : 'Leave'}
        </button>
      </div>
    </ModalShell>
  )
}
