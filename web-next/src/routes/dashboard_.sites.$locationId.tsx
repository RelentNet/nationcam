import { Link, createFileRoute } from '@tanstack/react-router'
import { useEffect, useRef, useState } from 'react'
import {
  ChevronRight,
  CloudOff,
  LayoutGrid,
  Loader2,
  Settings2,
  Zap,
} from 'lucide-react'
import type {
  AlertRecord,
  Conditions,
  LightningStrike,
  MyAccount,
  OwnerSublocation,
  OwnerVideo,
  WeatherDayRulesAnswer,
  WeatherDays,
} from '@/lib/types'
import {
  formatAt,
  rulesLines,
  rulesOwner,
  spanStart,
  todayIn,
  zoneCaption,
} from '@/lib/siteHistory'
import { startPoll } from '@/lib/poll'
import { ApiV1Error } from '@/lib/v1/http'
import { useAuth } from '@/hooks/useAuth'
import { identityKey } from '@/lib/dashboardNav'
import Button, { buttonClasses } from '@/components/Button'
import SiteConditions from '@/components/site/SiteConditions'
import SiteForecast from '@/components/site/SiteForecast'
import StrikeRangePlot from '@/components/site/StrikeRangePlot'
import WeatherDaysTable from '@/components/site/WeatherDaysTable'
import DayRulesDialog from '@/components/site/DayRulesDialog'
import { OwnerCameraThumb, StatusPill } from '@/components/owner/ownerUi'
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
  fetchMyVideos,
  fetchSiteAlertHistory,
  fetchSiteConditions,
  fetchSiteLightningStrikes,
  fetchSiteLocation,
  fetchSiteWeatherDays,
  fetchWeatherDayRules,
} from '@/lib/api'

/**
 * The site page (DAN-577 step 4): everything about the weather at one of a
 * member's locations, private ones included, read by location id with the
 * caller's bearer token. The live panel, the forecast, a lightning range
 * plot, the alert history, the weather days with their coverage and the
 * account's rules, and the cameras that stand there.
 *
 * Who may open it is the API's call, the same rule as the site-conditions
 * operations: a location the caller cannot see answers 404 exactly like one
 * that does not exist, and a private location of an account that is not in
 * service answers 403 with the reason. Every time on the page is in the
 * location's own timezone and says so.
 *
 * `/dashboard_` (trailing underscore) keeps it out of the dashboard layout,
 * like `/dashboard/cameras/$videoId`.
 */
export const Route = createFileRoute('/dashboard_/sites/$locationId')({
  ssr: false,
  component: SiteRoute,
})

/** How often the strikes are asked again while the tab is visible. */
const STRIKES_POLL_MS = 60_000
/** The spans the weather-days table offers, in days. */
const SPANS = [14, 31, 90] as const

function SiteRoute() {
  const { locationId } = Route.useParams()
  const { isAuthenticated, isLoading, login, user } = useAuth()
  const authSettled = useRef(false)
  if (!isLoading) authSettled.current = true

  if (!authSettled.current) return <AuthPending />
  if (!isAuthenticated)
    return (
      <SignInCard
        text="A site's weather record is only available to its team."
        onLogin={login}
      />
    )
  const id = Number(locationId)
  if (!Number.isInteger(id) || id < 1) return <Missing />
  // Keyed: another location is a fresh page, nothing of the last one kept.
  return <SitePage key={`${identityKey(user)}:${id}`} id={id} />
}

function crumbs(title: string) {
  return [
    <Link key="d" to="/dashboard" className={crumbLink}>
      Dashboard
    </Link>,
    <Link key="o" to="/dashboard/overwatch" className={crumbLink}>
      Overwatch
    </Link>,
    title,
  ]
}

function Missing({ text }: { text?: string }) {
  return (
    <WorkspacePage crumbs={crumbs('Site')}>
      <WorkspaceNotice
        icon={<CloudOff size={18} />}
        title={text ? 'This site is not available' : 'Site not found'}
        action={
          <Link
            to="/dashboard"
            className={buttonClasses({ variant: 'primary' })}
          >
            Back to my cameras
          </Link>
        }
      >
        {text ?? "It doesn't exist, or your account doesn't have access to it."}
      </WorkspaceNotice>
    </WorkspacePage>
  )
}

function SitePage({ id }: { id: number }) {
  const { getToken, isAdmin } = useAuth()
  const getTokenRef = useRef(getToken)
  getTokenRef.current = getToken
  const token = () => getTokenRef.current()

  const [state, setState] = useState<
    'loading' | 'ready' | 'missing' | 'refused' | 'error'
  >('loading')
  const [message, setMessage] = useState('')
  const [location, setLocation] = useState<OwnerSublocation | null>(null)
  const [accounts, setAccounts] = useState<Array<MyAccount>>([])
  const [cameras, setCameras] = useState<Array<OwnerVideo>>([])
  const [days, setDays] = useState<WeatherDays | null>(null)
  const [span, setSpan] = useState<(typeof SPANS)[number]>(14)
  const [daysLoading, setDaysLoading] = useState(false)
  const [daysError, setDaysError] = useState('')
  const [conditions, setConditions] = useState<Conditions | null>(null)

  // First load: the weather days decide whether the page exists for this
  // caller (the API's 404/403); the rest only adds to it.
  useEffect(() => {
    const run = { cancelled: false }
    ;(async () => {
      const t = await token()
      try {
        const d = await fetchSiteWeatherDays(id, t)
        if (run.cancelled) return
        setDays(d)
        setState('ready')
      } catch (err) {
        if (run.cancelled) return
        if (err instanceof ApiV1Error && err.status === 404) setState('missing')
        else if (err instanceof ApiV1Error && err.status === 403) {
          setMessage(err.message)
          setState('refused')
        } else {
          setMessage(err instanceof Error ? err.message : 'Failed to load.')
          setState('error')
        }
        return
      }
      fetchSiteLocation(id, t)
        .then((l) => !run.cancelled && setLocation(l))
        .catch(() => undefined)
      fetchSiteConditions(id, t)
        .then((c) => !run.cancelled && setConditions(c))
        .catch(() => undefined)
      fetchMyAccounts(t)
        .then((list) => {
          if (run.cancelled) return
          setAccounts(list)
          return fetchMyVideos(t, list).then((all) => {
            if (!run.cancelled)
              setCameras(all.filter((v) => v.sublocation_id === id))
          })
        })
        .catch(() => undefined)
    })()
    return () => {
      run.cancelled = true
    }
  }, [id])

  const reloadDays = async (nextSpan: number) => {
    if (!days) return
    setDaysLoading(true)
    setDaysError('')
    try {
      const to = todayIn(days.timezone)
      setDays(
        await fetchSiteWeatherDays(id, await token(), {
          from: spanStart(to, nextSpan),
          to,
        }),
      )
    } catch (err) {
      // The days shown stay those of the last span that loaded; say so.
      setDaysError(
        `Could not load ${nextSpan} days: ${
          err instanceof Error ? err.message : 'request failed'
        }. The days below are the last ones loaded.`,
      )
    } finally {
      setDaysLoading(false)
    }
  }

  if (state === 'loading') {
    return (
      <WorkspacePage crumbs={crumbs('Site')}>
        <WorkspaceLoading />
      </WorkspacePage>
    )
  }
  if (state === 'missing') return <Missing />
  if (state === 'refused' || state === 'error' || !days)
    return <Missing text={message || 'Could not load this site.'} />

  const name =
    location?.name || cameras[0]?.sublocation_name || `Location ${id}`
  // The rules shown are those the API judged by: the caller's own account
  // that gives them access, never another account's.
  const rules = rulesOwner(days, accounts, isAdmin)
  const zone = days.timezone

  return (
    <WorkspacePage crumbs={crumbs(name)}>
      <WorkspaceHeader
        eyebrow="Site"
        title={name}
        badges={location && <StatusPill status={location.status} />}
        meta={
          <span className="font-mono text-xs" data-testid="site-zone">
            {location?.state_name ? `${location.state_name} · ` : ''}
            {zoneCaption(zone, days.timezone_known)}
          </span>
        }
        actions={
          <Link
            to="/dashboard/overwatch"
            className={buttonClasses({ variant: 'secondary', size: 'sm' })}
          >
            <LayoutGrid size={14} />
            Overwatch
          </Link>
        }
      />

      <div className="space-y-10">
        <div className="grid grid-cols-1 gap-x-8 gap-y-10 xl:grid-cols-[minmax(0,7fr)_minmax(0,5fr)]">
          <div className="min-w-0">
            <SiteConditions
              locationId={id}
              name={name}
              getToken={getTokenRef.current}
              title="Now"
            />
          </div>
          <div className="min-w-0 space-y-10">
            <StrikesSection id={id} zone={zone} getToken={token} />
            <CamerasHere cameras={cameras} getToken={token} />
          </div>
        </div>

        {conditions && (
          <WorkspaceSection id="site-forecast" title="Forecast">
            <SiteForecast conditions={conditions} />
          </WorkspaceSection>
        )}

        <WorkspaceSection
          id="site-days"
          title="Weather days"
          note="What the weather was each day, from what was recorded here, judged by the rules below."
          actions={
            <div
              className="flex items-center gap-1 rounded-md border border-border p-0.5"
              role="group"
              aria-label="Days shown"
            >
              {SPANS.map((n) => (
                <button
                  key={n}
                  type="button"
                  aria-pressed={span === n}
                  disabled={daysLoading}
                  onClick={() => {
                    setSpan(n)
                    void reloadDays(n)
                  }}
                  className={`num h-7 rounded px-2.5 font-mono text-xs font-medium transition-colors duration-150 disabled:opacity-60 ${
                    span === n
                      ? 'bg-surface1 text-text'
                      : 'text-subtext1 hover:text-text'
                  }`}
                >
                  {n}d
                </button>
              ))}
              <span className="flex w-6 justify-center" aria-hidden="true">
                {daysLoading && (
                  <Loader2 size={13} className="animate-spin text-subtext0" />
                )}
              </span>
            </div>
          }
        >
          {daysError && (
            <p
              role="alert"
              className="mb-0 rounded-md bg-live/10 px-3.5 py-3 text-sm text-live"
              data-testid="days-error"
            >
              {daysError}
            </p>
          )}
          <RulesSummary
            days={days}
            heading={rules.heading}
            accountId={rules.editAccountId}
            getToken={token}
            onSaved={() => void reloadDays(span)}
          />
          {days.note && (
            <p className="mb-0 rounded-md bg-surface1 px-3.5 py-3 text-sm text-subtext1">
              {days.note}
            </p>
          )}
          {days.data.length > 0 && <WeatherDaysTable answer={days} />}
        </WorkspaceSection>

        <AlertHistorySection id={id} zone={zone} getToken={token} />
      </div>
    </WorkspacePage>
  )
}

/* ──── Cameras here ──── */

function CamerasHere({
  cameras,
  getToken,
}: {
  cameras: Array<OwnerVideo>
  getToken: () => Promise<string | null>
}) {
  return (
    <WorkspaceSection id="site-cameras" title="Cameras here">
      {cameras.length === 0 ? (
        <p className="mb-0 text-sm text-subtext1">
          No camera here that you can open.
        </p>
      ) : (
        <ul className="m-0 list-none divide-y divide-border overflow-hidden rounded-xl border border-border bg-surface0 p-0">
          {cameras.map((c) => (
            <li key={c.video_id}>
              <Link
                to="/dashboard/cameras/$videoId"
                params={{ videoId: String(c.video_id) }}
                className="flex items-center gap-3 px-4 py-3 no-underline transition-colors duration-150 hover:bg-surface1/50"
              >
                <OwnerCameraThumb video={c} getToken={getToken} />
                <span className="min-w-0 flex-1 truncate text-sm font-semibold text-text">
                  {c.title}
                </span>
                <StatusPill status={c.status} />
                <ChevronRight
                  size={15}
                  aria-hidden="true"
                  className="shrink-0 text-subtext0"
                />
              </Link>
            </li>
          ))}
        </ul>
      )}
    </WorkspaceSection>
  )
}

/* ──── Rules ──── */

function RulesSummary({
  days,
  heading,
  accountId,
  getToken,
  onSaved,
}: {
  days: WeatherDays
  heading: string
  /** The account whose rules these are, set only when the caller may change
   *  them (an admin of it, or staff). */
  accountId: number | null
  getToken: () => Promise<string | null>
  onSaved: () => void
}) {
  const [editing, setEditing] = useState<WeatherDayRulesAnswer | null>(null)
  const [opening, setOpening] = useState(false)
  const [error, setError] = useState('')

  const open = async () => {
    if (accountId === null) return
    setOpening(true)
    setError('')
    try {
      setEditing(await fetchWeatherDayRules(accountId, await getToken()))
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Could not load the rules.')
    } finally {
      setOpening(false)
    }
  }

  return (
    <div className="rounded-xl border border-border bg-surface0 px-4 py-3 sm:px-5">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <p className="mono-label mb-1">{heading}</p>
          <ul className="m-0 list-none space-y-0.5 p-0 text-sm text-subtext1">
            {rulesLines(days.rules).map((l) => (
              <li key={l}>{l}</li>
            ))}
          </ul>
        </div>
        {accountId !== null && (
          <Button
            size="sm"
            variant="secondary"
            disabled={opening}
            onClick={() => void open()}
          >
            <Settings2 size={14} />
            Edit rules
          </Button>
        )}
      </div>
      {error && <p className="mt-2 mb-0 text-sm text-live">{error}</p>}
      {editing && accountId !== null && (
        <DayRulesDialog
          accountId={accountId}
          current={editing}
          getToken={getToken}
          onClose={() => setEditing(null)}
          onSaved={() => {
            setEditing(null)
            onSaved()
          }}
        />
      )}
    </div>
  )
}

/* ──── Lightning range ──── */

function StrikesSection({
  id,
  zone,
  getToken,
}: {
  id: number
  zone: string
  getToken: () => Promise<string | null>
}) {
  // null: nothing to show (no coordinates, or refused); 'unavailable': the
  // feed is stale or the call failed, which must never read as "no strikes".
  const [strikes, setStrikes] = useState<
    Array<LightningStrike> | 'unavailable' | null | undefined
  >(undefined)
  const [now, setNow] = useState(() => new Date())
  const getTokenRef = useRef(getToken)
  getTokenRef.current = getToken

  useEffect(() => {
    let cancelled = false
    const load = () => {
      void (async () => {
        try {
          const list = await fetchSiteLightningStrikes(
            id,
            await getTokenRef.current(),
          )
          if (!cancelled) {
            setStrikes(list)
            setNow(new Date())
          }
        } catch (err) {
          if (cancelled) return
          if (
            err instanceof ApiV1Error &&
            (err.status === 404 || err.status === 403)
          )
            setStrikes(null)
          else setStrikes('unavailable')
        }
      })()
    }
    load()
    const stop = startPoll(load, STRIKES_POLL_MS, true)
    return () => {
      cancelled = true
      stop()
    }
  }, [id])

  if (strikes === null || strikes === undefined) return null
  return (
    <WorkspaceSection id="site-strikes" title="Lightning range">
      <div className="rounded-xl border border-border bg-surface0 p-4 sm:p-5">
        {strikes === 'unavailable' ? (
          <div className="flex items-center gap-2 text-sm text-label">
            <Zap size={14} aria-hidden="true" />
            Lightning data unavailable right now. Satellite-detected (NOAA
            GOES). Informational only — not a certified safety system.
          </div>
        ) : (
          <StrikeRangePlot strikes={strikes} timeZone={zone} now={now} />
        )}
      </div>
    </WorkspaceSection>
  )
}

/* ──── Alert history ──── */

function AlertHistorySection({
  id,
  zone,
  getToken,
}: {
  id: number
  zone: string
  getToken: () => Promise<string | null>
}) {
  const [rows, setRows] = useState<Array<AlertRecord>>([])
  const [next, setNext] = useState<string | null>(null)
  const [note, setNote] = useState<string | null>(null)
  const [state, setState] = useState<'loading' | 'ready' | 'error'>('loading')
  const [more, setMore] = useState(false)
  const getTokenRef = useRef(getToken)
  getTokenRef.current = getToken

  useEffect(() => {
    const run = { cancelled: false }
    getTokenRef
      .current()
      .then((t) => fetchSiteAlertHistory(id, t))
      .then((page) => {
        if (run.cancelled) return
        setRows(page.data)
        setNext(page.next_cursor)
        setNote(page.note)
        setState('ready')
      })
      .catch(() => {
        if (!run.cancelled) setState('error')
      })
    return () => {
      run.cancelled = true
    }
  }, [id])

  const loadMore = async () => {
    if (!next) return
    setMore(true)
    try {
      const page = await fetchSiteAlertHistory(
        id,
        await getTokenRef.current(),
        {
          cursor: next,
        },
      )
      setRows((r) => [...r, ...page.data])
      setNext(page.next_cursor)
    } catch {
      setState('error')
    } finally {
      setMore(false)
    }
  }

  return (
    <WorkspaceSection
      id="site-alerts"
      title="Alert history"
      note="National Weather Service alerts seen in force here in the last 30 days, newest first."
    >
      {state === 'loading' && (
        <Loader2 size={18} className="animate-spin text-subtext0" />
      )}
      {state === 'error' && (
        <p className="mb-0 text-sm text-live">
          The alert history could not be loaded.
        </p>
      )}
      {state === 'ready' && rows.length === 0 && (
        <p className="mb-0 rounded-md bg-surface1 px-3.5 py-3 text-sm text-subtext1">
          {note ?? 'No alert was seen in force here in this span.'}
        </p>
      )}
      {rows.length > 0 && (
        <ul
          className="m-0 list-none divide-y divide-border overflow-hidden rounded-xl border border-border bg-surface0 p-0"
          data-testid="alert-history"
        >
          {rows.map((a) => (
            <li key={`${a.source}-${a.id}`} className="px-4 py-3 sm:px-5">
              <p className="mb-0.5 font-medium text-text">
                {a.event}{' '}
                <span className="font-mono text-[11px] text-label">
                  {a.severity}
                </span>
              </p>
              {a.headline && (
                <p className="mb-1 text-sm text-subtext1">{a.headline}</p>
              )}
              <p className="num mb-0 font-mono text-[11px] break-words text-label">
                {a.onset && `From ${formatAt(a.onset, zone)} · `}
                {a.ends && `until ${formatAt(a.ends, zone)} · `}
                seen {formatAt(a.first_seen_at, zone)} to{' '}
                {formatAt(a.last_seen_at, zone)}
              </p>
            </li>
          ))}
        </ul>
      )}
      {next && (
        <Button
          size="sm"
          variant="secondary"
          disabled={more}
          onClick={() => void loadMore()}
        >
          {more && <Loader2 size={14} className="animate-spin" />}
          Load older alerts
        </Button>
      )}
    </WorkspaceSection>
  )
}
