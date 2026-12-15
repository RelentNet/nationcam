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
} from 'lucide-react'
import type { ReactNode } from 'react'
import type { LucideIcon } from 'lucide-react'
import type { Ad, StreamDetail, Video } from '@/lib/types'
import { resolveAuthConfig } from '@/lib/authConfig'
import { fleetSnapshot, resolveOpsLinks } from '@/lib/adminOps'
import { PanelHeaderStatic } from '@/components/dashboardUi'
import Panel from '@/components/ui/Panel'

/* ════════════════════════════════════════════════
   Ops — the one staff door. A fleet snapshot from
   the console's already-loaded lists, one card per
   staff tool so nobody has to remember a subdomain,
   and which addresses are for people and which are
   plumbing.
   ════════════════════════════════════════════════ */

// Read once: the build's sign-in settings, as UserMenu does (importing
// authClient would pull the OIDC client in just for a URL).
const LINKS = resolveOpsLinks(
  resolveAuthConfig(import.meta.env),
  import.meta.env,
)

export default function OpsPanel({
  videos,
  streams,
  ads,
  loading,
  onShowStreams,
}: {
  videos: Array<Video>
  streams: Array<StreamDetail>
  ads: Array<Ad>
  loading: boolean
  /** Opens the Streams tab, where capture health lives. */
  onShowStreams: () => void
}) {
  const snap = fleetSnapshot(videos, streams, ads, Date.now())

  return (
    <div className="space-y-8">
      <PanelHeaderStatic
        title="Ops"
        subtitle="Fleet at a glance and every staff tool in one place"
      />

      {/* ── Fleet snapshot ── */}
      <section className="space-y-3">
        <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">
          <Stat
            label="Active cameras"
            value={snap.camerasActive}
            note={`${snap.camerasPending} waiting for review`}
            loading={loading}
          />
          <Stat
            label="Paused or off"
            value={snap.camerasDown}
            note={`of ${videos.length} cameras`}
            loading={loading}
            alert={snap.camerasDown > 0}
          />
          <Stat
            label="Streams running"
            value={snap.streamsRunning}
            note={`of ${snap.streamsTotal} on the streaming server`}
            loading={loading}
            alert={snap.streamsRunning < snap.streamsTotal}
          />
          <Stat
            label="Ads running"
            value={snap.adsRunning}
            note={`of ${ads.length} campaigns`}
            loading={loading}
          />
        </div>
        <button
          type="button"
          onClick={onShowStreams}
          className="mono-label inline-flex items-center gap-1.5 rounded-md px-1 py-1 transition-colors duration-150 hover:text-text"
        >
          Capture health is under Streams <ArrowRight size={13} />
        </button>
      </section>

      {/* ── Launchpad ── */}
      <section className="space-y-3">
        <h3 className="mono-label mb-0">Staff tools</h3>
        <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
          <ToolCard
            to="/dashboard/overwatch"
            icon={MonitorPlay}
            title="Overwatch wall"
            body="Every camera you can view, on one wall."
          />
          <ToolCard
            to="/developers"
            icon={BookOpen}
            title="API and AI connector docs"
            body="The v1 API, tokens, webhooks and the MCP connector."
          />
          {LINKS.identityAdmin && (
            <ToolCard
              href={LINKS.identityAdmin}
              icon={ShieldCheck}
              title="Identity and staff groups"
              body="Authentik: users, sign-in, and who is NationCam staff."
            />
          )}
          <ToolCard
            href={LINKS.command}
            icon={Cctv}
            title="Camera fleet command"
            body="Camera hardware, firmware and network status."
          />
          <ToolCard
            href={LINKS.errors}
            icon={Bug}
            title="Error tracking"
            body="GlitchTip: crashes and 500s from the API and the site."
          />
          <ToolCard
            href={LINKS.analytics}
            icon={BarChart3}
            title="Web analytics"
            body="Umami: traffic, referrers, and events across RelentNet sites."
          />
        </div>
      </section>

      {/* ── Addresses ── */}
      <Panel padding="none">
        <div className="grid sm:grid-cols-2">
          <AddressGroup
            title="For people"
            rows={[
              ['nationcam.com', 'The site, customer dashboards'],
              ['nationcam.com/admin', 'Staff: this console'],
            ]}
          />
          <AddressGroup
            title="Plumbing only"
            className="border-t border-border sm:border-t-0 sm:border-l"
            rows={[
              ['id.nationcam.com', 'Sign-in (OIDC), opened by the site'],
              ['streamer.nationcam.com', 'Camera RTSP/RTMP ingest'],
            ]}
          />
        </div>
      </Panel>
    </div>
  )
}

function Stat({
  label,
  value,
  note,
  loading,
  alert = false,
}: {
  label: string
  value: number
  note: string
  loading: boolean
  alert?: boolean
}) {
  return (
    <Panel>
      <div className="mono-label">{label}</div>
      {loading ? (
        <>
          <span className="mt-2 block h-8 w-12 animate-pulse rounded bg-surface1" />
          <span className="mt-1 block h-4 w-24 animate-pulse rounded bg-surface1" />
        </>
      ) : (
        <>
          <p
            className={`mt-2 mb-0 font-display text-3xl leading-8 font-bold ${alert ? 'text-live' : 'text-text'}`}
          >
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

const cardClass =
  'group flex h-full items-start gap-3 rounded-xl bg-surface0 p-5 shadow-[0_0_0_1px_var(--color-border)] transition-shadow duration-150 hover:shadow-[0_0_0_1px_var(--color-border-input)] focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent'

function ToolCard({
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
  const inner: ReactNode = (
    <>
      <Icon size={20} className="mt-0.5 shrink-0 text-subtext1" />
      <span className="min-w-0 flex-1">
        <span className="block font-medium text-text">{title}</span>
        <span className="mt-1 block text-sm text-subtext1">{body}</span>
      </span>
      {href ? (
        <ArrowUpRight
          size={16}
          className="shrink-0 text-subtext0 transition-colors duration-150 group-hover:text-text"
          aria-label="Opens in a new tab"
        />
      ) : (
        <ArrowRight
          size={16}
          className="shrink-0 text-subtext0 transition-colors duration-150 group-hover:text-text"
        />
      )}
    </>
  )
  return href ? (
    <a
      href={href}
      target="_blank"
      rel="noopener noreferrer"
      className={cardClass}
    >
      {inner}
    </a>
  ) : (
    <Link to={to} className={cardClass}>
      {inner}
    </Link>
  )
}

function AddressGroup({
  title,
  rows,
  className = '',
}: {
  title: string
  rows: Array<[string, string]>
  className?: string
}) {
  return (
    <div className={`p-5 ${className}`}>
      <h3 className="mono-label mb-3">{title}</h3>
      <dl className="mb-0 divide-y divide-border">
        {rows.map(([host, what]) => (
          <div key={host} className="py-2 first:pt-0 last:pb-0">
            <dt className="font-mono text-sm text-text">{host}</dt>
            <dd className="mb-0 ml-0 text-sm text-subtext1">{what}</dd>
          </div>
        ))}
      </dl>
    </div>
  )
}
