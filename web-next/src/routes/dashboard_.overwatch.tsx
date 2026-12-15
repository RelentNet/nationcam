import { Link, createFileRoute } from '@tanstack/react-router'
import { useEffect, useMemo, useRef, useState } from 'react'
import {
  ArrowLeft,
  ChevronLeft,
  ChevronRight,
  ChevronsUpDown,
  Maximize,
  Minimize,
  Plus,
  VideoOff,
} from 'lucide-react'
import type {
  MyAccount,
  OwnerVideo,
  SiteConditionsLine,
  VideoState,
} from '@/lib/types'
import type { WallLayout } from '@/lib/wall'
import { useAuth } from '@/hooks/useAuth'
import { identityKey } from '@/lib/dashboardNav'
import { buttonClasses } from '@/components/Button'
import SiteBadge from '@/components/wall/SiteBadge'
import WallTile from '@/components/wall/WallTile'
import BillingBanner from '@/components/owner/BillingBanner'
import {
  AuthPending,
  SignInCard,
  WorkspaceLoading,
  WorkspaceNotice,
} from '@/components/owner/Workspace'
import {
  fetchAccountSiteConditions,
  fetchMyAccounts,
  fetchMyVideoStatuses,
  fetchMyVideos,
} from '@/lib/api'
import { SITE_CONDITIONS_POLL_MS, byLocation, siteBadge } from '@/lib/siteBadge'
import {
  LAYOUT_COLUMNS,
  STATUS_POLL_MS,
  STILL_REFRESH_MS,
  WALL_LAYOUTS,
  groupByLocation,
  loadAccountId,
  loadLayout,
  pageCount,
  saveAccountId,
  saveLayout,
  sortForWall,
  startLive,
} from '@/lib/wall'

/**
 * Overwatch (DAN-207; called the command center until 2026-12): every camera a member can view in one account
 * on one wall, grouped by location, with a live status badge per tile. Stills
 * by default; a tile goes live on hover or via its play button, at most four
 * at a time. Clicking a tile opens `/dashboard/cameras/$videoId`.
 *
 * `/dashboard_` (trailing underscore) keeps this route out of the dashboard's
 * layout, same as the camera page.
 */
export const Route = createFileRoute('/dashboard_/overwatch')({
  ssr: false,
  component: OverwatchRoute,
})

/* ════════════════════════════════════════════════
   Auth gate — same shape as /dashboard
   ════════════════════════════════════════════════ */

function OverwatchRoute() {
  const { isAuthenticated, isLoading, login, user } = useAuth()

  // The auth state may report loading more than once; once the first
  // check settles, never unmount the page for it (see routes/dashboard.tsx).
  const authSettled = useRef(false)
  if (!isLoading) authSettled.current = true

  if (!authSettled.current) return <AuthPending />

  if (!isAuthenticated)
    return (
      <SignInCard
        text="Overwatch shows the cameras your account can view."
        onLogin={login}
      />
    )

  return <Overwatch key={identityKey(user)} />
}

/* ════════════════════════════════════════════════
   Page
   ════════════════════════════════════════════════ */

/** The wall runs edge to edge under the navbar: main is padded 56px for a
 *  64px navbar, pt-2 makes up the difference. */
const WALL = 'flex min-h-[calc(100dvh-3.5rem)] w-full flex-col pt-2'
/** The fullscreen wall is black in either theme, so its controls take the
 *  dark palette whatever the site's theme is: these are the html.dark values
 *  of every token the controls read, scoped to the wall. */
const WALL_DARK = {
  '--color-text': '#f4f5f7',
  '--color-subtext1': '#9aa3b2',
  '--color-subtext0': '#737e8e',
  '--color-surface0': '#15181f',
  '--color-surface1': '#1c2029',
  '--color-base': '#0e1014',
  '--color-border': '#262b36',
  '--color-border-strong': '#353b48',
  '--color-border-input': '#4b5362',
  '--color-label': '#9aa3b2',
  '--color-accent': '#f97316',
  '--color-accent-fg': '#f97316',
  '--color-accent-ink': '#f97316',
  '--color-on-accent': '#0c0e12',
  '--color-live': '#ef4444',
} as React.CSSProperties

/** The page below the control bar. */
const BODY = 'w-full flex-1 px-3 py-4 sm:px-4 lg:px-6'

/** Static classes per layout so Tailwind sees them (columns step down on
 *  narrow screens). */
const GRID_CLASSES: Record<WallLayout, string> = {
  1: 'grid-cols-1 mx-auto w-full max-w-[1600px]',
  4: 'grid-cols-1 sm:grid-cols-2',
  9: 'grid-cols-1 sm:grid-cols-2 lg:grid-cols-3',
  16: 'grid-cols-2 lg:grid-cols-4',
}

function Overwatch() {
  const { getToken } = useAuth()
  // Read at call time so a new function identity never re-runs the effects.
  const getTokenRef = useRef(getToken)
  getTokenRef.current = getToken
  const tokenFn = useRef(() => getTokenRef.current()).current

  const [accounts, setAccounts] = useState<Array<MyAccount>>([])
  const [videos, setVideos] = useState<Array<OwnerVideo>>([])
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)
  const [states, setStates] = useState<Map<number, VideoState>>(new Map())
  // The stored conditions of the shown account's locations (DAN-588), by
  // location id, and when they were read (the badge drops what has aged).
  const [site, setSite] = useState<{
    lines: Map<number, SiteConditionsLine>
    at: Date
  } | null>(null)

  const [layout, setLayout] = useState<WallLayout>(() => loadLayout())
  const [accountId, setAccountId] = useState<number | null>(() =>
    loadAccountId(),
  )
  const [page, setPage] = useState(0)
  const [live, setLive] = useState<Array<number>>([])
  const [stillTick, setStillTick] = useState(0)
  const [fullscreen, setFullscreen] = useState(false)
  const wallRef = useRef<HTMLDivElement>(null)

  // Load the cameras once. Deliberately empty deps (isLoading flicker).
  useEffect(() => {
    const run = { cancelled: false }
    ;(async () => {
      try {
        const t = await tokenFn()
        const accts = await fetchMyAccounts(t)
        const vids = await fetchMyVideos(t, accts)
        if (run.cancelled) return
        setAccounts(accts)
        setVideos(vids)
      } catch (err) {
        if (!run.cancelled) {
          setError(
            err instanceof Error ? err.message : 'Failed to load your cameras.',
          )
        }
      } finally {
        if (!run.cancelled) setLoading(false)
      }
    })()
    return () => {
      run.cancelled = true
    }
  }, [])

  // Status every 30 s and stills every 60 s, only while the tab is visible;
  // coming back to the tab refreshes both at once.
  useEffect(() => {
    let cancelled = false
    const pollStatus = async () => {
      try {
        // Overwatch shows one account at a time; ask for that one.
        const shown = shownAccountRef.current
        if (shown === null) return
        const rows = await fetchMyVideoStatuses(shown, await tokenFn())
        if (!cancelled && shownAccountRef.current === shown)
          setStates(new Map(rows.map((r) => [r.video_id, r.state])))
      } catch {
        /* keep the last known states; the next poll retries */
      }
    }
    const visible = () => document.visibilityState !== 'hidden'
    pollStatus()
    const statusTimer = setInterval(() => {
      if (visible()) pollStatus()
    }, STATUS_POLL_MS)
    const stillTimer = setInterval(() => {
      if (visible()) setStillTick((n) => n + 1)
    }, STILL_REFRESH_MS)
    const onVisible = () => {
      if (visible()) {
        pollStatus()
        setStillTick((n) => n + 1)
      }
    }
    document.addEventListener('visibilitychange', onVisible)
    return () => {
      cancelled = true
      clearInterval(statusTimer)
      clearInterval(stillTimer)
      document.removeEventListener('visibilitychange', onVisible)
    }
  }, [])

  // Personal account first, then shared ones by name.
  const sortedAccounts = useMemo(
    () =>
      [...accounts].sort(
        (a, b) =>
          Number(b.personal) - Number(a.personal) ||
          a.name.localeCompare(b.name),
      ),
    [accounts],
  )
  const activeAccount: MyAccount | null =
    sortedAccounts.find((a) => a.account_id === accountId) ??
    // No (valid) saved choice: the first account that has cameras to show.
    sortedAccounts.find((a) =>
      videos.some((v) => v.account_id === a.account_id),
    ) ??
    (sortedAccounts.length > 0 ? sortedAccounts[0] : null)

  // The status poll below runs on a timer set up once; it reads the shown
  // account from here.
  const shownAccountRef = useRef<number | null>(null)
  const shownAccountId = activeAccount?.account_id ?? null
  useEffect(() => {
    const changed = shownAccountRef.current !== shownAccountId
    shownAccountRef.current = shownAccountId
    if (changed && shownAccountId !== null) {
      // Do not wait for the next tick to badge a newly shown account.
      tokenFn()
        .then((t) => fetchMyVideoStatuses(shownAccountId, t))
        .then((rows) => {
          if (shownAccountRef.current === shownAccountId)
            setStates(new Map(rows.map((r) => [r.video_id, r.state])))
        })
        .catch(() => undefined)
    }
  }, [shownAccountId])

  // One call for every location heading of the shown account: now, every
  // five minutes while the tab is visible, and when the tab is shown again.
  // A failure keeps what was there; the badge itself drops what is too old.
  useEffect(() => {
    setSite(null)
    if (shownAccountId === null) return
    let cancelled = false
    const load = async () => {
      try {
        const lines = await fetchAccountSiteConditions(
          shownAccountId,
          await tokenFn(),
        )
        if (!cancelled) setSite({ lines: byLocation(lines), at: new Date() })
      } catch {
        // Nothing new to show. Re-render so stale parts are dropped.
        if (!cancelled) setSite((s) => (s ? { ...s, at: new Date() } : s))
      }
    }
    const visible = () => document.visibilityState !== 'hidden'
    load()
    const timer = setInterval(() => {
      if (visible()) load()
    }, SITE_CONDITIONS_POLL_MS)
    const onVisible = () => {
      if (visible()) load()
    }
    document.addEventListener('visibilitychange', onVisible)
    return () => {
      cancelled = true
      clearInterval(timer)
      document.removeEventListener('visibilitychange', onVisible)
    }
  }, [shownAccountId])

  const cameras = useMemo(
    () =>
      sortForWall(
        videos.filter(
          (v) => activeAccount && v.account_id === activeAccount.account_id,
        ),
      ),
    [videos, activeAccount],
  )

  const pages = pageCount(cameras.length, layout)
  const safePage = Math.min(page, pages - 1)
  const pageCameras = cameras.slice(safePage * layout, (safePage + 1) * layout)
  const groups = useMemo(() => groupByLocation(pageCameras), [pageCameras])
  // The badge of each location heading on this page; none where nothing
  // recent is stored.
  const badges = useMemo(() => {
    const out = new Map<number, NonNullable<ReturnType<typeof siteBadge>>>()
    if (!site) return out
    for (const g of groups) {
      const badge = g.key > 0 ? siteBadge(site.lines.get(g.key), site.at) : null
      if (badge) out.set(g.key, badge)
    }
    return out
  }, [groups, site])
  const showsOpenMeteo = [...badges.values()].some((b) => b.openMeteo)
  const showsLightning = [...badges.values()].some((b) => b.lightning !== null)

  // A camera that scrolled off the page (or was removed) stops playing and
  // frees its slot under the cap.
  useEffect(() => {
    const onPage = new Set(pageCameras.map((c) => c.video_id))
    setLive((l) =>
      l.every((id) => onPage.has(id)) ? l : l.filter((id) => onPage.has(id)),
    )
  }, [pageCameras])

  const chooseLayout = (next: WallLayout) => {
    setLayout(next)
    setPage(0)
    saveLayout(next)
  }
  const chooseAccount = (id: number) => {
    setAccountId(id)
    setPage(0)
    setLive([])
    saveAccountId(id)
  }

  // Fullscreen wall: the browser's Fullscreen API when it works, with the
  // fixed full-viewport layout as the fallback (and the thing that sizes it).
  const enterWall = () => setFullscreen(true)
  const exitWall = () => {
    setFullscreen(false)
    try {
      if (document.fullscreenElement)
        document.exitFullscreen().catch(() => undefined)
    } catch {
      /* already out */
    }
  }
  useEffect(() => {
    if (!fullscreen) return
    const onChange = () => {
      if (!document.fullscreenElement) setFullscreen(false)
    }
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') setFullscreen(false)
    }
    document.addEventListener('fullscreenchange', onChange)
    document.addEventListener('keydown', onKey)
    // The wall element exists now; ask the browser for real fullscreen.
    try {
      wallRef.current?.requestFullscreen().catch(() => undefined)
    } catch {
      /* the fixed layout alone is still a wall */
    }
    return () => {
      document.removeEventListener('fullscreenchange', onChange)
      document.removeEventListener('keydown', onKey)
    }
  }, [fullscreen])

  const liveCount = cameras.filter(
    (c) => states.get(c.video_id) === 'live',
  ).length

  if (loading || error) {
    return (
      <div className={WALL}>
        <ControlBar>
          <BackLink />
          <Title />
        </ControlBar>
        <div className={BODY}>
          {loading ? (
            <WorkspaceLoading label="Loading your cameras" />
          ) : (
            <WorkspaceNotice
              icon={<VideoOff size={18} />}
              title="Could not load your cameras"
            >
              {error}
            </WorkspaceNotice>
          )}
        </div>
      </div>
    )
  }

  const segment = (on: boolean) =>
    `num h-7 min-w-8 rounded px-2 font-mono text-xs font-medium transition-colors duration-150 ${
      on ? 'bg-surface1 text-text' : 'text-subtext1 hover:text-text'
    }`

  const controls = (
    <>
      {sortedAccounts.length > 1 && activeAccount && (
        <label className="relative block w-full min-w-0 sm:w-56">
          <span className="sr-only">Account</span>
          <select
            value={activeAccount.account_id}
            onChange={(e) => chooseAccount(Number(e.target.value))}
            className="h-8 w-full cursor-pointer appearance-none truncate rounded-md border border-border-input bg-surface0 pr-8 pl-3 text-sm font-semibold text-text transition-colors duration-150 hover:border-accent focus-visible:outline-2 focus-visible:outline-accent"
          >
            {sortedAccounts.map((a) => (
              <option key={a.account_id} value={a.account_id}>
                {a.personal ? 'Personal' : a.name}
              </option>
            ))}
          </select>
          <ChevronsUpDown
            size={14}
            aria-hidden="true"
            className="pointer-events-none absolute top-1/2 right-2.5 -translate-y-1/2 text-subtext1"
          />
        </label>
      )}

      <div
        className="flex items-center gap-0.5 rounded-md border border-border p-0.5"
        role="group"
        aria-label="Tiles per screen"
      >
        {WALL_LAYOUTS.map((n) => (
          <button
            key={n}
            type="button"
            onClick={() => chooseLayout(n)}
            aria-pressed={layout === n}
            className={segment(layout === n)}
          >
            {n}
          </button>
        ))}
      </div>

      {pages > 1 && (
        <div className="flex items-center gap-1">
          <button
            type="button"
            onClick={() => setPage(Math.max(0, safePage - 1))}
            disabled={safePage === 0}
            aria-label="Previous page"
            className="flex h-8 w-8 items-center justify-center rounded-md border border-border text-subtext1 transition-colors duration-150 hover:border-accent hover:text-text disabled:opacity-40"
          >
            <ChevronLeft size={15} />
          </button>
          <span className="num min-w-14 text-center font-mono text-xs text-subtext1">
            {safePage + 1} / {pages}
          </span>
          <button
            type="button"
            onClick={() => setPage(Math.min(pages - 1, safePage + 1))}
            disabled={safePage >= pages - 1}
            aria-label="Next page"
            className="flex h-8 w-8 items-center justify-center rounded-md border border-border text-subtext1 transition-colors duration-150 hover:border-accent hover:text-text disabled:opacity-40"
          >
            <ChevronRight size={15} />
          </button>
        </div>
      )}

      <button
        type="button"
        onClick={fullscreen ? exitWall : enterWall}
        className={buttonClasses({ variant: 'secondary', size: 'sm' })}
      >
        {fullscreen ? <Minimize size={14} /> : <Maximize size={14} />}
        {fullscreen ? 'Exit wall' : 'Wall mode'}
      </button>
    </>
  )

  const counts = (
    <span
      className="num inline-flex shrink-0 items-center gap-2 font-mono text-xs text-subtext1"
      data-testid="wall-counts"
    >
      <span className="inline-flex items-center gap-1.5 rounded bg-live/10 px-1.5 py-0.5 font-semibold text-text">
        <span
          aria-hidden="true"
          className="h-1.5 w-1.5 rounded-full bg-live"
          style={
            liveCount > 0
              ? { animation: 'pulse-live 2s ease-in-out infinite' }
              : undefined
          }
        />
        {liveCount} online
      </span>
      <span>
        {cameras.length} {cameras.length === 1 ? 'camera' : 'cameras'}
      </span>
    </span>
  )

  const tile = (cam: OwnerVideo) => (
    <WallTile
      key={cam.video_id}
      camera={cam}
      state={states.get(cam.video_id)}
      isLive={live.includes(cam.video_id)}
      stillTick={stillTick}
      fill={fullscreen}
      getToken={tokenFn}
      onStartLive={(id) => setLive((l) => startLive(l, id))}
      onStopLive={(id) => setLive((l) => l.filter((x) => x !== id))}
    />
  )

  /* ── Empty: nothing to put on a wall ── */
  if (cameras.length === 0) {
    return (
      <div className={WALL}>
        <ControlBar>
          <BackLink />
          <Title />
          <div className="flex flex-wrap items-center gap-2 sm:ml-auto">
            {controls}
          </div>
        </ControlBar>
        <div className={BODY}>
          <BillingBanner accounts={accounts} className="mb-6" />
          <WorkspaceNotice
            icon={<VideoOff size={18} />}
            title="No cameras on this wall yet"
            action={
              <Link
                to="/dashboard"
                search={{
                  view: 'cameras',
                  ...(activeAccount
                    ? { account: activeAccount.account_id }
                    : {}),
                }}
                className={buttonClasses({ variant: 'primary' })}
              >
                <Plus size={14} />
                Add a camera
              </Link>
            }
          >
            {activeAccount
              ? `${activeAccount.personal ? 'Your personal account' : activeAccount.name} has no cameras you can view.`
              : 'You do not have access to any cameras yet.'}{' '}
            Add one from your dashboard, or ask an account admin to share theirs
            with you.
          </WorkspaceNotice>
        </div>
      </div>
    )
  }

  /* ── Fullscreen wall: one grid filling the viewport, no headings (each
        tile already names its location) ── */
  if (fullscreen) {
    const cols = LAYOUT_COLUMNS[layout]
    const rows = Math.ceil(layout / cols)
    return (
      <div
        ref={wallRef}
        data-testid="wall-fullscreen"
        className="fixed inset-0 z-[60] flex flex-col gap-2 bg-black p-2 text-[#f4f5f7]"
        style={WALL_DARK}
      >
        <div className="flex flex-wrap items-center gap-x-4 gap-y-2 px-1">
          <Title />
          {counts}
          <div className="ml-auto flex flex-wrap items-center gap-2">
            {controls}
          </div>
        </div>
        <div
          className="grid min-h-0 flex-1 gap-1.5"
          style={{
            gridTemplateColumns: `repeat(${cols}, minmax(0, 1fr))`,
            gridTemplateRows: `repeat(${rows}, minmax(0, 1fr))`,
          }}
        >
          {pageCameras.map(tile)}
        </div>
      </div>
    )
  }

  return (
    <div ref={wallRef} className={WALL}>
      <ControlBar>
        <BackLink />
        <Title />
        {counts}
        <div className="flex w-full flex-wrap items-center gap-2 sm:w-auto lg:ml-auto">
          {controls}
        </div>
      </ControlBar>

      <div className={`${BODY} space-y-6`}>
        <BillingBanner accounts={accounts} />

        {groups.map((g) => {
          const badge = badges.get(g.key) ?? null
          return (
            <section
              key={`${g.key}-${g.cameras[0].video_id}`}
              className="space-y-2.5"
            >
              <h2 className="mb-0 flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1 border-b border-border pb-2 text-sm font-semibold text-text">
                {g.key > 0 ? (
                  <Link
                    to="/dashboard/sites/$locationId"
                    params={{ locationId: String(g.key) }}
                    className="inline-flex min-w-0 items-center gap-1 text-text no-underline transition-colors duration-150 hover:text-accent-ink"
                    title="Site weather and history"
                    data-testid="site-heading-link"
                  >
                    <span className="truncate">{g.heading}</span>
                    <ChevronRight
                      size={14}
                      aria-hidden="true"
                      className="shrink-0 text-subtext0"
                    />
                  </Link>
                ) : (
                  <span className="truncate">{g.heading}</span>
                )}
                <span className="num font-mono text-xs font-normal text-subtext0">
                  {g.cameras.length}
                </span>
                {badge && <SiteBadge badge={badge} />}
              </h2>
              <div className={`grid gap-2 sm:gap-3 ${GRID_CLASSES[layout]}`}>
                {g.cameras.map(tile)}
              </div>
            </section>
          )
        })}

        {showsLightning && (
          <p className="mb-0 font-mono text-[11px] leading-normal text-label">
            Lightning: Satellite-detected (NOAA GOES). Informational only — not
            a certified safety system.
          </p>
        )}
        {showsOpenMeteo && (
          <p className="mb-0 font-mono text-[11px] leading-normal text-label">
            <a
              href="https://open-meteo.com/"
              target="_blank"
              rel="noopener noreferrer"
              className="hover:text-accent-ink"
            >
              Weather data by Open-Meteo.com
            </a>
          </p>
        )}
      </div>
    </div>
  )
}

/* ──── Control bar ──── */

function ControlBar({ children }: { children: React.ReactNode }) {
  return (
    <div className="sticky top-(--nav-h) z-30 flex min-h-14 shrink-0 flex-wrap items-center gap-x-4 gap-y-2 border-b border-border bg-base px-3 py-2.5 sm:px-4 lg:px-6">
      {children}
    </div>
  )
}

function BackLink() {
  return (
    <Link
      to="/dashboard"
      aria-label="Back to dashboard"
      title="Back to dashboard"
      className="flex h-8 w-8 shrink-0 items-center justify-center rounded-md border border-border text-subtext1 transition-colors duration-150 hover:border-accent hover:text-text"
    >
      <ArrowLeft size={15} />
    </Link>
  )
}

function Title() {
  return (
    <h1 className="mb-0 shrink-0 font-display text-lg leading-none font-semibold text-text">
      Overwatch
    </h1>
  )
}
