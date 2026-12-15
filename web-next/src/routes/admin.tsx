import { createFileRoute, useNavigate } from '@tanstack/react-router'
import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { ClipboardCheck, Loader2, LogIn } from 'lucide-react'
import type {
  Ad,
  AdminPost,
  AudioStation,
  EventItem,
  State,
  StreamDetail,
  Sublocation,
  Video,
} from '@/lib/types'
import type { AdminTab } from '@/lib/adminNav'
import type { CameraFilter } from '@/lib/adminOps'
import type { StaffAnalyticsReport } from '@/lib/analytics'
import type { NavBadges } from '@/components/admin/AdminShell'
import { useAuth } from '@/hooks/useAuth'
import Button from '@/components/Button'
import Panel from '@/components/ui/Panel'
import {
  fetchAds,
  fetchAllEvents,
  fetchAllPosts,
  fetchAllSublocationsAdmin,
  fetchAllVideosAdmin,
  fetchAudioStations,
  fetchStaffAnalytics,
  fetchStatesAdmin,
  fetchStreams,
} from '@/lib/api'
import { DEFAULT_ADMIN_TAB, searchForTab, tabFromSearch } from '@/lib/adminNav'
import { fleetSnapshot, resolveOpsLinks } from '@/lib/adminOps'
import { resolveAuthConfig } from '@/lib/authConfig'
import AdminShell from '@/components/admin/AdminShell'
import CamerasPanel from '@/components/admin/CamerasPanel'
import StatesPanel from '@/components/admin/StatesPanel'
import SublocationsPanel from '@/components/admin/SublocationsPanel'
import StreamsPanel from '@/components/admin/StreamsPanel'
import CaptureHealthPanel from '@/components/admin/CaptureHealthPanel'
import AdsPanel from '@/components/admin/AdsPanel'
import NotesPanel from '@/components/admin/NotesPanel'
import EventsPanel from '@/components/admin/EventsPanel'
import AudioPanel from '@/components/admin/AudioPanel'
import ReviewQueuePanel from '@/components/admin/ReviewQueuePanel'
import UsersPanel from '@/components/admin/UsersPanel'
import AccountsPanel from '@/components/admin/AccountsPanel'
import AnalyticsPanel from '@/components/admin/AnalyticsPanel'
import OpsPanel from '@/components/admin/OpsPanel'
import SubmissionsInbox from '@/components/SubmissionsInbox'

// Read once: the build's sign-in settings, as UserMenu does (importing
// authClient would pull the OIDC client in just for a URL).
const OPS_LINKS = resolveOpsLinks(
  resolveAuthConfig(import.meta.env),
  import.meta.env,
)

const SHELL_LINKS = [
  { label: 'Overwatch', href: '/dashboard/overwatch' },
  { label: 'Umami', href: OPS_LINKS.analytics },
  { label: 'GlitchTip', href: OPS_LINKS.errors },
]

// Behind sign-in, so no crawler ever sees it and there is nothing to
// server-render — the sign-in client is browser-only anyway. The open section
// lives in `?tab=`, so a refresh or a shared link lands on it; Ops is the
// bare `/admin`.
export const Route = createFileRoute('/admin')({
  ssr: false,
  validateSearch: (search: Record<string, unknown>): { tab?: AdminTab } =>
    searchForTab(tabFromSearch(search.tab)),
  component: AdminPage,
})

/* ════════════════════════════════════════════════
   Auth Gate — requires isAdmin. A signed-in
   non-admin is redirected to /dashboard (the owner
   console); a signed-out visitor sees a sign-in
   prompt (signing in returns to /dashboard, then they
   can navigate here again once their admin scope is
   confirmed).
   ════════════════════════════════════════════════ */

function AdminPage() {
  const { isAuthenticated, isLoading, isAdmin, isAdminLoading, user, login } =
    useAuth()
  const navigate = useNavigate()

  // Track whether the initial auth check has completed. The sign-in client's
  // proxy wraps every method with setIsLoading(true/false), so calling
  // getAccessToken or getIdTokenClaims causes isLoading to flicker. Without
  // this guard, each flicker would unmount the console (which fetches on
  // mount) and remount it — an infinite render loop. Same guard the owner
  // dashboard uses (see routes/dashboard.tsx).
  const authSettled = useRef(false)
  if (!isLoading) authSettled.current = true

  useEffect(() => {
    if (!authSettled.current) return
    if (!isAuthenticated || isAdminLoading) return
    if (!isAdmin) navigate({ to: '/dashboard' })
  }, [isAuthenticated, isAdminLoading, isAdmin, navigate])

  if (!authSettled.current) {
    return (
      <div className="flex min-h-[60vh] items-center justify-center">
        <div
          className="flex flex-col items-center gap-4"
          style={{
            opacity: 0,
            animation: 'scale-fade-in 500ms var(--spring-poppy) forwards',
          }}
        >
          <div
            className="h-8 w-8 rounded-full border-2 border-accent border-t-transparent"
            style={{ animation: 'spin 800ms linear infinite' }}
          />
          <p className="mb-0 font-mono text-sm text-subtext0">Loading...</p>
        </div>
      </div>
    )
  }

  if (!isAuthenticated) {
    return (
      <div className="flex min-h-[60vh] items-center justify-center px-4">
        <div
          className="w-full max-w-sm"
          style={{
            opacity: 0,
            animation: 'scale-fade-in 400ms var(--spring-poppy) forwards',
          }}
        >
          <Panel accentTop padding="lg">
            <div className="mb-6 flex flex-col items-center gap-3 text-center">
              <LogIn size={24} className="text-accent" />
              <h2 className="mb-0 font-display text-h3">Admin access</h2>
              <p className="mb-0 text-sm text-subtext1">
                Sign in to reach the admin console.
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

  // Still resolving the admin scope, or resolved to false and the redirect
  // effect above is about to fire — either way, don't flash the console.
  if (isAdminLoading || !isAdmin) {
    return (
      <div className="flex min-h-[60vh] items-center justify-center">
        <Loader2 size={22} className="animate-spin text-subtext0" />
      </div>
    )
  }

  return <AdminConsole userName={user?.name ?? user?.username ?? null} />
}

/* ════════════════════════════════════════════════
   Admin Console
   ════════════════════════════════════════════════ */

function AdminConsole({ userName }: { userName: string | null }) {
  const { getToken } = useAuth()
  const navigate = useNavigate()
  const activeTab = Route.useSearch().tab ?? DEFAULT_ADMIN_TAB
  const goTo = useCallback(
    (tab: AdminTab) => {
      void navigate({ to: '/admin', search: searchForTab(tab) })
      window.scrollTo({ top: 0 })
    },
    [navigate],
  )

  // Non-paginated data for the dropdowns, the sidebar counts and Ops
  const [allStates, setAllStates] = useState<Array<State>>([])
  const [allSublocations, setAllSublocations] = useState<Array<Sublocation>>([])
  const [allVideos, setAllVideos] = useState<Array<Video>>([])
  const [allStreams, setAllStreams] = useState<Array<StreamDetail>>([])
  const [allAds, setAllAds] = useState<Array<Ad>>([])
  const [allPosts, setAllPosts] = useState<Array<AdminPost>>([])
  const [allEvents, setAllEvents] = useState<Array<EventItem>>([])
  const [allAudioStations, setAllAudioStations] = useState<Array<AudioStation>>(
    [],
  )
  const [dataLoading, setDataLoading] = useState(true)
  const [dataError, setDataError] = useState(false)
  const [refreshing, setRefreshing] = useState(false)

  // The Cameras filter lives here so Ops can open the list already filtered,
  // and so it is still set when staff come back to the tab.
  const [cameraFilter, setCameraFilter] = useState<CameraFilter>('all')

  // `silent` re-fetches without the skeletons and never raises the error
  // screen: a failed background refresh keeps what is on the page.
  const load = useCallback(
    async (silent = false) => {
      if (!silent) {
        setDataLoading(true)
        setDataError(false)
      }
      try {
        const token = await getToken()
        // The staff lists carry every status and visibility, so private
        // cameras and locations show up (and can be switched) here and in
        // the Accounts pickers (DAN-383).
        const [statesData, videosData, sublocationsData] = await Promise.all([
          fetchStatesAdmin(token),
          fetchAllVideosAdmin(token),
          fetchAllSublocationsAdmin(token),
        ])
        setAllStates(statesData)
        setAllVideos(videosData)
        setAllSublocations(sublocationsData)

        // Each of these is optional server-side config (no Restreamer, say):
        // one failing empties its own list and never the console.
        const soft = async <T,>(
          request: Promise<Array<T>>,
          set: (rows: Array<T>) => void,
        ) => {
          try {
            const rows = await request
            set(Array.isArray(rows) ? rows : [])
          } catch {
            set([])
          }
        }
        await Promise.all([
          soft(fetchStreams(token), setAllStreams),
          soft(fetchAds(token), setAllAds),
          soft(fetchAllPosts(token), setAllPosts),
          soft(fetchAllEvents(token), setAllEvents),
          soft(fetchAudioStations(token), setAllAudioStations),
        ])
      } catch {
        if (!silent) setDataError(true)
      } finally {
        if (!silent) setDataLoading(false)
      }
    },
    [getToken],
  )

  // One 30-day analytics request feeds the sidebar badges, Ops and the
  // Analytics tab's default window: whoever asks second gets the same
  // promise. `force` (a Refresh button) replaces it.
  const [overview, setOverview] = useState<StaffAnalyticsReport | null>(null)
  const [overviewLoading, setOverviewLoading] = useState(true)
  const shared30 = useRef<Promise<StaffAnalyticsReport> | null>(null)
  const loadReport = useCallback(
    (days: 7 | 30 | 90, force = false): Promise<StaffAnalyticsReport> => {
      if (days !== 30)
        return getToken().then((t) => fetchStaffAnalytics(t, days))
      if (force || !shared30.current) {
        const request = getToken().then((t) => fetchStaffAnalytics(t, 30))
        shared30.current = request
        request
          .then(
            (report) => {
              if (shared30.current === request) setOverview(report)
            },
            () => {
              // Let the next caller try again; keep the last good numbers.
              if (shared30.current === request) shared30.current = null
            },
          )
          .finally(() => setOverviewLoading(false))
      }
      return shared30.current
    },
    [getToken],
  )

  // The inbox knows its open count exactly once it has loaded; keep the
  // shared report (badge, Ops, Analytics) in step without another request.
  const setOpenLeads = useCallback((openLeads: number) => {
    setOverview((report) => {
      if (!report || report.business.unhandled_leads === openLeads)
        return report
      const next = {
        ...report,
        business: { ...report.business, unhandled_leads: openLeads },
      }
      shared30.current = Promise.resolve(next)
      return next
    })
  }, [])

  const refreshAll = async () => {
    setRefreshing(true)
    await Promise.all([load(true), loadReport(30, true).catch(() => null)])
    setRefreshing(false)
  }
  const refreshLists = useCallback(() => void load(true), [load])

  useEffect(() => {
    void load()
    loadReport(30).catch(() => null)
  }, [load, loadReport])

  const snap = useMemo(
    () => fleetSnapshot(allVideos, allStreams, allAds, Date.now()),
    [allVideos, allStreams, allAds],
  )
  // The review queue holds pending locations as well as pending cameras.
  const pendingReview =
    snap.camerasPending +
    allSublocations.filter((s) => s.status === 'pending').length
  const openLeads = overview?.business.unhandled_leads ?? 0
  // Lifetime views, for the cameras the report ranks (its top ten).
  const viewsById = useMemo(
    () => new Map(overview?.top_cameras.map((c) => [c.video_id, c.views])),
    [overview],
  )

  const badges: NavBadges = {}
  if (!dataLoading) {
    const count = (tab: AdminTab, n: number) => {
      if (n > 0) badges[tab] = { text: String(n), tone: 'count' }
    }
    count('cameras', allVideos.length)
    count('sublocations', allSublocations.length)
    count('states', allStates.length)
    count('ads', allAds.length)
    count('notes', allPosts.length)
    count('events', allEvents.length)
    count('audio', allAudioStations.length)
    if (snap.streamsTotal > 0) {
      const down = snap.streamsTotal - snap.streamsRunning
      badges.streams = {
        text: `${snap.streamsRunning}/${snap.streamsTotal}`,
        tone: down > 0 ? 'alert' : 'count',
        label: `${snap.streamsRunning} of ${snap.streamsTotal} streams running`,
      }
    }
    if (pendingReview > 0)
      badges.review = {
        text: String(pendingReview),
        tone: 'accent',
        label: `${pendingReview} waiting for review`,
      }
  }
  if (overview?.traffic)
    badges.analytics = {
      text: String(overview.traffic.active_visitors),
      tone: 'live',
      label: `${overview.traffic.active_visitors} visitors online now`,
    }
  if (openLeads > 0)
    badges.submissions = {
      text: String(openLeads),
      tone: 'accent',
      label: `${openLeads} open leads`,
    }

  // Error state — failed initial load
  if (dataError && !dataLoading) {
    return (
      <div
        className="flex min-h-[60vh] flex-col items-center justify-center gap-5 px-4"
        style={{
          opacity: 0,
          animation: 'scale-fade-in 400ms var(--spring-poppy) forwards',
        }}
      >
        <ClipboardCheck size={28} className="text-live" />
        <div className="text-center">
          <h2 className="mb-1 font-display text-h3">Connection lost</h2>
          <p className="mb-0 max-w-xs text-sm text-subtext1">
            Could not reach the NationCam API. Check your connection and try
            again.
          </p>
        </div>
        <Button onClick={() => void load()}>Retry</Button>
      </div>
    )
  }

  return (
    <AdminShell
      active={activeTab}
      onSelect={goTo}
      badges={badges}
      userName={userName}
      links={SHELL_LINKS}
      refreshing={refreshing}
      onRefresh={() => void refreshAll()}
    >
      <div
        key={activeTab}
        style={{ animation: 'fade-in 180ms ease-out' }}
        data-testid={`admin-tab-${activeTab}`}
      >
        {activeTab === 'ops' && (
          <OpsPanel
            videos={allVideos}
            streams={allStreams}
            snap={snap}
            pendingReview={pendingReview}
            report={overview}
            loading={dataLoading}
            reportLoading={overviewLoading}
            links={OPS_LINKS}
            onGo={goTo}
            onFilterCameras={(filter) => {
              setCameraFilter(filter)
              goTo('cameras')
            }}
          />
        )}
        {activeTab === 'analytics' && (
          <AnalyticsPanel
            loadReport={loadReport}
            initialReport={overview}
            analyticsUrl={OPS_LINKS.analytics}
          />
        )}
        {activeTab === 'cameras' && (
          <CamerasPanel
            videos={allVideos}
            states={allStates}
            sublocations={allSublocations}
            viewsById={viewsById}
            filter={cameraFilter}
            onFilterChange={setCameraFilter}
            getToken={getToken}
            onSuccess={refreshLists}
            loading={dataLoading}
          />
        )}
        {activeTab === 'states' && (
          <StatesPanel
            states={allStates}
            getToken={getToken}
            onSuccess={refreshLists}
            loading={dataLoading}
          />
        )}
        {activeTab === 'sublocations' && (
          <SublocationsPanel
            sublocations={allSublocations}
            states={allStates}
            getToken={getToken}
            onSuccess={refreshLists}
            loading={dataLoading}
          />
        )}
        {activeTab === 'streams' && (
          <div className="space-y-10">
            <StreamsPanel
              streams={allStreams}
              getToken={getToken}
              onSuccess={refreshLists}
              loading={dataLoading}
            />
            <CaptureHealthPanel videos={allVideos} getToken={getToken} />
          </div>
        )}
        {activeTab === 'ads' && (
          <AdsPanel
            ads={allAds}
            states={allStates}
            sublocations={allSublocations}
            videos={allVideos}
            getToken={getToken}
            onSuccess={refreshLists}
            loading={dataLoading}
          />
        )}
        {activeTab === 'notes' && (
          <NotesPanel
            posts={allPosts}
            states={allStates}
            sublocations={allSublocations}
            videos={allVideos}
            getToken={getToken}
            onSuccess={refreshLists}
            loading={dataLoading}
          />
        )}
        {activeTab === 'events' && (
          <EventsPanel
            events={allEvents}
            states={allStates}
            sublocations={allSublocations}
            videos={allVideos}
            getToken={getToken}
            onSuccess={refreshLists}
            loading={dataLoading}
          />
        )}
        {activeTab === 'audio' && (
          <AudioPanel
            stations={allAudioStations}
            states={allStates}
            sublocations={allSublocations}
            getToken={getToken}
            onSuccess={refreshLists}
            loading={dataLoading}
          />
        )}
        {activeTab === 'submissions' && (
          <SubmissionsInbox onOpenCount={setOpenLeads} />
        )}
        {activeTab === 'review' && <ReviewQueuePanel onChange={refreshLists} />}
        {activeTab === 'users' && <UsersPanel />}
        {activeTab === 'accounts' && (
          <AccountsPanel videos={allVideos} sublocations={allSublocations} />
        )}
      </div>
    </AdminShell>
  )
}
