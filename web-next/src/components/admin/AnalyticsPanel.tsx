import { useCallback, useEffect, useState } from 'react'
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
import { fetchStaffAnalytics } from '@/lib/api'
import { resolveOpsLinks } from '@/lib/adminOps'
import { resolveAuthConfig } from '@/lib/authConfig'
import { PanelHeaderStatic } from '@/components/dashboardUi'
import Panel from '@/components/ui/Panel'

const WINDOWS: Array<7 | 30 | 90> = [7, 30, 90]

const OPS_LINKS = resolveOpsLinks(
  resolveAuthConfig(import.meta.env),
  import.meta.env,
)

const KIND_LABELS: Record<string, string> = {
  construction_quote: 'Construction quotes',
  free_camera: 'Free camera apps',
  contact: 'Contact & sponsor',
}

export default function AnalyticsPanel({
  getToken,
}: {
  getToken: () => Promise<string | null>
}) {
  const [days, setDays] = useState<7 | 30 | 90>(30)
  const [report, setReport] = useState<StaffAnalyticsReport | null>(null)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)
  const [copiedId, setCopiedId] = useState<number | null>(null)

  const load = useCallback(
    async (windowDays: 7 | 30 | 90) => {
      setLoading(true)
      setError(null)
      try {
        const token = await getToken()
        const data = await fetchStaffAnalytics(token, windowDays)
        setReport(data)
      } catch (err) {
        setError(
          err instanceof Error ? err.message : 'Failed to load analytics',
        )
      } finally {
        setLoading(false)
      }
    },
    [getToken],
  )

  useEffect(() => {
    void load(days)
  }, [days, load])

  const copySponsor = async (campaign: AdCampaignRow) => {
    if (!report) return
    const text = formatSponsorReport(campaign, report.days, report.generated_at)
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

  const traffic = report?.traffic ?? null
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
    report?.business.leads_by_kind.reduce((acc, row) => acc + row.count, 0) ?? 0

  return (
    <div className="space-y-8">
      <div className="flex flex-wrap items-end justify-between gap-4">
        <PanelHeaderStatic
          title="Analytics"
          subtitle="Live web traffic from Umami paired with exact sponsor billing and lead counts"
        />
        <div className="flex flex-wrap items-center gap-2">
          {traffic && (
            <span className="inline-flex items-center gap-2 rounded-lg border border-border bg-surface0 px-3 py-2 font-mono text-xs text-text">
              <span
                className="h-2 w-2 rounded-full bg-live"
                aria-hidden="true"
              />
              {traffic.active_visitors} online now
            </span>
          )}
          <div
            role="group"
            aria-label="Date range"
            className="inline-flex rounded-lg border border-border bg-surface0 p-0.5"
          >
            {WINDOWS.map((w) => (
              <button
                key={w}
                type="button"
                onClick={() => setDays(w)}
                aria-pressed={days === w}
                className={`rounded-md px-3 py-1.5 font-mono text-xs transition-colors ${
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
            onClick={() => void load(days)}
            disabled={loading}
            className="inline-flex h-9 items-center gap-1.5 rounded-lg border border-border bg-surface0 px-3 text-xs font-medium text-text transition-colors hover:border-border-input disabled:opacity-50"
          >
            <RefreshCw size={14} className={loading ? 'animate-spin' : ''} />
            Refresh
          </button>
          <a
            href={OPS_LINKS.analytics}
            target="_blank"
            rel="noopener noreferrer"
            className="inline-flex h-9 items-center gap-1.5 rounded-lg border border-border bg-surface0 px-3 text-xs font-medium text-accent-ink transition-colors hover:border-accent"
          >
            Open Umami
            <ArrowUpRight size={14} aria-hidden="true" />
          </a>
        </div>
      </div>

      {error && (
        <Panel>
          <p className="mb-0 text-sm text-live">{error}</p>
        </Panel>
      )}

      {report?.traffic_status === 'error' && (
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
              : report?.traffic_status === 'unconfigured'
                ? 'Umami not configured'
                : 'Unavailable'
          }
          loading={loading && !report}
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
          loading={loading && !report}
        />
        <KpiCard
          label={`Ad plays (${days}d)`}
          value={
            report ? report.ads.total_impressions.toLocaleString('en-US') : '—'
          }
          note={
            report
              ? `${report.ads.total_clicks.toLocaleString('en-US')} clicks · ${formatCtr(report.ads.total_impressions, report.ads.total_clicks)} CTR`
              : ''
          }
          loading={loading && !report}
        />
        <KpiCard
          label={`Leads (${days}d)`}
          value={report ? periodLeads.toLocaleString('en-US') : '—'}
          note={
            report
              ? `${report.business.unhandled_leads} open in inbox · ${report.business.company_accounts} company accounts`
              : ''
          }
          loading={loading && !report}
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
            points={(traffic?.daily ?? []).map((d) => ({
              date: d.date,
              primary: d.pageviews,
              secondary: d.sessions,
            }))}
            primaryLabel="pageviews"
            secondaryLabel="sessions"
            emptyText={
              report?.traffic_status === 'unconfigured'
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
            points={(report?.ads.daily ?? []).map((d) => ({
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
        {!report || report.ads.campaigns.length === 0 ? (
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
                {report.ads.campaigns.map((c) => {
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
                          onClick={() => void copySponsor(c)}
                          className="inline-flex items-center gap-1.5 rounded-md border border-border bg-surface1 px-2.5 py-1 text-xs font-medium text-text transition-colors hover:border-accent hover:text-accent-ink"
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
            Lifetime views across {report?.business.active_cameras ?? 0} active
            cameras
          </p>
          {!report || report.top_cameras.length === 0 ? (
            <p className="mb-0 text-sm text-subtext1">No camera views yet.</p>
          ) : (
            <ol className="m-0 list-none space-y-2 p-0 text-sm">
              {report.top_cameras.map((cam) => (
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
          rows={(report?.business.leads_by_kind ?? []).map((r) => ({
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

function DailyBarChart({
  points,
  primaryLabel,
  secondaryLabel,
  emptyText,
}: {
  points: Array<{ date: string; primary: number; secondary: number }>
  primaryLabel: string
  secondaryLabel: string
  emptyText: string
}) {
  if (points.length === 0) {
    return (
      <div className="flex h-40 items-center justify-center rounded-lg border border-dashed border-border text-sm text-subtext1">
        {emptyText}
      </div>
    )
  }
  const maxVal = Math.max(1, ...points.map((p) => p.primary))
  const first = points[0]?.date ?? ''
  const last = points[points.length - 1]?.date ?? ''

  return (
    <div>
      <div
        className="flex h-40 items-end gap-1 rounded-lg bg-base/60 p-3"
        role="img"
        aria-label={`Daily ${primaryLabel} chart from ${first} to ${last}`}
      >
        {points.map((p) => {
          const pct = Math.max(4, Math.round((p.primary / maxVal) * 100))
          return (
            <div
              key={p.date}
              title={`${p.date}: ${p.primary.toLocaleString('en-US')} ${primaryLabel}, ${p.secondary.toLocaleString('en-US')} ${secondaryLabel}`}
              className="group flex h-full min-w-0 flex-1 items-end"
            >
              <div
                style={{ height: `${pct}%` }}
                className="w-full rounded-t-xs bg-accent/80 transition-colors group-hover:bg-accent"
              />
            </div>
          )
        })}
      </div>
      <div className="mt-2 flex items-center justify-between font-mono text-[11px] text-subtext0">
        <span>{first}</span>
        <span>Peak: {maxVal.toLocaleString('en-US')}</span>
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
