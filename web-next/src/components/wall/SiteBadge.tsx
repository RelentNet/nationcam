import { AlertTriangle } from 'lucide-react'
import type { SiteBadge as Badge } from '@/lib/siteBadge'
import type { LightningStatus } from '@/lib/types'
import { lightningDotLabel } from '@/lib/siteBadge'

/** The same calm / caution / alert colours as the conditions panel. */
const DOT: Record<LightningStatus, string> = {
  clear: 'bg-slate',
  caution: 'bg-accent',
  alert: 'bg-live',
}

/**
 * The conditions badge beside a location heading on the Overwatch wall
 * (DAN-588): temperature, a lightning dot and an alert count, each only when
 * it is known (`siteBadge` decides). The lightning dot is satellite
 * detection, informational only, and its label says so.
 */
export default function SiteBadge({ badge }: { badge: Badge }) {
  return (
    <span
      className="inline-flex items-center gap-2.5 rounded border border-border bg-surface0 px-2 py-0.5 align-middle font-mono text-[11px] font-normal tracking-normal text-subtext1 normal-case"
      data-testid="site-badge"
    >
      {badge.temp !== null && (
        <span
          title={badge.tempSource ?? undefined}
          className="font-semibold text-text tabular-nums"
        >
          {badge.temp}
        </span>
      )}
      {badge.lightning !== null && (
        <span
          role="img"
          aria-label={lightningDotLabel(badge.lightning)}
          title={`${lightningDotLabel(badge.lightning)}. Informational only — not a certified safety system.`}
          className="inline-flex items-center gap-1"
        >
          <i
            className={`inline-block h-2 w-2 rounded-full ${DOT[badge.lightning]}`}
          />
          <span aria-hidden="true">Lightning</span>
        </span>
      )}
      {badge.alerts !== null && (
        <span
          className="inline-flex items-center gap-1 text-live"
          title="National Weather Service alerts in force"
        >
          <AlertTriangle size={11} aria-hidden="true" />
          {badge.alerts} {badge.alerts === 1 ? 'alert' : 'alerts'}
        </span>
      )}
    </span>
  )
}
