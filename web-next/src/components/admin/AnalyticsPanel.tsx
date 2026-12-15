import { useCallback, useEffect, useRef, useState } from 'react'
import { ArrowUpRight, BarChart3, Check, Copy, RefreshCw } from 'lucide-react'
import type {
  AdCampaignRow,
  MetricRow,
  StaffAnalyticsReport,
} from '@/lib/analytics'
import {
  formatCtr,
  formatSponsorReport,
  formatVisitDuration,
  percentDelta,
} from '@/lib/analytics'
import { PanelHeaderStatic } from '@/components/dashboardUi'
import Panel from '@/components/ui/Panel'

const WINDOWS: Array<7 | 30 | 90> = [7, 30, 90]

const KIND_LABELS: Record<string, string> = {
  construction_quote: 'Construction quotes',
  free_camera: 'Free camera apps',
  contact: 'Contact & sponsor',
}

export default function AnalyticsPanel({
  loadReport,
  initialReport,
  analyticsUrl,
}: {
  /** Fetches a window's report. The console shares the 30-day one with its
   *  sidebar and Ops, so opening this tab on 30d costs no second request;
   *  `force` is the Refresh button. */
  loadReport: (
    days: 7 | 30 | 90,
    force?: boolean,
  ) => Promise<StaffAnalyticsReport>
  /** The shared 30-day report when it has already arrived. */
  initialReport: StaffAnalyticsReport | null
  /** Umami's own address, for "Open Umami". */
  analyticsUrl: string
}) {
  const [days, setDays] = useState<7 | 30 | 90>(30)
  const [report, setReport] = useState<StaffAnalyticsReport | null>(
    initialReport,
  )
  const [loading, setLoading] = useState(!initialReport)
  const [error, setError] = useState<string | null>(null)
  const [copiedId, setCopiedId] = useState<number | null>(null)
  const reqIdRef = useRef(0)

  const load = useCallback(
    async (windowDays: 7 | 30 | 90, force = false) => {
      const reqId = ++reqIdRef.current
      setLoading(true)
      setError(null)
      try {
        const data = await loadReport(windowDays, force)
        if (reqId !== reqIdRef.current) return
        setReport(data)
      } catch (err) {
        if (reqId !== reqIdRef.current) return
        setReport(null)
        setError(
          err instanceof Error ? err.message : 'Failed to load analytics',
        )
      } finally {
        if (reqId === reqIdRef.current) setLoading(false)
      }
    },
    [loadReport],
  )

  useEffect(() => {
    void load(days)
  }, [days, load])

  // Only show report numbers that belong to the active window so a slow 30d
  // load can never render under a 7d heading.
  const activeReport = report && report.days === days ? report : null

  const copySponsor = async (campaign: AdCampaignRow) => {
    if (!activeReport) return
    const text = formatSponsorReport(
      campaign,
      activeReport.days,
      activeReport.generated_at,
    )
    try {
      await navigator.clipboard.writeText(text)
      setCopiedId(campaign.ad_id)
      window.setTimeout(() => {
        setCopiedId((cur) => (cur === campaign.ad_id ? null : cur))
      }, 2000)
    } catch {
      /* clipboard blocked */
    }
  }

  const traffic = activeReport?.traffic ?? null
  const visitorsDelta = traffic
    ? percentDelta(traffic.visitors, traffic.prev_visitors)
    : null
  const pvDelta = traffic
    ? percentDelta(traffic.pageviews, traffic.prev_pageviews)
    : null
  const bouncePct =
    traffic && traffic.visits > 0
      ? Math.round(
          (Math.min(traffic.bounces, traffic.visits) / traffic.visits) * 100,
        )
      : 0
  const periodLeads =
    activeReport?.business.leads_by_kind.reduce(
      (acc, row) => acc + row.count,
      0,
    ) ?? 0

  return (
    <div className="space-y-6">
      <PanelHeaderStatic
        title="Analytics"
        subtitle="Web traffic from Umami beside exact sponsor billing and lead counts"
        actions={
          <>
            {/* Reserved from the first paint, so the controls never jump
                when the count arrives. */}
            <span className="inline-flex h-9 min-w-[7.5rem] items-center gap-2 rounded-lg border border-border bg-surface0 px-3 font-mono text-xs text-text">
              <span
                className={`h-2 w-2 rounded-full ${traffic ? 'bg-live' : 'bg-overlay2'}`}
                style={
                  traffic
                    ? { animation: 'pulse-live 2s ease-in-out infinite' }
                    : undefined
                }
                aria-hidden="true"
              />
              {traffic
                ? `${traffic.active_visitors} online now`
                : activeReport
                  ? 'Traffic off'
                  : 'Loading'}
            </span>
            <div
              role="group"
              aria-label="Date range"
              className="inline-flex h-9 items-center rounded-lg border border-border bg-surface0 p-0.5"
            >
              {WINDOWS.map((w) => (
                <button
                  key={w}
                  type="button"
                  onClick={() => setDays(w)}
                  aria-pressed={days === w}
                  className={`h-full rounded-md px-3 font-mono text-xs transition-colors ${
                    days === w
                      ? 'bg-accent font-semibold text-on-accent'
                      : 'text-subtext1 hover:text-text'
                  }`}
                >
                  {w}d
                </button>
              ))}
            </div>
            <button
              type="button"
              onClick={() => void load(days, true)}
              disabled={loading}
              className="inline-flex h-9 items-center gap-1.5 rounded-lg border border-border bg-surface0 px-3 text-xs font-medium text-text transition-colors hover:border-border-input disabled:opacity-50"
            >
              <RefreshCw size={14} className={loading ? 'animate-spin' : ''} />
              Refresh
            </button>
            <a
              href={analyticsUrl}
              target="_blank"
              rel="noopener noreferrer"
              className="inline-flex h-9 items-center gap-1.5 rounded-lg border border-border bg-surface0 px-3 text-xs font-medium text-accent-ink no-underline transition-colors hover:border-accent"
            >
              Open Umami
              <ArrowUpRight size={14} aria-hidden="true" />
            </a>
          </>
        }
      />

      {error && (
        <Panel>
          <p className="mb-0 text-sm text-live">{error}</p>
        </Panel>
      )}

      {activeReport?.traffic_status === 'error' && (
        <Panel>
          <p className="mb-0 text-sm text-subtext1">
            Umami traffic is temporarily unreachable. Exact ad billing, camera
            rankings, and lead counts below are still live from Postgres.
          </p>
        </Panel>
      )}

      {/* ── KPI Strip ── */}
      <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">
        <KpiCard
          label={`Visitors (${days}d)`}
          value={traffic ? traffic.visitors.toLocaleString('en-US') : '—'}
          note={
            traffic
              ? visitorsDelta !== null
                ? `${visitorsDelta >= 0 ? '+' : ''}${visitorsDelta}% vs prior ${days}d`
                : `${traffic.visits.toLocaleString('en-US')} visits`
              : activeReport?.traffic_status === 'unconfigured'
                ? 'Umami not configured'
                : 'Unavailable'
          }
          loading={loading && !activeReport}
        />
        <KpiCard
          label={`Pageviews (${days}d)`}
          value={traffic ? traffic.pageviews.toLocaleString('en-US') : '—'}
          note={
            traffic
              ? `${bouncePct}% bounce · avg ${formatVisitDuration(traffic.total_time, traffic.visits)}${
                  pvDelta !== null
                    ? ` (${pvDelta >= 0 ? '+' : ''}${pvDelta}%)`
                    : ''
                }`
              : 'Waiting on traffic feed'
          }
          loading={loading && !activeReport}
        />
        <KpiCard
          label={`Ad plays (${days}d)`}
          value={
            activeReport
              ? activeReport.ads.total_impressions.toLocaleString('en-US')
              : '—'
          }
          note={
            activeReport
              ? `${activeReport.ads.total_clicks.toLocaleString('en-US')} clicks · ${formatCtr(activeReport.ads.total_impressions, activeReport.ads.total_clicks)} CTR`
              : ''
          }
          loading={loading && !activeReport}
        />
        <KpiCard
          label={`Leads (${days}d)`}
          value={activeReport ? periodLeads.toLocaleString('en-US') : '—'}
          note={
            activeReport
              ? `${activeReport.business.unhandled_leads} open in inbox · ${activeReport.business.company_accounts} company accounts`
              : ''
          }
          loading={loading && !activeReport}
        />
      </div>

      {/* ── Daily Charts ── */}
      <div className="grid gap-4 lg:grid-cols-2">
        <Panel>
          <div className="mb-4 flex items-center justify-between gap-2">
            <div>
              <h3 className="mb-0 text-base font-semibold text-text">
                Daily pageviews
              </h3>
              <p className="mb-0 text-xs text-subtext1">
                From self-hosted Umami (UTC)
              </p>
            </div>
            <BarChart3 size={16} className="text-subtext0" aria-hidden="true" />
          </div>
          <DailyBarChart
            days={days}
            generatedAt={activeReport?.generated_at ?? ''}
            points={(traffic?.daily ?? []).map((d) => ({
              date: d.date,
              primary: d.pageviews,
              secondary: d.sessions,
            }))}
            primaryLabel="pageviews"
            secondaryLabel="sessions"
            emptyText={
              activeReport?.traffic_status === 'unconfigured'
                ? 'Configure UMAMI_* env vars to display live web traffic.'
                : 'No traffic recorded yet in this window.'
            }
          />
        </Panel>

        <Panel>
          <div className="mb-4 flex items-center justify-between gap-2">
            <div>
              <h3 className="mb-0 text-base font-semibold text-text">
                Daily sponsor plays
              </h3>
              <p className="mb-0 text-xs text-subtext1">
                Exact billing rows from Postgres (never sampled)
              </p>
            </div>
            <BarChart3 size={16} className="text-subtext0" aria-hidden="true" />
          </div>
          <DailyBarChart
            days={days}
            generatedAt={activeReport?.generated_at ?? ''}
            points={(activeReport?.ads.daily ?? []).map((d) => ({
              date: d.date,
              primary: d.impressions,
              secondary: d.clicks,
            }))}
            primaryLabel="plays"
            secondaryLabel="clicks"
            emptyText="No ad plays recorded in this window."
          />
        </Panel>
      </div>

      {/* ── Sponsor Billing Report ── */}
      <Panel>
        <div className="mb-4 flex flex-wrap items-center justify-between gap-2">
          <div>
            <h3 className="mb-0 text-base font-semibold text-text">
              Sponsor billing report (last {days} days)
            </h3>
            <p className="mb-0 text-xs text-subtext1">
              Click “Copy report” on any campaign for a ready-to-send client
              summary.
            </p>
          </div>
        </div>
        {!activeReport || activeReport.ads.campaigns.length === 0 ? (
          <p className="mb-0 text-sm text-subtext1">No ad campaigns yet.</p>
        ) : (
          <div className="overflow-x-auto">
            <table className="w-full border-collapse text-left text-sm">
              <thead>
                <tr className="border-b border-border font-mono text-xs text-subtext1 uppercase">
                  <th className="py-2 pr-4 font-normal">Campaign</th>
                  <th className="py-2 pr-4 font-normal">Placement</th>
                  <th className="py-2 pr-4 font-normal">Status</th>
                  <th className="py-2 pr-4 text-right font-normal">Plays</th>
                  <th className="py-2 pr-4 text-right font-normal">Clicks</th>
                  <th className="py-2 pr-4 text-right font-normal">CTR</th>
                  <th className="py-2 text-right font-normal">Report</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-border">
                {activeReport.ads.campaigns.map((c) => {
                  const isCopied = copiedId === c.ad_id
                  return (
                    <tr key={c.ad_id}>
                      <td className="py-2.5 pr-4 font-medium text-text">
                        {c.name}
                      </td>
                      <td className="py-2.5 pr-4 text-subtext1">{c.scope}</td>
                      <td className="py-2.5 pr-4">
                        <span
                          className={`inline-block rounded-sm px-1.5 py-0.5 font-mono text-[11px] ${
                            c.enabled
                              ? 'bg-accent/15 text-accent-ink'
                              : 'bg-surface1 text-subtext0'
                          }`}
                        >
                          {c.enabled ? 'Active' : 'Paused'}
                        </span>
                      </td>
                      <td className="num py-2.5 pr-4 text-right text-text">
                        {c.impressions.toLocaleString('en-US')}
                      </td>
                      <td className="num py-2.5 pr-4 text-right text-text">
                        {c.clicks.toLocaleString('en-US')}
                      </td>
                      <td className="num py-2.5 pr-4 text-right text-subtext1">
                        {formatCtr(c.impressions, c.clicks)}
                      </td>
                      <td className="py-2.5 text-right">
                        <button
                          type="button"
                          disabled={loading}
                          onClick={() => void copySponsor(c)}
                          className="inline-flex items-center gap-1.5 rounded-md border border-border bg-surface1 px-2.5 py-1 text-xs font-medium text-text transition-colors hover:border-accent hover:text-accent-ink disabled:opacity-50"
                        >
                          {isCopied ? (
                            <>
                              <Check size={13} />
                              Copied
                            </>
                          ) : (
                            <>
                              <Copy size={13} />
                              Copy report
                            </>
                          )}
                        </button>
                      </td>
                    </tr>
                  )
                })}
              </tbody>
            </table>
          </div>
        )}
      </Panel>

      {/* ── Ranked Breakdowns ── */}
      <div className="grid gap-4 lg:grid-cols-3">
        <MetricListCard
          title="Top pages"
          subtitle="Views by path (Umami)"
          rows={traffic?.top_pages ?? []}
          emptyText="No pageview data yet."
        />
        <MetricListCard
          title="Top referrers"
          subtitle="Where visitors come from"
          rows={traffic?.top_referrers ?? []}
          emptyText="No referrer data yet."
        />
        <Panel>
          <h3 className="mb-0.5 text-base font-semibold text-text">
            Top cameras
          </h3>
          <p className="mb-4 text-xs text-subtext1">
            Lifetime views across {activeReport?.business.active_cameras ?? 0}{' '}
            active cameras
          </p>
          {!activeReport || activeReport.top_cameras.length === 0 ? (
            <p className="mb-0 text-sm text-subtext1">No camera views yet.</p>
          ) : (
            <ol className="m-0 list-none space-y-2 p-0 text-sm">
              {activeReport.top_cameras.map((cam) => (
                <li
                  key={cam.video_id}
                  className="flex items-baseline justify-between gap-3 border-b border-border pb-2 last:border-b-0 last:pb-0"
                >
                  <span className="min-w-0 truncate">
                    <span className="font-medium text-text">{cam.title}</span>
                    {cam.location && (
                      <span className="ml-1.5 text-xs text-subtext1">
                        {cam.location}
                      </span>
                    )}
                  </span>
                  <span className="num shrink-0 text-xs text-subtext1">
                    {cam.views.toLocaleString('en-US')}
                  </span>
                </li>
              ))}
            </ol>
          )}
        </Panel>
      </div>

      {/* ── Custom Events & Leads ── */}
      <div className="grid gap-4 lg:grid-cols-2">
        <MetricListCard
          title="Tracked events"
          subtitle="Conversions & tile interactions (Umami)"
          rows={traffic?.top_events ?? []}
          emptyText="No custom events recorded yet."
        />
        <MetricListCard
          title={`Leads by form (last ${days}d)`}
          subtitle="Public inquiries saved in Postgres"
          rows={(activeReport?.business.leads_by_kind ?? []).map((r) => ({
            label: KIND_LABELS[r.kind] ?? r.kind,
            count: r.count,
          }))}
          emptyText="No leads submitted in this window."
        />
      </div>
    </div>
  )
}

function KpiCard({
  label,
  value,
  note,
  loading,
}: {
  label: string
  value: string
  note: string
  loading: boolean
}) {
  return (
    <Panel>
      <div className="mono-label">{label}</div>
      {loading ? (
        <>
          <span className="mt-2 block h-8 w-20 animate-pulse rounded bg-surface1" />
          <span className="mt-1 block h-4 w-28 animate-pulse rounded bg-surface1" />
        </>
      ) : (
        <>
          <p className="num mt-2 mb-0 text-3xl leading-8 font-bold text-text">
            {value}
          </p>
          <p className="mt-1 mb-0 truncate text-xs leading-4 text-subtext1">
            {note}
          </p>
        </>
      )}
    </Panel>
  )
}

function buildDailySeries(
  days: number,
  generatedAt: string,
  points: Array<{ date: string; primary: number; secondary: number }>,
) {
  const byDate = new Map(points.map((p) => [p.date, p]))
  const anchorMs = Date.parse(generatedAt)
  const end = Number.isFinite(anchorMs) ? new Date(anchorMs) : new Date()
  const out: Array<{ date: string; primary: number; secondary: number }> = []
  for (let i = days - 1; i >= 0; i--) {
    const d = new Date(
      Date.UTC(end.getUTCFullYear(), end.getUTCMonth(), end.getUTCDate() - i),
    )
    const key = d.toISOString().slice(0, 10)
    out.push(byDate.get(key) ?? { date: key, primary: 0, secondary: 0 })
  }
  return out
}

function DailyBarChart({
  days,
  generatedAt,
  points,
  primaryLabel,
  secondaryLabel,
  emptyText,
}: {
  days: number
  generatedAt: string
  points: Array<{ date: string; primary: number; secondary: number }>
  primaryLabel: string
  secondaryLabel: string
  emptyText: string
}) {
  const hasAny = points.some((p) => p.primary > 0 || p.secondary > 0)
  if (!hasAny) {
    return (
      <div className="flex h-40 items-center justify-center rounded-lg border border-dashed border-border text-sm text-subtext1">
        {emptyText}
      </div>
    )
  }

  const series = buildDailySeries(days, generatedAt, points)
  const peak = Math.max(0, ...series.map((p) => p.primary))
  const scale = peak > 0 ? peak : 1
  const first = series[0]?.date ?? ''
  const last = series[series.length - 1]?.date ?? ''
  const slot = 10
  const barWidth = series.length > 45 ? 7.5 : 8
  const width = series.length * slot

  return (
    <div>
      <div className="rounded-lg bg-base/60 p-3">
        <svg
          viewBox={`0 0 ${width} 100`}
          preserveAspectRatio="none"
          role="img"
          aria-label={`Daily ${primaryLabel} chart from ${first} to ${last}`}
          className="block h-36 w-full"
        >
          {series.map((p, i) => {
            const h = p.primary > 0 ? Math.max(3, (p.primary / scale) * 96) : 0
            return (
              <g key={p.date}>
                <rect
                  x={i * slot + (slot - barWidth) / 2}
                  y={100 - h}
                  width={barWidth}
                  height={h}
                  rx={1.5}
                  className="fill-accent/85 transition-opacity hover:fill-accent"
                >
                  <title>{`${p.date}: ${p.primary.toLocaleString('en-US')} ${primaryLabel}, ${p.secondary.toLocaleString('en-US')} ${secondaryLabel}`}</title>
                </rect>
              </g>
            )
          })}
        </svg>
      </div>
      <div className="mt-2 flex items-center justify-between font-mono text-[11px] text-subtext0">
        <span>{first}</span>
        <span>Peak: {peak.toLocaleString('en-US')}</span>
        <span>{last}</span>
      </div>
    </div>
  )
}

function MetricListCard({
  title,
  subtitle,
  rows,
  emptyText,
}: {
  title: string
  subtitle: string
  rows: Array<MetricRow>
  emptyText: string
}) {
  const max = Math.max(1, ...rows.map((r) => r.count))
  return (
    <Panel>
      <h3 className="mb-0.5 text-base font-semibold text-text">{title}</h3>
      <p className="mb-4 text-xs text-subtext1">{subtitle}</p>
      {rows.length === 0 ? (
        <p className="mb-0 text-sm text-subtext1">{emptyText}</p>
      ) : (
        <ul className="m-0 list-none space-y-2.5 p-0 text-sm">
          {rows.map((row) => (
            <li key={row.label} className="space-y-1">
              <div className="flex items-baseline justify-between gap-3">
                <span className="min-w-0 truncate text-text">{row.label}</span>
                <span className="num shrink-0 text-xs text-subtext1">
                  {row.count.toLocaleString('en-US')}
                </span>
              </div>
              <div className="h-1 w-full overflow-hidden rounded-full bg-surface1">
                <div
                  style={{
                    width: `${Math.max(4, Math.round((row.count / max) * 100))}%`,
                  }}
                  className="h-full rounded-full bg-accent/70"
                />
              </div>
            </li>
          ))}
        </ul>
      )}
    </Panel>
  )
}
