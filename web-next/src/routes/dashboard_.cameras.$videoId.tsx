import { Link, createFileRoute } from '@tanstack/react-router'
import { useEffect, useRef, useState } from 'react'
import {
  CloudSun,
  Download,
  LayoutGrid,
  Loader2,
  Pause,
  RefreshCw,
  Snowflake,
  VideoOff,
  X,
} from 'lucide-react'
import type {
  CameraService,
  Frame,
  MyAccount,
  OwnerVideoStatus,
  Visibility,
} from '@/lib/types'
import type { Projection } from '@/lib/dewarp/projection'
import { isPrivateCamera } from '@/lib/types'
import { photoEvery } from '@/lib/capture'
import { useAuth } from '@/hooks/useAuth'
import { identityKey } from '@/lib/dashboardNav'
import { usePrivateImage } from '@/hooks/usePrivateImage'
import { buttonClasses } from '@/components/Button'
import Dropdown from '@/components/Dropdown'
import SiteConditions from '@/components/site/SiteConditions'
import SnapshotStrip from '@/components/SnapshotStrip'
import StreamPlayer from '@/components/StreamPlayer'
import { StatusPill, VisibilityPill } from '@/components/owner/ownerUi'
import BillingBanner from '@/components/owner/BillingBanner'
import {
  AuthPending,
  SignInCard,
  WorkspaceHeader,
  WorkspaceLoading,
  WorkspaceNotice,
  WorkspacePage,
  WorkspaceSection,
  crumbLink,
} from '@/components/owner/Workspace'
import {
  fetchMyAccounts,
  fetchMyVideo,
  fetchPrivateFrameDays,
  fetchPrivateFrames,
  fetchPrivateImage,
  privateVideoPath,
} from '@/lib/api'

/**
 * The page a member opens from /dashboard to watch a camera they can view —
 * private ones included (DAN-383). The live player asks for its stream token
 * with the caller's bearer token; the latest still and the archive come from
 * the bearer-authenticated `/private/videos/{id}/…` routes and are shown from
 * object URLs, since an `<img>` cannot send a header. The archive is the
 * public camera page's still viewer (`SnapshotStrip`, in its member mode) over
 * one day at a time. DAN-207's Overwatch links here.
 *
 * `/dashboard_` (trailing underscore) keeps this route out of the dashboard's
 * layout: it is its own page, at `/dashboard/cameras/$videoId`.
 */
export const Route = createFileRoute('/dashboard_/cameras/$videoId')({
  ssr: false,
  component: PrivateCameraRoute,
})

/** What the page needs of a camera; `OwnerVideo` and the admin `Video` both fit. */
interface WatchCamera {
  video_id: number
  title: string
  src: string
  type: string
  status: OwnerVideoStatus
  state_name: string
  sublocation_name: string
  sublocation_id?: number | null
  visibility?: Visibility
  sublocation_visibility?: Visibility | ''
  projection?: Projection | null
  capture_interval_minutes?: number
  account_id?: number | null
  service?: CameraService
}

/** "2026-09-26" → "Sat, Sep 26" (UTC so the calendar date never shifts). */
function dayLabel(date: string): string {
  return new Date(`${date}T00:00:00Z`).toLocaleDateString('en-US', {
    weekday: 'short',
    month: 'short',
    day: 'numeric',
    timeZone: 'UTC',
  })
}

/** "14:15" → "2:15 PM". */
function timeLabel(time: string): string {
  const [h, m] = time.split(':').map(Number)
  const period = h >= 12 ? 'PM' : 'AM'
  const hour12 = h % 12 === 0 ? 12 : h % 12
  return `${hour12}:${String(m).padStart(2, '0')} ${period}`
}

/* ════════════════════════════════════════════════
   Auth gate — same shape as /dashboard
   ════════════════════════════════════════════════ */

function PrivateCameraRoute() {
  const { videoId } = Route.useParams()
  const { isAuthenticated, isLoading, login, user } = useAuth()

  // The auth state may report loading more than once; once the first
  // check settles, never unmount the page for it (see routes/dashboard.tsx).
  const authSettled = useRef(false)
  if (!isLoading) authSettled.current = true

  if (!authSettled.current) return <AuthPending />

  if (!isAuthenticated)
    return (
      <SignInCard
        text="This camera is only available to its team."
        onLogin={login}
      />
    )

  return <PrivateCameraPage key={identityKey(user)} id={Number(videoId)} />
}

/* ════════════════════════════════════════════════
   Page
   ════════════════════════════════════════════════ */

function PrivateCameraPage({ id }: { id: number }) {
  const { getToken, isAdmin } = useAuth()
  const [camera, setCamera] = useState<WatchCamera | null>(null)
  // The caller's accounts, for the billing warning of this camera's account.
  const [accounts, setAccounts] = useState<Array<MyAccount>>([])
  const [state, setState] = useState<'loading' | 'ready' | 'missing' | 'error'>(
    'loading',
  )
  const [error, setError] = useState('')

  // Fetch once per camera. Deliberately not keyed on isAdmin: the loading
  // flicker described in routes/dashboard.tsx would refetch in a loop.
  useEffect(() => {
    const run = { cancelled: false }
    setState('loading')
    ;(async () => {
      try {
        const token = await getToken()
        // One call answers for a member (the same rule the private image
        // routes enforce) and for NationCam staff, who may open any camera
        // for support. Anyone else gets "not found".
        const found: WatchCamera | null = await fetchMyVideo(id, token)
        if (run.cancelled) return
        setCamera(found)
        setState(found ? 'ready' : 'missing')
        // Only the warning needs these; the page works without them.
        if (found) {
          fetchMyAccounts(token)
            .then((list) => {
              if (!run.cancelled) setAccounts(list)
            })
            .catch(() => undefined)
        }
      } catch (err) {
        if (run.cancelled) return
        setError(err instanceof Error ? err.message : 'Failed to load.')
        setState('error')
      }
    })()
    return () => {
      run.cancelled = true
    }
  }, [id])

  const crumbs = (title: string, site?: { id: number; name: string }) => [
    <Link key="d" to="/dashboard" className={crumbLink}>
      Dashboard
    </Link>,
    site ? (
      <Link
        key="s"
        to="/dashboard/sites/$locationId"
        params={{ locationId: String(site.id) }}
        className={crumbLink}
      >
        {site.name}
      </Link>
    ) : (
      <Link key="o" to="/dashboard/overwatch" className={crumbLink}>
        Overwatch
      </Link>
    ),
    title,
  ]

  if (state === 'loading') {
    return (
      <WorkspacePage crumbs={crumbs('Camera')}>
        <WorkspaceLoading />
      </WorkspacePage>
    )
  }

  if (state !== 'ready' || !camera) {
    return (
      <WorkspacePage crumbs={crumbs('Camera')}>
        <WorkspaceNotice
          icon={<VideoOff size={18} />}
          title={
            state === 'error'
              ? 'Could not load this camera'
              : 'Camera not found'
          }
          action={
            <Link
              to="/dashboard"
              className={buttonClasses({ variant: 'primary' })}
            >
              Back to my cameras
            </Link>
          }
        >
          {state === 'error'
            ? error
            : "It doesn't exist, or your account doesn't have access to it."}
        </WorkspaceNotice>
      </WorkspacePage>
    )
  }

  const site =
    camera.sublocation_id != null
      ? {
          id: camera.sublocation_id,
          name: camera.sublocation_name || 'Site',
        }
      : undefined

  return (
    <WorkspacePage crumbs={crumbs(camera.title, site)}>
      <WorkspaceHeader
        eyebrow={isPrivateCamera(camera) ? 'Private camera' : 'Camera'}
        title={camera.title}
        badges={
          <>
            <StatusPill status={camera.status} />
            <VisibilityPill isPrivate={isPrivateCamera(camera)} />
          </>
        }
        meta={
          <span className="font-mono text-xs">
            {camera.state_name}
            {camera.sublocation_name ? ` · ${camera.sublocation_name}` : ''}
            {' · '}
            {photoEvery(camera.capture_interval_minutes)}
          </span>
        }
        actions={
          <>
            {site && (
              <Link
                to="/dashboard/sites/$locationId"
                params={{ locationId: String(site.id) }}
                className={buttonClasses({ variant: 'secondary', size: 'sm' })}
                data-testid="site-page-link"
              >
                <CloudSun size={14} />
                Site weather and history
              </Link>
            )}
            <Link
              to="/dashboard/overwatch"
              className={buttonClasses({ variant: 'secondary', size: 'sm' })}
            >
              <LayoutGrid size={14} />
              Overwatch
            </Link>
          </>
        }
      />

      <BillingBanner
        accounts={accounts}
        only={camera.account_id ?? -1}
        className="mb-6"
      />

      {/* A frozen camera (DAN-627) is refused its stream, stills and frames
          by the API, so none is asked for. NationCam staff still see it. */}
      {camera.service === 'frozen' && !isAdmin ? (
        <FrozenSection />
      ) : (
        <div className="space-y-10">
          <LiveSection camera={camera} getToken={getToken} />
          {/* Keyed by location: a camera at another location gets a fresh
              panel, so nothing shown or polled belongs to the previous one. */}
          {camera.sublocation_id != null && (
            <SiteConditions
              key={camera.sublocation_id}
              locationId={camera.sublocation_id}
              name={camera.sublocation_name}
              getToken={getToken}
              title="Conditions here"
            />
          )}
          <Archive
            videoId={camera.video_id}
            title={camera.title}
            every={photoEvery(camera.capture_interval_minutes)}
          />
        </div>
      )}
    </WorkspacePage>
  )
}

/** What stands in for the player, the still and the archive of a camera
 *  whose account is not in service. */
function FrozenSection() {
  return (
    <section data-testid="camera-frozen">
      <div className="stream-player aspect-video max-w-5xl">
        <div className="absolute inset-0 flex flex-col items-center justify-center gap-3 bg-crust/50 px-6 text-center">
          <Snowflake size={28} className="text-overlay1" />
          <p className="mb-0 font-sans font-semibold text-text">
            This camera is frozen
          </p>
          <p className="mb-0 max-w-md text-sm text-subtext1">
            Its account's payment is overdue, so the camera cannot be watched
            and is not being photographed. The photos already taken are kept,
            and everything comes back when the bill is paid.
          </p>
        </div>
      </div>
    </section>
  )
}

/* ════════════════════════════════════════════════
   Live player + latest still
   ════════════════════════════════════════════════ */

function LiveSection({
  camera,
  getToken,
}: {
  camera: WatchCamera
  getToken: () => Promise<string | null>
}) {
  const [reloadKey, setReloadKey] = useState(0)
  // No player is ever built from an empty address: a frozen camera comes
  // with none (DAN-627), and staff who are members of its account get that
  // same row.
  const hasAddress = camera.src !== ''
  const live = camera.status === 'active' && hasAddress
  const watchable = camera.status === 'active' || camera.status === 'paused'
  const still = usePrivateImage(
    watchable ? privateVideoPath(camera.video_id, 'snapshot.jpg?w=640') : null,
    getToken,
    reloadKey,
  )

  return (
    <section className="grid gap-6 xl:grid-cols-[minmax(0,3fr)_minmax(0,1fr)]">
      <div className="min-w-0">
        {live ? (
          <StreamPlayer
            src={camera.src}
            type={camera.type}
            autoplay
            muted
            controls
            fluid
            live
            videoId={camera.video_id}
            poster={still.url ?? undefined}
            getToken={getToken}
            projection={camera.projection}
          />
        ) : (
          <div className="stream-player aspect-video">
            {still.url && (
              <img
                src={still.url}
                alt=""
                className="h-full w-full object-cover opacity-30"
              />
            )}
            <div className="absolute inset-0 flex flex-col items-center justify-center gap-3 bg-crust/50 px-6 text-center">
              <Pause size={28} className="text-overlay1" />
              <p className="mb-0 font-sans font-semibold text-text">
                {camera.status === 'paused'
                  ? 'This camera has been paused'
                  : camera.status === 'active'
                    ? 'This camera cannot be watched right now'
                    : 'This camera is not live yet'}
              </p>
              <p className="mb-0 text-sm text-subtext1">
                {camera.status === 'paused'
                  ? 'Its stream is stopped. Resume it from your dashboard to watch live.'
                  : camera.status === 'active'
                    ? 'Its stream is stopped while the account is not in service.'
                    : 'A camera can be watched once it has been approved and is running.'}
              </p>
            </div>
          </div>
        )}
      </div>

      <div className="self-start rounded-xl border border-border bg-surface0 p-4">
        <div className="mb-3 flex items-center justify-between gap-2">
          <p className="mono-label mb-0">Latest still</p>
          {watchable && (
            <button
              type="button"
              onClick={() => setReloadKey((k) => k + 1)}
              disabled={still.loading}
              className="inline-flex items-center gap-1 font-mono text-xs font-medium text-accent-ink hover:underline disabled:opacity-50"
            >
              <RefreshCw
                size={12}
                className={still.loading ? 'animate-spin' : ''}
              />
              Refresh
            </button>
          )}
        </div>
        <div className="aspect-video overflow-hidden rounded-lg bg-crust">
          {still.url ? (
            <img
              src={still.url}
              alt={`${camera.title}, latest still`}
              className="h-full w-full object-cover"
            />
          ) : (
            <div className="flex h-full items-center justify-center px-4 text-center text-xs text-subtext0">
              {!watchable
                ? 'No still until the camera is live.'
                : still.loading
                  ? 'Loading…'
                  : 'The latest still is not available right now.'}
            </div>
          )}
        </div>
      </div>
    </section>
  )
}

/* ════════════════════════════════════════════════
   Archive — day picker and the still viewer
   ════════════════════════════════════════════════ */

function Archive({
  videoId,
  title,
  every,
}: {
  videoId: number
  title: string
  /** "Photo every N min", from the camera's capture interval. */
  every: string
}) {
  const { getToken } = useAuth()
  const [days, setDays] = useState<Array<string> | null>(null)
  const [day, setDay] = useState<string | null>(null)
  // The frames of `loaded.day`; null while a day's listing is on its way.
  const [loaded, setLoaded] = useState<{
    day: string
    frames: Array<Frame>
  } | null>(null)
  const [open, setOpen] = useState<Frame | null>(null)

  // Days with stills, newest first; the newest one opens by default.
  useEffect(() => {
    const run = { cancelled: false }
    ;(async () => {
      const token = await getToken()
      const list = await fetchPrivateFrameDays(videoId, token)
      if (run.cancelled) return
      setDays(list)
      setDay(list[0] ?? null)
    })()
    return () => {
      run.cancelled = true
    }
  }, [videoId])

  useEffect(() => {
    setLoaded(null)
    if (!day) return
    const run = { cancelled: false }
    ;(async () => {
      const token = await getToken()
      // With each still's recorded conditions, shown under the picture.
      const res = await fetchPrivateFrames(videoId, day, token, true)
      if (run.cancelled) return
      setLoaded({ day, frames: res.frames })
    })()
    return () => {
      run.cancelled = true
    }
  }, [videoId, day])

  return (
    <WorkspaceSection
      id="camera-archive"
      title="Snapshot archive"
      note={`${every}. Scrub or play through a day; only your team can see them.`}
      actions={
        days &&
        days.length > 0 && (
          <div className="w-56">
            <Dropdown
              label="Day"
              options={days.map((d) => ({ value: d, label: dayLabel(d) }))}
              selectedValue={day ?? days[0]}
              onSelect={(val) => setDay(String(val))}
            />
          </div>
        )
      }
    >
      {days === null ? (
        <p className="text-subtext0">Loading…</p>
      ) : days.length === 0 ? (
        <p className="text-subtext0">
          No archived stills yet — check back once the camera has been running a
          while.
        </p>
      ) : (
        <>
          {!loaded ? (
            <p className="text-subtext0">Loading…</p>
          ) : loaded.frames.length === 0 ? (
            <p className="text-subtext0">
              No stills were captured on {dayLabel(loaded.day)}.
            </p>
          ) : (
            // Keyed by day: a new day starts the viewer again at its last still.
            <SnapshotStrip
              key={loaded.day}
              sublocationName={title}
              frames={loaded.frames}
              member={{
                getToken,
                dayLabel: dayLabel(loaded.day),
                onOpen: setOpen,
              }}
            />
          )}
        </>
      )}

      {open && (
        <Lightbox
          frame={open}
          title={title}
          getToken={getToken}
          onClose={() => setOpen(null)}
        />
      )}
    </WorkspaceSection>
  )
}

/** The full-size frame, fetched with the bearer when opened, with Download. */
function Lightbox({
  frame,
  title,
  getToken,
  onClose,
}: {
  frame: Frame
  title: string
  getToken: () => Promise<string | null>
  onClose: () => void
}) {
  const full = usePrivateImage(frame.url, getToken)
  const [downloading, setDownloading] = useState(false)

  const download = async () => {
    setDownloading(true)
    try {
      const blob = await fetchPrivateImage(frame.url, await getToken())
      const url = URL.createObjectURL(blob)
      const a = document.createElement('a')
      a.href = url
      a.download = frame.url.split('/').slice(-3).join('-')
      document.body.appendChild(a)
      a.click()
      a.remove()
      URL.revokeObjectURL(url)
    } catch {
      /* the button simply re-enables */
    } finally {
      setDownloading(false)
    }
  }

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') onClose()
    }
    document.addEventListener('keydown', onKey)
    return () => document.removeEventListener('keydown', onKey)
  }, [onClose])

  return (
    <div
      role="dialog"
      aria-modal="true"
      aria-label={`${title} still at ${timeLabel(frame.time)}`}
      className="fixed inset-0 z-50 flex items-center justify-center bg-crust/90 p-4"
      onClick={onClose}
    >
      <button
        type="button"
        onClick={onClose}
        aria-label="Close"
        className="absolute top-4 right-4 flex h-9 w-9 items-center justify-center rounded-md bg-surface0 text-text"
      >
        <X size={18} />
      </button>
      <div
        className="max-h-full max-w-5xl"
        onClick={(e) => e.stopPropagation()}
      >
        {full.url ? (
          <img
            src={full.url}
            alt={`${title} still at ${timeLabel(frame.time)}`}
            className="max-h-[85vh] w-auto rounded-lg"
          />
        ) : (
          <p className="mb-0 font-mono text-sm text-subtext1">
            {full.failed ? 'This still could not be loaded.' : 'Loading…'}
          </p>
        )}
        <div className="mt-2 flex items-center justify-center gap-4 font-mono text-xs text-subtext1">
          <span className="tabular-nums">{timeLabel(frame.time)}</span>
          <button
            type="button"
            onClick={download}
            disabled={downloading}
            className="inline-flex items-center gap-1 font-medium text-accent-ink hover:underline disabled:opacity-50"
          >
            {downloading ? (
              <Loader2 size={12} className="animate-spin" />
            ) : (
              <Download size={12} />
            )}
            Download
          </button>
        </div>
      </div>
    </div>
  )
}
