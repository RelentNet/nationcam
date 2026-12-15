import { useState } from 'react'
import { Link } from '@tanstack/react-router'
import {
  ArrowRight,
  CloudSun,
  Info,
  LayoutGrid,
  MapPin,
  Receipt,
} from 'lucide-react'
import type { ReactNode } from 'react'
import type { MyAccount, OwnerSublocation, OwnerVideo } from '@/lib/types'
import type { DashboardView } from '@/lib/dashboardNav'
import Button, { buttonClasses } from '@/components/Button'
import { ModalShell } from '@/components/dashboardUi'
import MyLocationsPanel from '@/components/owner/MyLocationsPanel'
import MyCamerasPanel from '@/components/owner/MyCamerasPanel'
import MembersPanel from '@/components/owner/MembersPanel'
import ApiTokensPanel from '@/components/owner/ApiTokensPanel'
import {
  OwnerCameraThumb,
  RolePill,
  StatusPill,
} from '@/components/owner/ownerUi'
import { WorkspaceHeader } from '@/components/owner/Workspace'
import { removeAccountMember } from '@/lib/api'
import { formatDay, retentionShort } from '@/lib/plans'
import { isBilled } from '@/lib/billing'
import { isPayingAccount, isUnpaidAccount } from '@/lib/onboarding'
import { accountName, administers } from '@/lib/dashboardNav'
import { useAuth } from '@/hooks/useAuth'

/* ════════════════════════════════════════════════
   Account Section (DAN-382) — one account on the
   owner dashboard, one view at a time (the sidebar in
   DashboardShell picks it): Overview, its locations,
   its cameras (read-only for a viewer), and, for an
   account admin, Team and API tokens. `account` is
   null for a brand-new user with no personal account
   yet: the views then offer the add forms, and the API
   creates the personal account on the first location.
   A company account that has not been paid for yet is
   a shell (the API refuses locations and cameras on
   it): its Overview shows a link to /dashboard/start
   and its people instead.
   ════════════════════════════════════════════════ */

const RECENT = 6

export default function AccountSection({
  account,
  view,
  onView,
  videos,
  locations,
  maxCameras,
  currentUserId,
  loading,
  loadError,
  onChanged,
  openCreate,
}: {
  account: MyAccount | null
  view: DashboardView
  onView: (view: DashboardView) => void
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
  /** Bumped by the "Add camera" shortcut. */
  openCreate: number
}) {
  const accountId = account?.account_id ?? null
  const isAdmin = administers(account)
  const name = accountName(account)

  const myVideos = videos.filter((v) => v.account_id === accountId)
  const myLocations = locations.filter((s) => s.account_id === accountId)

  const cameraCount = account?.video_count ?? myVideos.length
  const locationCount = account?.sublocation_count ?? myLocations.length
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

  const header = (
    <WorkspaceHeader
      eyebrow="My NationCam"
      title={name}
      badges={
        <>
          <span className="lg:hidden">
            <RolePill role={isAdmin ? 'admin' : 'viewer'} />
          </span>
          {!isAdmin && <span className="mono-label">View only</span>}
        </>
      }
      meta={
        <>
          <span className="num">{limits}</span>
          {planLine && (
            <span className="block sm:inline">
              <span className="hidden sm:inline"> · </span>
              {planLine}
            </span>
          )}
        </>
      }
      actions={
        account !== null &&
        isBilled(account.billing.state) && (
          <Link
            to="/dashboard/billing/$accountId"
            params={{ accountId: String(account.account_id) }}
            className={buttonClasses({ variant: 'secondary', size: 'sm' })}
          >
            <Receipt size={14} />
            Billing
          </Link>
        )
      }
    />
  )

  let body: ReactNode
  if (view === 'locations') {
    body = (
      <MyLocationsPanel
        locations={myLocations}
        accountId={accountId}
        canEdit={isAdmin}
        paying={paying}
        loading={loading}
        loadError={loadError}
        onChanged={onChanged}
      />
    )
  } else if (view === 'cameras') {
    body = (
      <MyCamerasPanel
        videos={myVideos}
        locations={myLocations}
        canEdit={isAdmin}
        loading={loading}
        loadError={loadError}
        onChanged={onChanged}
        openCreate={openCreate}
      />
    )
  } else if (view === 'team' && account !== null) {
    body = (
      <MembersPanel
        accountId={account.account_id}
        accountName={name}
        cameras={myVideos}
        currentUserId={currentUserId}
      />
    )
  } else if (view === 'tokens' && account !== null) {
    body = <ApiTokensPanel accountId={account.account_id} accountName={name} />
  } else if (unpaid && account !== null) {
    body = (
      <div className="space-y-8">
        <div className="flex flex-wrap items-center gap-4 rounded-xl border border-accent/40 bg-accent/[0.06] p-5">
          <div className="min-w-0 flex-1" data-testid="account-unpaid">
            <p className="mb-1 font-display text-body leading-6 font-semibold text-text">
              This account is not on a plan yet
            </p>
            <p className="mb-0 text-sm text-subtext1">
              It can hold people and invitations. Locations and cameras come
              once it is on a plan.
            </p>
          </div>
          {isAdmin && (
            <Link
              to="/dashboard/start"
              search={{ account: account.account_id }}
              className={buttonClasses({ variant: 'primary' })}
            >
              Finish setting up
              <ArrowRight size={14} />
            </Link>
          )}
        </div>
        {isAdmin && (
          <MembersPanel
            accountId={account.account_id}
            accountName={name}
            cameras={myVideos}
            currentUserId={currentUserId}
          />
        )}
      </div>
    )
  } else {
    body = (
      <Overview
        videos={myVideos}
        locations={myLocations}
        cameraCount={cameraCount}
        maxCameras={isAdmin ? maxCameras : null}
        planName={plan?.name ?? null}
        loading={loading}
        onView={onView}
      />
    )
  }

  return (
    <section aria-label={`${name} account`}>
      {header}
      {body}
    </section>
  )
}

/* ──── Overview ──── */

const n = (value: number) => value.toLocaleString('en-US')

function Overview({
  videos,
  locations,
  cameraCount,
  maxCameras,
  planName,
  loading,
  onView,
}: {
  videos: Array<OwnerVideo>
  locations: Array<OwnerSublocation>
  cameraCount: number
  /** Null for a viewer, who has no quota to watch. */
  maxCameras: number | null
  planName: string | null
  loading: boolean
  onView: (view: DashboardView) => void
}) {
  const { getToken } = useAuth()
  const live = videos.filter((v) => v.status === 'active').length
  const paused = videos.filter((v) => v.status === 'paused').length
  const pending = videos.filter((v) => v.status === 'pending').length
  const sitesPending = locations.filter((l) => l.status === 'pending').length
  const used = maxCameras ? Math.min(1, cameraCount / maxCameras) : 0

  // Newest first: what was just added is what someone comes back to check.
  const recentCameras = [...videos]
    .sort((a, b) => b.created_at.localeCompare(a.created_at))
    .slice(0, RECENT)
  const recentSites = [...locations]
    .sort((a, b) => b.created_at.localeCompare(a.created_at))
    .slice(0, RECENT)

  return (
    <div className="space-y-8">
      <div className="grid grid-cols-2 gap-3 xl:grid-cols-4">
        <Kpi
          label="Cameras live"
          value={n(live)}
          suffix={`/ ${n(videos.length)}`}
          note={
            [
              paused > 0 && `${n(paused)} paused`,
              pending > 0 && `${n(pending)} in review`,
            ]
              .filter(Boolean)
              .join(' · ') ||
            (videos.length === 0 ? 'No cameras yet' : 'All in service')
          }
          loading={loading}
          onClick={() => onView('cameras')}
        />
        <Kpi
          label="Sites"
          value={n(locations.length)}
          note={
            sitesPending > 0
              ? `${n(sitesPending)} in review`
              : locations.length === 0
                ? 'No sites yet'
                : 'All approved'
          }
          loading={loading}
          onClick={() => onView('locations')}
        />
        <Kpi
          wide
          label={planName ? `${planName} plan` : 'Camera allowance'}
          value={n(cameraCount)}
          suffix={maxCameras !== null ? `of ${n(maxCameras)}` : undefined}
          note={
            maxCameras === null
              ? 'Cameras you can watch'
              : `${n(Math.max(0, maxCameras - cameraCount))} left to add`
          }
          meter={maxCameras !== null ? used : undefined}
          loading={loading}
          onClick={() => onView('cameras')}
        />
        <Link
          to="/dashboard/overwatch"
          className="group col-span-2 flex min-w-0 flex-col justify-between rounded-xl border border-accent/40 sm:col-span-1 xl:col-span-1 bg-accent/[0.06] p-5 no-underline transition-colors duration-150 hover:border-accent"
        >
          <span className="flex items-center justify-between gap-2">
            <span className="mono-label text-accent-ink">Overwatch</span>
            <LayoutGrid size={16} className="text-accent" aria-hidden="true" />
          </span>
          <span className="mt-3 font-display text-lg leading-6 font-semibold text-text">
            Open the camera wall
          </span>
          <span className="mt-2 inline-flex items-center gap-1.5 text-xs font-semibold text-accent-ink">
            Every camera, live status
            <ArrowRight
              size={14}
              aria-hidden="true"
              className="transition-transform duration-150 group-hover:translate-x-0.5"
            />
          </span>
        </Link>
      </div>

      <div className="grid grid-cols-1 items-start gap-6 xl:grid-cols-[minmax(0,7fr)_minmax(0,5fr)]">
        <Card
          title="Recent cameras"
          action="All cameras"
          onAction={() => onView('cameras')}
        >
          {loading ? (
            <RowSkeleton />
          ) : recentCameras.length === 0 ? (
            <Empty text="No cameras yet. Add a site, then a camera to it." />
          ) : (
            <ul className="m-0 list-none divide-y divide-border p-0">
              {recentCameras.map((v) => (
                <li key={v.video_id}>
                  <Link
                    to="/dashboard/cameras/$videoId"
                    params={{ videoId: String(v.video_id) }}
                    className="flex items-center gap-3 px-4 py-3 no-underline transition-colors duration-150 hover:bg-surface1/50 sm:px-5"
                  >
                    <OwnerCameraThumb video={v} getToken={getToken} />
                    <span className="min-w-0 flex-1">
                      <span className="block truncate text-sm font-semibold text-text">
                        {v.title}
                      </span>
                      <span className="block truncate font-mono text-xs text-subtext1">
                        {v.sublocation_name || v.state_name}
                      </span>
                    </span>
                    <StatusPill status={v.status} />
                  </Link>
                </li>
              ))}
            </ul>
          )}
        </Card>

        <Card
          title="Sites"
          action="All sites"
          onAction={() => onView('locations')}
        >
          {loading ? (
            <RowSkeleton />
          ) : recentSites.length === 0 ? (
            <Empty text="No sites yet. A site is where your cameras stand." />
          ) : (
            <ul className="m-0 list-none divide-y divide-border p-0">
              {recentSites.map((l) => {
                const inner = (
                  <>
                    <span className="flex h-9 w-9 shrink-0 items-center justify-center rounded-md bg-surface1 text-subtext1">
                      {l.status === 'approved' ? (
                        <CloudSun size={16} aria-hidden="true" />
                      ) : (
                        <MapPin size={16} aria-hidden="true" />
                      )}
                    </span>
                    <span className="min-w-0 flex-1">
                      <span className="block truncate text-sm font-semibold text-text">
                        {l.name}
                      </span>
                      <span className="num block truncate font-mono text-xs text-subtext1">
                        {l.state_name} · {l.video_count}{' '}
                        {l.video_count === 1 ? 'camera' : 'cameras'}
                      </span>
                    </span>
                    <StatusPill status={l.status} />
                  </>
                )
                const row =
                  'flex items-center gap-3 px-4 py-3 sm:px-5 no-underline'
                return (
                  <li key={l.sublocation_id}>
                    {l.status === 'approved' ? (
                      <Link
                        to="/dashboard/sites/$locationId"
                        params={{ locationId: String(l.sublocation_id) }}
                        className={`${row} transition-colors duration-150 hover:bg-surface1/50`}
                      >
                        {inner}
                      </Link>
                    ) : (
                      <div className={row}>{inner}</div>
                    )}
                  </li>
                )
              })}
            </ul>
          )}
        </Card>
      </div>

      <HowReviewWorks />
    </div>
  )
}

function Kpi({
  label,
  value,
  suffix,
  note,
  meter,
  wide = false,
  loading,
  onClick,
}: {
  /** Spans both columns of the phone grid. */
  wide?: boolean
  label: string
  value: string
  suffix?: string
  note: string
  /** 0..1: draws a usage bar under the number. */
  meter?: number
  loading: boolean
  onClick: () => void
}) {
  return (
    <button
      type="button"
      onClick={onClick}
      className={`group flex min-w-0 flex-col rounded-xl border border-border bg-surface0 p-4 text-left sm:p-5 ${wide ? 'col-span-2 sm:col-span-1' : ''} transition-colors duration-150 hover:border-border-strong`}
    >
      <span className="flex w-full items-center justify-between gap-2">
        <span className="mono-label truncate">{label}</span>
        <ArrowRight
          size={14}
          aria-hidden="true"
          className="shrink-0 text-subtext0 transition-colors duration-150 group-hover:text-accent"
        />
      </span>
      {loading ? (
        <>
          <span className="mt-3 block h-8 w-16 animate-pulse rounded bg-surface1" />
          <span className="mt-2 block h-4 w-32 animate-pulse rounded bg-surface1" />
        </>
      ) : (
        <>
          <span className="mt-3 flex items-baseline gap-2">
            <span className="num text-3xl leading-8 font-bold text-text">
              {value}
            </span>
            {suffix && (
              <span className="num text-sm text-subtext1">{suffix}</span>
            )}
          </span>
          {meter !== undefined && (
            <span
              className="mt-3 block h-1.5 w-full overflow-hidden rounded-full bg-surface1"
              role="meter"
              aria-label={label}
              aria-valuemin={0}
              aria-valuemax={100}
              aria-valuenow={Math.round(meter * 100)}
            >
              <span
                className={`block h-full rounded-full ${meter >= 1 ? 'bg-live' : 'bg-accent'}`}
                style={{ width: `${Math.max(meter * 100, 2)}%` }}
              />
            </span>
          )}
          <span className="mt-2 block truncate text-xs leading-4 text-subtext1">
            {note}
          </span>
        </>
      )}
    </button>
  )
}

function Card({
  title,
  action,
  onAction,
  children,
}: {
  title: string
  action: string
  onAction: () => void
  children: ReactNode
}) {
  return (
    <div className="min-w-0 overflow-hidden rounded-xl border border-border bg-surface0">
      <div className="flex h-12 items-center justify-between gap-3 border-b border-border px-4 sm:px-5">
        <h2 className="mb-0 font-display text-body leading-6 font-semibold text-text">
          {title}
        </h2>
        <button
          type="button"
          onClick={onAction}
          className="inline-flex h-8 items-center gap-1.5 text-[13px] font-semibold text-subtext1 transition-colors duration-150 hover:text-accent-ink"
        >
          {action}
          <ArrowRight size={14} aria-hidden="true" />
        </button>
      </div>
      {children}
    </div>
  )
}

function RowSkeleton() {
  return (
    <div className="divide-y divide-border">
      {[0, 1, 2].map((i) => (
        <div key={i} className="flex items-center gap-3 px-4 py-3 sm:px-5">
          <span className="h-12 w-[84px] shrink-0 animate-pulse rounded-md bg-surface1" />
          <span className="flex-1 space-y-2">
            <span className="block h-4 w-36 animate-pulse rounded bg-surface1" />
            <span className="block h-3 w-24 animate-pulse rounded bg-surface1" />
          </span>
        </div>
      ))}
    </div>
  )
}

function Empty({ text }: { text: string }) {
  return <p className="mono-label mb-0 px-5 py-12 text-center">{text}</p>
}

function HowReviewWorks() {
  return (
    <div className="flex items-start gap-3 rounded-xl border border-border px-5 py-4">
      <Info size={16} className="mt-0.5 shrink-0 text-subtext1" />
      <p className="mb-0 text-sm text-subtext1">
        <span className="font-medium text-text">How review works:</span> a new
        public location or camera starts in review and stays hidden until
        NationCam approves it. On a company account with a plan, a private
        location and its cameras are ready at once and only that account's
        people can see them. A rejected item shows the reviewer's note so you
        know what to change.
      </p>
    </div>
  )
}

/* ──── Leave ──── */

export function LeaveDialog({
  accountId,
  accountName: name,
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
        Leave <span className="font-semibold text-text">{name}</span>? You lose
        access to its cameras and locations until someone invites you again.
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
