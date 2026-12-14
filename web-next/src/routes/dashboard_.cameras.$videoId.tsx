import { Link, createFileRoute } from '@tanstack/react-router'
import { useEffect, useRef, useState } from 'react'
import {
  ArrowLeft,
  Download,
  Loader2,
  LogIn,
  Pause,
  RefreshCw,
  Snowflake,
  X,
} from 'lucide-react'
import type {
  Alert,
  CameraService,
  Frame,
  LightningResult,
  MyAccount,
  OwnerVideoStatus,
  Visibility,
  Weather,
} from '@/lib/types'
import type { Projection } from '@/lib/dewarp/projection'
import { isPrivateCamera } from '@/lib/types'
import { photoEvery } from '@/lib/capture'
import { useAuth } from '@/hooks/useAuth'
import { usePrivateImage } from '@/hooks/usePrivateImage'
import Button, { buttonClasses } from '@/components/Button'
import Dropdown from '@/components/Dropdown'
import Panel from '@/components/ui/Panel'
import SectionHead from '@/components/ui/SectionHead'
import NowPanel, { AlertsBanner, LightningCard } from '@/components/NowPanel'
import SnapshotStrip from '@/components/SnapshotStrip'
import StreamPlayer from '@/components/StreamPlayer'
import { StatusPill, VisibilityPill } from '@/components/owner/ownerUi'
import BillingBanner from '@/components/owner/BillingBanner'
import {
  fetchMyAccounts,
  fetchMyVideo,
  fetchPrivateFrameDays,
  fetchPrivateFrames,
  fetchPrivateImage,
  fetchSiteAlerts,
  fetchSiteLightning,
  fetchSiteWeather,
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
  const { isAuthenticated, isLoading, login } = useAuth()

  // The auth state may report loading more than once; once the first
  // check settles, never unmount the page for it (see routes/dashboard.tsx).
  const authSettled = useRef(false)
  if (!isLoading) authSettled.current = true

  if (!authSettled.current) {
    return (
      <div className="flex min-h-[60vh] items-center justify-center">
        <Loader2 size={22} className="animate-spin text-subtext0" />
      </div>
    )
  }

  if (!isAuthenticated) {
    return (
      <div className="flex min-h-[60vh] items-center justify-center px-4">
        <div className="w-full max-w-sm">
          <Panel accentTop padding="lg">
            <div className="mb-6 flex flex-col items-center gap-3 text-center">
              <LogIn size={24} className="text-accent" />
              <h2 className="mb-0 font-display text-h3">Sign in to watch</h2>
              <p className="mb-0 text-sm text-subtext1">
                This camera is only available to its team.
              </p>
            </div>
            <Button size="lg" block onClick={login}>
              Sign In
            </Button>
          </Panel>
        </div>
      </div>
    )
  }

  return <PrivateCameraPage id={Number(videoId)} />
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

  const back = (
    <Link
      to="/dashboard"
      className="mb-6 inline-flex items-center gap-1.5 font-mono text-xs text-label transition-colors hover:text-accent-ink"
    >
      <ArrowLeft size={13} />
      My NationCam
    </Link>
  )

  if (state === 'loading') {
    return (
      <div className="page-container">
        {back}
        <div className="flex min-h-[40vh] items-center justify-center">
          <Loader2 size={22} className="animate-spin text-subtext0" />
        </div>
      </div>
    )
  }

  if (state !== 'ready' || !camera) {
    return (
      <div className="page-container">
        {back}
        <Panel className="mx-auto max-w-md text-center">
          <h2 className="mb-1 font-display text-h3">
            {state === 'error'
              ? 'Could not load this camera'
              : 'Camera not found'}
          </h2>
          <p className="mb-4 text-sm text-subtext1">
            {state === 'error'
              ? error
              : "It doesn't exist, or your account doesn't have access to it."}
          </p>
          <Link
            to="/dashboard"
            className={buttonClasses({ variant: 'primary' })}
          >
            Back to my cameras
          </Link>
        </Panel>
      </div>
    )
  }

  return (
    <div className="page-container page-enter space-y-8">
      <div>
        {back}
        <SectionHead
          as="h1"
          eyebrow="Private camera"
          title={camera.title}
          body={
            <div className="flex flex-wrap items-center gap-2">
              <p className="mono-label mb-0">
                {camera.state_name}
                {camera.sublocation_name ? ` · ${camera.sublocation_name}` : ''}
                {' · '}
                {photoEvery(camera.capture_interval_minutes)}
              </p>
              <StatusPill status={camera.status} />
              <VisibilityPill isPrivate={isPrivateCamera(camera)} />
            </div>
          }
          className="mb-0"
        />
      </div>

      <BillingBanner accounts={accounts} only={camera.account_id ?? -1} />

      {/* A frozen camera (DAN-627) is refused its stream, stills and frames
          by the API, so none is asked for. NationCam staff still see it. */}
      {camera.service === 'frozen' && !isAdmin ? (
        <FrozenSection />
      ) : (
        <>
          <LiveSection camera={camera} getToken={getToken} />
          {/* Keyed by location: a camera at another location gets a fresh
              panel, so nothing shown or polled belongs to the previous one. */}
          {camera.sublocation_id != null && (
            <SiteConditions
              key={camera.sublocation_id}
              locationId={camera.sublocation_id}
              name={camera.sublocation_name}
              getToken={getToken}
            />
          )}
          <Archive videoId={camera.video_id} title={camera.title} />
        </>
      )}
    </div>
  )
}

/** What stands in for the player, the still and the archive of a camera
 *  whose account is not in service. */
function FrozenSection() {
  return (
    <section data-testid="camera-frozen">
      <div className="stream-player aspect-video max-w-4xl shadow-xl">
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
   Site conditions (DAN-588)
   ════════════════════════════════════════════════ */

/** The weather is asked for again this often while the tab is visible; the
 *  API keeps a reading for ten minutes. */
const SITE_WEATHER_REFRESH_MS = 10 * 60_000

/**
 * Weather, satellite lightning and NWS alerts at the camera's location, read
 * by location id with the caller's bearer token, so it works for a private
 * location (the public panel reads by slug, which a private location does
 * not have). Renders nothing when there is nothing to show: a location with
 * no coordinates, or one the API refuses (a private location of an account
 * the viewer does not belong to; a public one is answered for anyone who may
 * view a camera there). The caller keys it by `locationId`: the readers
 * below are made once for the id it was mounted with.
 */
function SiteConditions({
  locationId,
  name,
  getToken,
}: {
  locationId: number
  name: string
  getToken: () => Promise<string | null>
}) {
  // Read at call time so a new function identity never re-runs the effect.
  const getTokenRef = useRef(getToken)
  getTokenRef.current = getToken
  const [weather, setWeather] = useState<Weather | null>(null)
  const [lightning, setLightning] = useState<LightningResult>(null)
  const [alerts, setAlerts] = useState<Array<Alert>>([])

  const member = useRef({
    refetchAlerts: async () =>
      fetchSiteAlerts(locationId, await getTokenRef.current()),
    refetchLightning: async () =>
      fetchSiteLightning(locationId, await getTokenRef.current()),
  }).current

  useEffect(() => {
    const run = { cancelled: false }
    const loadWeather = async () => {
      const next = await fetchSiteWeather(
        locationId,
        await getTokenRef.current(),
      )
      // Keep the last reading if a later one fails.
      if (!run.cancelled && next) setWeather(next)
    }
    ;(async () => {
      const token = await getTokenRef.current()
      const [w, l, a] = await Promise.all([
        fetchSiteWeather(locationId, token),
        fetchSiteLightning(locationId, token),
        fetchSiteAlerts(locationId, token),
      ])
      if (run.cancelled) return
      setWeather(w)
      setLightning(l)
      setAlerts(a)
    })().catch(() => undefined)
    const timer = setInterval(() => {
      if (document.visibilityState !== 'hidden')
        loadWeather().catch(() => undefined)
    }, SITE_WEATHER_REFRESH_MS)
    return () => {
      run.cancelled = true
      clearInterval(timer)
    }
  }, [locationId])

  const key = `loc:${locationId}`
  if (weather) {
    return (
      <section className="max-w-xl" data-testid="site-conditions">
        <NowPanel
          weather={weather}
          sublocation={{ name: name || 'this site', slug: key }}
          lightning={lightning}
          alerts={alerts}
          member={member}
        />
      </section>
    )
  }
  // No weather (its source is down): lightning and alerts still stand alone.
  if (lightning === null && alerts.length === 0) return null
  return (
    <section className="max-w-xl" data-testid="site-conditions">
      <AlertsBanner
        slug={key}
        initial={alerts}
        standalone
        refetch={member.refetchAlerts}
      />
      {lightning !== null && (
        <Panel>
          <LightningCard
            slug={key}
            initial={lightning}
            refetch={member.refetchLightning}
          />
        </Panel>
      )}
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
    <section className="grid gap-6 lg:grid-cols-[minmax(0,2fr)_minmax(0,1fr)]">
      <div>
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
            className="shadow-xl"
            projection={camera.projection}
          />
        ) : (
          <div className="stream-player aspect-video shadow-xl">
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

      <Panel className="self-start">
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
      </Panel>
    </section>
  )
}

/* ════════════════════════════════════════════════
   Archive — day picker and the still viewer
   ════════════════════════════════════════════════ */

function Archive({ videoId, title }: { videoId: number; title: string }) {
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
    <section>
      <SectionHead
        eyebrow="Archive"
        title="Snapshot archive"
        body="Stills captured every 15 minutes. Scrub or play through a day; only your team can see them."
        className="mb-6"
      />

      {days === null ? (
        <p className="text-subtext0">Loading…</p>
      ) : days.length === 0 ? (
        <p className="text-subtext0">
          No archived stills yet — check back once the camera has been running a
          while.
        </p>
      ) : (
        <>
          <div className="mb-6 max-w-xs">
            <Dropdown
              label="Day"
              options={days.map((d) => ({ value: d, label: dayLabel(d) }))}
              selectedValue={day ?? days[0]}
              onSelect={(val) => setDay(String(val))}
            />
          </div>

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
    </section>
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
