import { Link } from '@tanstack/react-router'
import {
  ArrowRight,
  ArrowUpRight,
  BarChart3,
  BookOpen,
  Bug,
  Cctv,
  MonitorPlay,
  ShieldCheck,
  TriangleAlert,
} from 'lucide-react'
import type { ReactNode } from 'react'
import type { LucideIcon } from 'lucide-react'
import type { StreamDetail, Video } from '@/lib/types'
import type { AdminTab } from '@/lib/adminNav'
import type { CameraFilter, FleetSnapshot, OpsLinks } from '@/lib/adminOps'
import type { StaffAnalyticsReport } from '@/lib/analytics'
import {
  attentionItems,
  cameraPublicPath,
  formatUptime,
  sortStreamsByHealth,
} from '@/lib/adminOps'
import { formatCtr } from '@/lib/analytics'
import { PanelHeaderStatic } from '@/components/dashboardUi'
import Panel from '@/components/ui/Panel'
import CameraThumb from '@/components/admin/CameraThumb'

/* ════════════════════════════════════════════════
   Ops — the console's landing page. What needs a
   person, four numbers that say whether the network,
   the traffic and the sponsors are healthy, then the
   streams, the busiest cameras and every staff tool.
   All of it from lists the console already loaded and
   the one shared 30-day analytics report.
   ════════════════════════════════════════════════ */

const STREAMS_SHOWN = 8
const n = (value: number) => value.toLocaleString('en-US')

export default function OpsPanel({
  videos,
  streams,
  snap,
  pendingReview,
  report,
  loading,
  reportLoading,
  links,
  onGo,
  onFilterCameras,
}: {
  videos: Array<Video>
  streams: Array<StreamDetail>
  snap: FleetSnapshot
  /** Pending cameras and locations together: the review queue's length. */
  pendingReview: number
  /** The shared 30-day report; null until it loads, or when it failed. */
  report: StaffAnalyticsReport | null
  loading: boolean
  reportLoading: boolean
  links: OpsLinks
  onGo: (tab: AdminTab) => void
  /** Opens Cameras with that filter already on. */
  onFilterCameras: (filter: CameraFilter) => void
}) {
  const attention = loading
    ? []
    : attentionItems(snap, pendingReview, report?.business.unhandled_leads ?? 0)
  const streamsDown = snap.streamsTotal - snap.streamsRunning
  const traffic = report?.traffic ?? null
  const waitingOnReport = reportLoading && !report
  const sorted = sortStreamsByHealth(streams)

  const cameraNote = [
    `of ${n(videos.length)}`,
    snap.camerasPending > 0 && `${n(snap.camerasPending)} pending`,
    snap.camerasDown > 0 && `${n(snap.camerasDown)} paused or off`,
  ]
    .filter(Boolean)
    .join(' · ')

  return (
    <div className="space-y-6">
      <PanelHeaderStatic
        title="Ops"
        subtitle="Network health, traffic and sponsor delivery at a glance"
      />

      {/* ── Attention required ── */}
      {attention.length > 0 && (
        <section
          aria-label="Attention required"
          className="overflow-hidden rounded-xl border border-live/30 bg-live/[0.04]"
        >
          <h3 className="mono-label mb-0 flex items-center gap-2 border-b border-live/20 px-4 py-3 text-live sm:px-5">
            <TriangleAlert size={14} aria-hidden="true" />
            Attention required
          </h3>
          <ul className="m-0 list-none divide-y divide-live/15 p-0">
            {attention.map((item) => (
              <li
                key={item.tab}
                className="flex flex-wrap items-center justify-between gap-x-4 gap-y-1 px-4 py-2.5 sm:px-5"
              >
                <span className="text-sm font-medium text-text">
                  {item.text}
                </span>
                <button
                  type="button"
                  onClick={() =>
                    item.tab === 'cameras'
                      ? onFilterCameras('off')
                      : onGo(item.tab)
                  }
                  className="inline-flex items-center gap-1.5 rounded-md py-1 text-sm font-semibold text-accent-ink transition-colors duration-150 hover:text-text"
                >
                  {item.cta}
                  <ArrowRight size={14} aria-hidden="true" />
                </button>
              </li>
            ))}
          </ul>
        </section>
      )}

      {/* ── Operations pulse ── */}
      <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 xl:grid-cols-4">
        <PulseCard
          label="Active cameras"
          value={n(snap.camerasActive)}
          note={cameraNote}
          loading={loading}
          onClick={() => onGo('cameras')}
        />
        <PulseCard
          label="Ingest streams"
          value={n(snap.streamsRunning)}
          suffix={`/ ${n(snap.streamsTotal)}`}
          note={
            snap.streamsTotal === 0
              ? 'No streams on the streaming server'
              : streamsDown > 0
                ? `${n(streamsDown)} not running`
                : 'All running'
          }
          alert={streamsDown > 0}
          loading={loading}
          onClick={() => onGo('streams')}
        />
        <PulseCard
          label="Web traffic (30d)"
          value={traffic ? n(traffic.visitors) : '—'}
          suffix={traffic ? 'visitors' : undefined}
          note={
            traffic
              ? `${n(traffic.pageviews)} pageviews`
              : report?.traffic_status === 'unconfigured'
                ? 'Umami is not configured'
                : 'Traffic is unavailable'
          }
          pill={
            traffic && (
              <span className="num inline-flex shrink-0 items-center gap-1.5 text-xs text-subtext1">
                <span
                  aria-hidden="true"
                  className="h-1.5 w-1.5 rounded-full bg-live"
                  style={{ animation: 'pulse-live 2s ease-in-out infinite' }}
                />
                {n(traffic.active_visitors)} online
              </span>
            )
          }
          loading={waitingOnReport}
          onClick={() => onGo('analytics')}
        />
        <PulseCard
          label="Sponsor delivery (30d)"
          value={report ? n(report.ads.total_impressions) : '—'}
          suffix={report ? 'plays' : undefined}
          note={
            report
              ? `${n(report.ads.total_clicks)} clicks · ${formatCtr(report.ads.total_impressions, report.ads.total_clicks)} CTR · ${n(snap.adsRunning)} running`
              : 'Ad delivery is unavailable'
          }
          loading={waitingOnReport}
          onClick={() => onGo('ads')}
        />
      </div>

      <div className="grid grid-cols-1 gap-6 xl:grid-cols-[minmax(0,7fr)_minmax(0,5fr)]">
        <div className="min-w-0 space-y-6">
          {/* ── Stream health ── */}
          <Panel padding="none">
            <CardHead
              title="Stream health"
              action={`Manage ${streams.length > STREAMS_SHOWN ? `all ${n(streams.length)} ` : ''}streams`}
              onAction={() => onGo('streams')}
            />
            {loading ? (
              <RowSkeleton rows={4} />
            ) : sorted.length === 0 ? (
              <Empty text="No streams on the streaming server." />
            ) : (
              <ul className="m-0 list-none divide-y divide-border p-0">
                {sorted.slice(0, STREAMS_SHOWN).map((s) => (
                  <StreamLine key={s.streamId} stream={s} />
                ))}
              </ul>
            )}
          </Panel>

          {/* ── Staff tools ── */}
          <section aria-labelledby="ops-tools">
            <h3 id="ops-tools" className="mono-label mb-3">
              Staff tools
            </h3>
            <div className="grid gap-3 sm:grid-cols-2">
              <Tool
                to="/dashboard/overwatch"
                icon={MonitorPlay}
                title="Overwatch"
                body="Every camera on one wall"
              />
              <Tool
                href={links.analytics}
                icon={BarChart3}
                title="Umami"
                body="Traffic, referrers and events"
              />
              <Tool
                href={links.errors}
                icon={Bug}
                title="GlitchTip"
                body="Crashes and 500s"
              />
              {links.identityAdmin && (
                <Tool
                  href={links.identityAdmin}
                  icon={ShieldCheck}
                  title="Authentik"
                  body="Users, sign-in and staff groups"
                />
              )}
              <Tool
                href={links.command}
                icon={Cctv}
                title="Fleet Command"
                body="Camera hardware and firmware"
              />
              <Tool
                to="/developers"
                icon={BookOpen}
                title="API and MCP docs"
                body="v1 API, tokens and webhooks"
              />
            </div>
          </section>
        </div>

        <div className="min-w-0 space-y-6">
          {/* ── Top cameras ── */}
          <Panel padding="none">
            <CardHead
              title="Top cameras"
              action="Analytics"
              onAction={() => onGo('analytics')}
            />
            {waitingOnReport ? (
              <RowSkeleton rows={5} />
            ) : !report ? (
              <Empty text="Top cameras unavailable." />
            ) : report.top_cameras.length === 0 ? (
              <Empty text="No camera views yet." />
            ) : (
              <ol className="m-0 list-none divide-y divide-border p-0">
                {report.top_cameras.map((cam) => {
                  const video = videos.find((v) => v.video_id === cam.video_id)
                  const path = video ? cameraPublicPath(video) : null
                  return (
                    <li
                      key={cam.video_id}
                      className="flex items-center gap-3 px-4 py-2.5 sm:px-5"
                    >
                      <CameraThumb video={video} className="h-9 w-16" />
                      <span className="min-w-0 flex-1">
                        <span className="block truncate text-sm font-medium text-text">
                          {cam.title}
                        </span>
                        <span className="block truncate text-xs text-subtext1">
                          {[cam.location, cam.state_name]
                            .filter(Boolean)
                            .join(' · ')}
                        </span>
                      </span>
                      <span className="num shrink-0 text-sm text-text">
                        {n(cam.views)}
                        <span className="ml-1 text-xs text-subtext1">
                          views
                        </span>
                      </span>
                      {path ? (
                        <a
                          href={path}
                          target="_blank"
                          rel="noopener noreferrer"
                          aria-label={`Open ${cam.title} in a new tab`}
                          title="Open the camera page"
                          className="flex h-8 w-8 shrink-0 items-center justify-center rounded-md text-subtext1 transition-colors duration-150 hover:bg-accent/10 hover:text-accent"
                        >
                          <ArrowUpRight size={15} />
                        </a>
                      ) : (
                        <span className="w-8 shrink-0" />
                      )}
                    </li>
                  )
                })}
              </ol>
            )}
          </Panel>

          {/* ── Addresses ── */}
          <Panel padding="none">
            <CardHead title="Addresses" />
            <dl className="m-0 divide-y divide-border">
              {(
                [
                  ['nationcam.com', 'The site and customer dashboards'],
                  ['nationcam.com/admin', 'Staff: this console'],
                  ['id.nationcam.com', 'Sign-in, opened by the site'],
                  ['streamer.nationcam.com', 'Camera RTSP/RTMP ingest'],
                ] as const
              ).map(([host, what]) => (
                <div
                  key={host}
                  className="flex flex-wrap items-baseline justify-between gap-x-4 px-4 py-2.5 sm:px-5"
                >
                  <dt className="font-mono text-[13px] text-text">{host}</dt>
                  <dd className="m-0 text-xs text-subtext1">{what}</dd>
                </div>
              ))}
            </dl>
          </Panel>
        </div>
      </div>
    </div>
  )
}

const ring =
  'shadow-[0_0_0_1px_var(--color-border)] transition-shadow duration-150 hover:shadow-[0_0_0_1px_var(--color-border-input)] focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent'

/** One number that matters, as a button to the section behind it. */
function PulseCard({
  label,
  value,
  suffix,
  note,
  pill,
  alert = false,
  loading,
  onClick,
}: {
  label: string
  value: string
  /** Small words after the number ("/ 6", "visitors"). */
  suffix?: string
  note: string
  pill?: ReactNode
  alert?: boolean
  loading: boolean
  onClick: () => void
}) {
  return (
    <button
      type="button"
      onClick={onClick}
      className={`group flex min-w-0 flex-col rounded-xl bg-surface0 p-5 text-left ${ring}`}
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
            <span
              className={`num text-3xl leading-8 font-bold ${alert ? 'text-live' : 'text-text'}`}
            >
              {value}
            </span>
            {suffix && (
              <span className="num text-sm text-subtext1">{suffix}</span>
            )}
          </span>
          <span className="mt-2 flex h-4 w-full items-center justify-between gap-3">
            <span
              className={`truncate text-xs leading-4 ${alert ? 'text-live' : 'text-subtext1'}`}
            >
              {note}
            </span>
            {pill}
          </span>
        </>
      )}
    </button>
  )
}

function CardHead({
  title,
  action,
  onAction,
}: {
  title: string
  action?: string
  onAction?: () => void
}) {
  return (
    <div className="flex h-12 items-center justify-between gap-3 border-b border-border px-4 sm:px-5">
      <h3 className="mb-0 font-display text-base font-semibold text-text">
        {title}
      </h3>
      {action && (
        <button
          type="button"
          onClick={onAction}
          className="inline-flex h-8 items-center gap-1.5 text-[13px] font-semibold text-subtext1 transition-colors duration-150 hover:text-accent-ink"
        >
          {action}
          <ArrowRight size={14} aria-hidden="true" />
        </button>
      )}
    </div>
  )
}

function StreamLine({ stream }: { stream: StreamDetail }) {
  const running = stream.status === 'running'
  const failed = stream.status === 'failed'
  const meta = [
    stream.fps ? `${stream.fps.toFixed(1)} fps` : null,
    stream.bitrateKbit
      ? `${(stream.bitrateKbit / 1000).toFixed(1)} Mbps`
      : null,
    formatUptime(stream.runtimeSeconds),
  ]
    .filter(Boolean)
    .join(' · ')
  return (
    <li
      className={`flex items-center gap-3 border-l-2 px-4 py-2.5 sm:px-5 ${
        running ? 'border-l-transparent' : 'border-l-live bg-live/[0.03]'
      }`}
    >
      <span
        aria-hidden="true"
        className={`h-2 w-2 shrink-0 rounded-full ${
          running ? 'bg-teal' : failed ? 'bg-live' : 'bg-overlay2'
        }`}
      />
      <span className="min-w-0 flex-1">
        <span className="block truncate text-sm font-medium text-text">
          {stream.name}
        </span>
        <span className="block truncate font-mono text-xs text-subtext1">
          {meta}
        </span>
      </span>
      <span
        className={`shrink-0 font-mono text-[11px] uppercase ${
          failed ? 'text-live' : 'text-subtext1'
        }`}
      >
        {stream.status}
      </span>
    </li>
  )
}

function Tool({
  to,
  href,
  icon: Icon,
  title,
  body,
}: {
  icon: LucideIcon
  title: string
  body: string
} & ({ to: string; href?: never } | { href: string; to?: never })) {
  const className = `group flex items-center gap-3 rounded-xl bg-surface0 px-4 py-3 no-underline ${ring}`
  const inner: ReactNode = (
    <>
      <Icon size={18} className="shrink-0 text-subtext1" aria-hidden="true" />
      <span className="min-w-0 flex-1">
        <span className="block text-sm font-semibold text-text">{title}</span>
        <span className="block truncate text-xs text-subtext1">{body}</span>
      </span>
      {href ? (
        <ArrowUpRight
          size={15}
          className="shrink-0 text-subtext0 transition-colors duration-150 group-hover:text-accent"
          aria-label="Opens in a new tab"
        />
      ) : (
        <ArrowRight
          size={15}
          className="shrink-0 text-subtext0 transition-colors duration-150 group-hover:text-accent"
          aria-hidden="true"
        />
      )}
    </>
  )
  return href ? (
    <a
      href={href}
      target="_blank"
      rel="noopener noreferrer"
      className={className}
    >
      {inner}
    </a>
  ) : (
    <Link to={to} className={className}>
      {inner}
    </Link>
  )
}

function RowSkeleton({ rows }: { rows: number }) {
  return (
    <div className="divide-y divide-border">
      {Array.from({ length: rows }, (_, i) => (
        <div key={i} className="flex items-center gap-3 px-4 py-3 sm:px-5">
          <span className="h-4 w-40 animate-pulse rounded bg-surface1" />
          <span className="ml-auto h-4 w-12 animate-pulse rounded bg-surface1" />
        </div>
      ))}
    </div>
  )
}

function Empty({ text }: { text: string }) {
  return <p className="mb-0 px-4 py-6 text-sm text-subtext1 sm:px-5">{text}</p>
}
