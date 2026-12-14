import { Link, createFileRoute } from '@tanstack/react-router'
import { useEffect, useRef, useState } from 'react'
import { ArrowLeft, Camera, Loader2, LogIn, Settings2, Zap } from 'lucide-react'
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
import Button, { buttonClasses } from '@/components/Button'
import Panel from '@/components/ui/Panel'
import SectionHead from '@/components/ui/SectionHead'
import SiteConditions from '@/components/site/SiteConditions'
import SiteForecast from '@/components/site/SiteForecast'
import StrikeRangePlot from '@/components/site/StrikeRangePlot'
import WeatherDaysTable from '@/components/site/WeatherDaysTable'
import DayRulesDialog from '@/components/site/DayRulesDialog'
import { StatusPill } from '@/components/owner/ownerUi'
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
  const { isAuthenticated, isLoading, login } = useAuth()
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
              <h2 className="mb-0 font-display text-h3">Sign in to continue</h2>
              <p className="mb-0 text-sm text-subtext1">
                A site&apos;s weather record is only available to its team.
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
  const id = Number(locationId)
  if (!Number.isInteger(id) || id < 1) return <Missing />
  // Keyed: another location is a fresh page, nothing of the last one kept.
  return <SitePage key={id} id={id} />
}

const back = (
  <Link
    to="/dashboard/overwatch"
    className="mb-6 inline-flex items-center gap-1.5 font-mono text-xs text-label transition-colors hover:text-accent-ink"
  >
    <ArrowLeft size={13} />
    Overwatch
  </Link>
)

function Missing({ text }: { text?: string }) {
  return (
    <div className="page-container">
      {back}
      <Panel className="mx-auto max-w-md text-center">
        <h2 className="mb-1 font-display text-h3">
          {text ? 'This site is not available' : 'Site not found'}
        </h2>
        <p className="mb-4 text-sm text-subtext1">
          {text ??
            "It doesn't exist, or your account doesn't have access to it."}
        </p>
        <Link to="/dashboard" className={buttonClasses({ variant: 'primary' })}>
          Back to my cameras
        </Link>
      </Panel>
    </div>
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
      <div className="page-container">
        {back}
        <div className="flex min-h-[40vh] items-center justify-center">
          <Loader2 size={22} className="animate-spin text-subtext0" />
        </div>
      </div>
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
    <div className="page-container page-enter space-y-10">
      <div>
        {back}
        <SectionHead
          as="h1"
          eyebrow="Site"
          title={name}
          body={
            <p className="mono-label mb-0" data-testid="site-zone">
              {location?.state_name ? `${location.state_name} · ` : ''}
              {zoneCaption(zone, days.timezone_known)}
            </p>
          }
          className="mb-0"
        />
      </div>

      <section aria-labelledby="site-now" className="space-y-3">
        <SectionHead id="site-now" stacked title="Now" />
        <SiteConditions
          locationId={id}
          name={name}
          getToken={getTokenRef.current}
        />
      </section>

      <StrikesSection id={id} zone={zone} getToken={token} />

      {conditions && (
        <section aria-labelledby="site-forecast" className="space-y-3">
          <SectionHead id="site-forecast" stacked title="Forecast" />
          <SiteForecast conditions={conditions} />
        </section>
      )}

      <section aria-labelledby="site-days" className="space-y-3">
        <SectionHead
          id="site-days"
          stacked
          title="Weather days"
          body="What the weather was each day, from what was recorded here, judged by the rules below."
        />
        <div className="flex flex-wrap items-center gap-2">
          {SPANS.map((n) => (
            <Button
              key={n}
              size="sm"
              variant={span === n ? 'primary' : 'secondary'}
              disabled={daysLoading}
              onClick={() => {
                setSpan(n)
                void reloadDays(n)
              }}
            >
              {n} days
            </Button>
          ))}
          {daysLoading && (
            <Loader2 size={15} className="animate-spin text-subtext0" />
          )}
        </div>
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
      </section>

      <AlertHistorySection id={id} zone={zone} getToken={token} />

      <section aria-labelledby="site-cameras" className="space-y-3">
        <SectionHead id="site-cameras" stacked title="Cameras here" />
        {cameras.length === 0 ? (
          <p className="mb-0 text-sm text-subtext1">
            No camera here that you can open.
          </p>
        ) : (
          <ul className="m-0 grid list-none gap-2 p-0 sm:grid-cols-2">
            {cameras.map((c) => (
              <li key={c.video_id}>
                <Link
                  to="/dashboard/cameras/$videoId"
                  params={{ videoId: String(c.video_id) }}
                  className="flex items-center gap-3 rounded-lg border border-border bg-surface0 px-4 py-3 transition-colors hover:border-accent"
                >
                  <Camera size={16} className="shrink-0 text-label" />
                  <span className="min-w-0 flex-1 truncate font-medium text-text">
                    {c.title}
                  </span>
                  <StatusPill status={c.status} />
                </Link>
              </li>
            ))}
          </ul>
        )}
      </section>
    </div>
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
    <div className="rounded-md border border-border bg-surface0 px-4 py-3">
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
    <section aria-labelledby="site-strikes" className="space-y-3">
      <SectionHead id="site-strikes" stacked title="Lightning range" />
      <Panel>
        {strikes === 'unavailable' ? (
          <div className="flex items-center gap-2 text-sm text-label">
            <Zap size={14} aria-hidden="true" />
            Lightning data unavailable right now. Satellite-detected (NOAA
            GOES). Informational only — not a certified safety system.
          </div>
        ) : (
          <StrikeRangePlot strikes={strikes} timeZone={zone} now={now} />
        )}
      </Panel>
    </section>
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
    <section aria-labelledby="site-alerts" className="space-y-3">
      <SectionHead
        id="site-alerts"
        stacked
        title="Alert history"
        body="National Weather Service alerts seen in force here in the last 30 days, newest first."
      />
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
        <ul className="m-0 list-none space-y-2 p-0" data-testid="alert-history">
          {rows.map((a) => (
            <li
              key={`${a.source}-${a.id}`}
              className="rounded-md border border-border bg-surface0 px-4 py-3"
            >
              <p className="mb-0.5 font-medium text-text">
                {a.event}{' '}
                <span className="font-mono text-[11px] text-label">
                  {a.severity}
                </span>
              </p>
              {a.headline && (
                <p className="mb-1 text-sm text-subtext1">{a.headline}</p>
              )}
              <p className="mb-0 font-mono text-[11px] text-label">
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
    </section>
  )
}
