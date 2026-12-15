import type { LightningStrike } from '@/lib/types'
import {
  PLOT_MILES,
  RING_MILES,
  clockAt,
  compassPoint,
  strikeOpacity,
  strikePoint,
  strikeRing,
} from '@/lib/siteHistory'

/**
 * The lightning "map" of the site page (DAN-577): a range plot, not a map.
 * The site is the centre, north is up, the two rings are the 10 and 30 mile
 * distances the lightning status is worked out on, and each dot is one
 * strike of the last hour, fading with age. Drawn from the strikes list
 * alone: no map tiles and no request to anyone else.
 */
export default function StrikeRangePlot({
  strikes,
  timeZone,
  now,
}: {
  strikes: Array<LightningStrike>
  timeZone: string
  now: Date
}) {
  const size = 240
  const pad = 22
  const radius = size / 2 - pad
  const c = size / 2
  const plotted = strikes
    .map((s) => ({ s, p: strikePoint(s, radius) }))
    .filter((x) => x.p !== null)
  const within10 = strikes.filter((s) => strikeRing(s.distance_mi) === 10)
  const nearest = strikes.reduce<LightningStrike | null>(
    (best, s) => (best === null || s.distance_mi < best.distance_mi ? s : best),
    null,
  )

  return (
    <figure className="m-0 flex flex-col items-center gap-3 sm:flex-row sm:items-start sm:gap-6">
      <svg
        viewBox={`0 0 ${size} ${size}`}
        width={size}
        height={size}
        role="img"
        aria-label={`Lightning strikes within ${PLOT_MILES} miles in the last hour: ${strikes.length}`}
        className="h-auto max-w-full shrink-0"
        data-testid="strike-plot"
      >
        {RING_MILES.map((mi) => {
          const r = (mi / PLOT_MILES) * radius
          return (
            <g key={mi}>
              <circle
                cx={c}
                cy={c}
                r={r}
                fill={mi === 10 ? 'var(--color-live-glow)' : 'none'}
                stroke={mi === 10 ? 'var(--color-live)' : 'var(--color-accent)'}
                strokeOpacity={0.6}
                strokeDasharray={mi === 10 ? undefined : '4 3'}
              />
              <text
                x={c + r * Math.SQRT1_2 + 3}
                y={c - r * Math.SQRT1_2 - 3}
                fontSize="9"
                fill="var(--color-label)"
                fontFamily="var(--font-mono)"
              >
                {mi} mi
              </text>
            </g>
          )
        })}
        {(['N', 'E', 'S', 'W'] as const).map((p, i) => {
          const a = (i * Math.PI) / 2
          return (
            <text
              key={p}
              x={c + (radius + 11) * Math.sin(a)}
              y={c - (radius + 11) * Math.cos(a) + 3}
              textAnchor="middle"
              fontSize="9"
              fill="var(--color-label)"
              fontFamily="var(--font-mono)"
            >
              {p}
            </text>
          )
        })}
        <line x1={c - 4} y1={c} x2={c + 4} y2={c} stroke="var(--color-text)" />
        <line x1={c} y1={c - 4} x2={c} y2={c + 4} stroke="var(--color-text)" />
        {plotted.map(({ s, p }, i) => (
          <circle
            key={`${s.at}-${i}`}
            cx={c + p!.x}
            cy={c + p!.y}
            r={3}
            fill={
              strikeRing(s.distance_mi) === 10
                ? 'var(--color-live)'
                : 'var(--color-accent)'
            }
            fillOpacity={strikeOpacity(s.at, now)}
          >
            <title>
              {`${s.distance_mi.toFixed(1)} mi ${compassPoint(s.bearing_deg)}, ${clockAt(s.at, timeZone)}`}
            </title>
          </circle>
        ))}
      </svg>
      <figcaption className="min-w-0 space-y-1.5 font-mono text-xs text-label tabular-nums">
        <p className="mb-0 font-sans text-sm font-semibold text-text">
          {strikes.length === 0
            ? `No strikes within ${PLOT_MILES} miles in the last hour`
            : `${strikes.length} strike${strikes.length === 1 ? '' : 's'} within ${PLOT_MILES} miles in the last hour`}
        </p>
        {strikes.length > 0 && (
          <p className="mb-0 text-xs">
            {within10.length} within 10 miles
            {nearest &&
              ` · nearest ${nearest.distance_mi.toFixed(1)} mi ${compassPoint(nearest.bearing_deg)} at ${clockAt(nearest.at, timeZone)}`}
          </p>
        )}
        <p className="mb-0 text-xs">
          The site is the centre, north is up. Newer strikes are drawn stronger.
        </p>
        <p className="mb-0 text-[11px] leading-normal">
          Satellite-detected (NOAA GOES). Informational only — not a certified
          safety system.
        </p>
      </figcaption>
    </figure>
  )
}
