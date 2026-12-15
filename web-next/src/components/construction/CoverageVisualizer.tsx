import { useId } from 'react'
import type { StyleId } from '@/lib/constructionPricing'
import { getStyle } from '@/lib/constructionPricing'
import { kicker } from '@/components/PageHead'

/**
 * What a camera style covers, in words a site manager uses. Reach is a
 * typical figure for the style, not a promise for a given site, and no
 * camera model number belongs here (see constructionPricing.ts).
 */
interface StyleCoverage {
  /** Horizontal field of view, degrees. */
  fov: number
  fovLabel: string
  /** Typical useful reach, feet. */
  reachFt: number
  bestUse: string
  /** Where the zone points, degrees clockwise from east (SVG angles). */
  aim: number
}

const COVERAGE: Record<StyleId, StyleCoverage> = {
  fixed: {
    fov: 90,
    fovLabel: '90° Fixed',
    reachFt: 150,
    bestUse: 'Gate, entry or single face',
    aim: 50,
  },
  panoramic: {
    fov: 180,
    fovLabel: '180° Panoramic',
    reachFt: 200,
    bestUse: 'Full yard or waterfront in one frame',
    aim: 90,
  },
  ptz: {
    fov: 360,
    fovLabel: '360° Pan-Tilt-Zoom',
    reachFt: 350,
    bestUse: 'Large sites, moving between preset views',
    aim: 40,
  },
  ultra: {
    fov: 110,
    fovLabel: '110° Stills Detail',
    reachFt: 200,
    bestUse: 'Archival time-lapse & fine detail',
    aim: 90,
  },
}

export const DEPLOYMENT_BADGES = [
  'Weatherproof outdoor',
  'PoE / solar ready',
  'Zero on-site PC',
] as const

export const DENSITY_SEGMENTS = 5

/** Lit segments of the detail meter for a resolution label ("4 MP", "61 MP"). */
export function densityFor(label: string): number {
  const mp = parseFloat(label)
  if (!(mp > 0)) return 1
  if (mp >= 41) return 5
  if (mp >= 8) return 4
  if (mp >= 4) return 3
  return 2
}

export interface CoverageSpec extends StyleCoverage {
  reachLabel: string
  resolution: string
  density: number
}

/** The spec strip's values for a style and one of its resolution ids. */
export function coverageSpec(
  style: StyleId,
  resolutionId: string,
): CoverageSpec {
  const s = getStyle(style)
  const res =
    s.resolutions.find((r) => r.id === resolutionId) ?? s.resolutions[0]
  const c = COVERAGE[style]
  return {
    ...c,
    reachLabel: `~${c.reachFt}${style === 'ptz' ? '+' : ''} ft`,
    resolution: res.label,
    density: densityFor(res.label),
  }
}

// Drawing: 560 × 300 user units, 0.7 units per foot. The mast stands on the
// shore at the north fence; the scale bar under the drawing uses the same
// ratio, so its widths are fractions of the drawing's width.
const W = 560
const H = 300
const PX_PER_FT = 0.7
const CX = 280
const CY = 64

const pt = (deg: number, r: number) => {
  const a = (deg * Math.PI) / 180
  return `${(CX + r * Math.cos(a)).toFixed(1)} ${(CY + r * Math.sin(a)).toFixed(1)}`
}

/** A pie slice from the mast, `from` to `to` degrees clockwise. */
function sector(from: number, to: number, r: number) {
  const large = to - from > 180 ? 1 : 0
  return `M${CX} ${CY} L${pt(from, r)} A${r} ${r} 0 ${large} 1 ${pt(to, r)} Z`
}

/** Plan labels: 9-unit mono type with 0.08em tracking is ~6.1 units a glyph. */
const LABEL_CHAR = 6.1
const LABELS: Array<{
  text: string
  x: number
  y: number
  anchor?: 'end' | 'middle'
  ultraOnly?: boolean
}> = [
  { text: 'DOCK', x: 184, y: 34 },
  { text: 'WATER', x: 20, y: 34 },
  { text: 'MAST', x: 312, y: 60 },
  { text: 'BUILDING', x: 337, y: 164 },
  { text: 'LAYDOWN YARD', x: 46, y: 276 },
  { text: 'ENTRY GATE', x: 200, y: H - 18, anchor: 'end' },
  { text: 'DETAIL', x: 478, y: 234, ultraOnly: true },
  { text: 'N', x: W - 26, y: 76, anchor: 'middle' },
]

const hair = {
  vectorEffect: 'non-scaling-stroke',
  strokeWidth: 1,
  fill: 'none',
} as const

// Animations live here, not in styles.css, and only run when the visitor
// has not asked for reduced motion. Without them the drawing is complete:
// the sweep line is hidden and the zoom beam rests on its aim.
const css = `
.ncv-sweep,.ncv-ping{opacity:0}
.ncv-zoom{transform:rotate(var(--aim))}
@media (prefers-reduced-motion:no-preference){
.ncv-zone{animation:ncv-in .45s ease-out both}
.ncv-sweep{opacity:1;animation:ncv-sweep 3.6s ease-in-out infinite alternate}
.ncv-zoom{animation:ncv-spin 14s linear infinite}
.ncv-ping{animation:ncv-ping 2.4s ease-out infinite}
}
@keyframes ncv-in{from{opacity:0}to{opacity:1}}
@keyframes ncv-sweep{from{transform:rotate(var(--a0))}to{transform:rotate(var(--a1))}}
@keyframes ncv-spin{from{transform:rotate(var(--aim))}to{transform:rotate(calc(var(--aim) + 360deg))}}
@keyframes ncv-ping{from{opacity:.7;transform:scale(1)}to{opacity:0;transform:scale(4)}}
`

/**
 * Step 03's site blueprint: a top-down sketch of a jobsite with the picked
 * style's coverage drawn from one mast, and a spec strip that follows both
 * the style and the resolution. Fixed aspect ratio and held line heights, so
 * changing a pick moves nothing around it.
 */
export default function CoverageVisualizer({
  style,
  resolution,
}: {
  style: StyleId
  resolution: string
}) {
  const spec = coverageSpec(style, resolution)
  const uid = useId().replace(/[^a-zA-Z0-9]/g, '')
  const id = (n: string) => `ncv${uid}${n}`
  const r = spec.reachFt * PX_PER_FT
  const from = spec.aim - spec.fov / 2
  const to = spec.aim + spec.fov / 2
  const origin = { transformOrigin: `${CX}px ${CY}px` }
  // Ultra's crop box sits inside its zone; the inset shows it enlarged.
  const crop = { x: 288, y: 146, w: 28, h: 18 }

  return (
    <div className="border-x border-b border-border bg-surface0">
      <div className="relative border-b border-border bg-base">
        <svg
          viewBox={`0 0 ${W} ${H}`}
          role="img"
          aria-label={`Top-down site sketch: ${spec.fovLabel} coverage from one mast, reaching about ${spec.reachFt} feet.`}
          className="block h-auto w-full text-text"
        >
          <style>{css}</style>
          <defs>
            <pattern
              id={id('g')}
              width="14"
              height="14"
              patternUnits="userSpaceOnUse"
            >
              <path d="M14 0H0V14" className="stroke-border" {...hair} />
            </pattern>
            <pattern
              id={id('G')}
              width="70"
              height="70"
              patternUnits="userSpaceOnUse"
            >
              <path d="M70 0H0V70" className="stroke-border-strong" {...hair} />
            </pattern>
            <pattern
              id={id('h')}
              width="8"
              height="8"
              patternUnits="userSpaceOnUse"
              patternTransform="rotate(45)"
            >
              <path d="M0 0V8" className="stroke-border-strong" {...hair} />
            </pattern>
            <pattern
              id={id('w')}
              width="24"
              height="8"
              patternUnits="userSpaceOnUse"
            >
              <path
                d="M0 5 Q6 1 12 5 T24 5"
                className="stroke-border-strong"
                {...hair}
              />
            </pattern>
            <clipPath id={id('c')}>
              <rect x="12" y="12" width={W - 24} height={H - 24} />
            </clipPath>
            <marker
              id={id('m')}
              viewBox="0 0 6 6"
              refX="5"
              refY="3"
              markerWidth="5"
              markerHeight="5"
              orient="auto-start-reverse"
            >
              <path d="M0 0L6 3L0 6z" className="fill-accent" />
            </marker>
          </defs>

          {/* Paper: fine grid, then 100-unit major grid. */}
          <rect width={W} height={H} fill={`url(#${id('g')})`} />
          <rect width={W} height={H} fill={`url(#${id('G')})`} />

          {/* Water to the north, a dock reaching into it. */}
          <rect
            x="12"
            y="12"
            width={W - 24}
            height="36"
            fill={`url(#${id('w')})`}
          />
          <rect
            x="150"
            y="16"
            width="26"
            height="32"
            className="fill-surface1 stroke-text"
            {...hair}
          />

          {/* Site fence, open at the south gate. */}
          <path
            d={`M12 48H${W - 12}V${H - 12}H272M228 ${H - 12}H12V48`}
            className="stroke-subtext1"
            strokeDasharray="6 4"
            {...hair}
          />
          <path
            d={`M228 ${H - 12}L240 ${H - 30}M272 ${H - 12}L260 ${H - 30}`}
            className="stroke-text"
            {...hair}
          />
          <path
            d={`M240 ${H - 30}A22 22 0 0 0 228 ${H - 12}M260 ${H - 30}A22 22 0 0 1 272 ${H - 12}`}
            className="stroke-subtext0"
            strokeDasharray="2 2"
            {...hair}
          />

          {/* Haul road from the gate to the building. */}
          <path
            d={`M250 ${H - 12}V190H330`}
            className="stroke-subtext0"
            strokeDasharray="10 6"
            {...hair}
          />

          {/* Laydown yard: hatched, with stacked material. */}
          <rect
            x="40"
            y="150"
            width="130"
            height="110"
            fill={`url(#${id('h')})`}
          />
          <rect
            x="40"
            y="150"
            width="130"
            height="110"
            className="stroke-subtext1"
            {...hair}
          />
          {[
            [56, 170, 34, 14],
            [56, 192, 34, 14],
            [108, 170, 46, 22],
            [108, 214, 46, 30],
          ].map(([x, y, w, h]) => (
            <rect
              key={`${x}-${y}`}
              x={x}
              y={y}
              width={w}
              height={h}
              className="fill-surface1 stroke-text"
              {...hair}
            />
          ))}

          {/* Building footprint with its column grid. */}
          <rect
            x="330"
            y="150"
            width="140"
            height="80"
            className="fill-surface1 stroke-text"
            {...hair}
            strokeWidth={1.5}
          />
          <path
            d="M365 150V230M400 150V230M435 150V230M330 190H470"
            className="stroke-border-strong"
            strokeDasharray="3 3"
            {...hair}
          />

          {/* Coverage, redrawn (and faded in) when the style changes. */}
          <g key={style} className="ncv-zone" clipPath={`url(#${id('c')})`}>
            {style === 'ptz' ? (
              <>
                <circle
                  cx={CX}
                  cy={CY}
                  r={r}
                  className="fill-accent/10 stroke-accent"
                  strokeDasharray="6 4"
                  {...hair}
                />
                <g
                  className="ncv-zoom"
                  style={{ ...origin, ['--aim' as string]: `${spec.aim}deg` }}
                >
                  <path
                    d={sector(-6, 6, r)}
                    className="fill-accent/30 stroke-accent"
                    {...hair}
                  />
                </g>
                <path
                  d={`M${pt(200, 24)}A24 24 0 0 1 ${pt(340, 24)}M${pt(20, 24)}A24 24 0 0 1 ${pt(160, 24)}`}
                  className="stroke-accent"
                  strokeWidth={1.5}
                  fill="none"
                  vectorEffect="non-scaling-stroke"
                  markerStart={`url(#${id('m')})`}
                  markerEnd={`url(#${id('m')})`}
                />
              </>
            ) : (
              <>
                <path
                  d={sector(from, to, r)}
                  className="fill-accent/15 stroke-accent"
                  strokeWidth={1.5}
                  vectorEffect="non-scaling-stroke"
                />
                <path
                  d={`M${pt(from, r * 0.5)}A${r * 0.5} ${r * 0.5} 0 ${to - from > 180 ? 1 : 0} 1 ${pt(to, r * 0.5)}`}
                  className="stroke-accent/60"
                  strokeDasharray="2 3"
                  {...hair}
                />
                <g
                  className="ncv-sweep"
                  style={{
                    ...origin,
                    ['--a0' as string]: `${from}deg`,
                    ['--a1' as string]: `${to}deg`,
                  }}
                >
                  <path
                    d={`M${CX} ${CY}H${CX + r}`}
                    className="stroke-accent"
                    strokeWidth={1.5}
                    vectorEffect="non-scaling-stroke"
                  />
                </g>
              </>
            )}
            {style === 'ultra' && (
              <>
                <rect
                  x={crop.x}
                  y={crop.y}
                  width={crop.w}
                  height={crop.h}
                  className="stroke-text"
                  {...hair}
                  strokeWidth={1.5}
                />
                <path
                  d={`M${crop.x + crop.w} ${crop.y + crop.h}L478 240`}
                  className="stroke-text"
                  strokeDasharray="3 2"
                  {...hair}
                />
                {/* Enlarged crop: a finer grid is more detail. */}
                <rect
                  x="478"
                  y="240"
                  width="64"
                  height="44"
                  className="fill-surface0 stroke-text"
                  {...hair}
                  strokeWidth={1.5}
                />
                <path
                  d="M482 248H538M482 256H538M482 264H538M482 272H538M482 280H538M486 244V280M494 244V280M502 244V280M510 244V280M518 244V280M526 244V280M534 244V280"
                  className="stroke-accent/50"
                  {...hair}
                />
                <path
                  d="M510 252V276M498 262H522"
                  className="stroke-accent"
                  {...hair}
                />
              </>
            )}
          </g>

          {/* The mast: a square beacon with a ping. */}
          <rect
            x={CX - 5}
            y={CY - 5}
            width="10"
            height="10"
            className="ncv-ping fill-none stroke-accent"
            style={origin}
            strokeWidth={1}
            vectorEffect="non-scaling-stroke"
          />
          <rect
            x={CX - 4}
            y={CY - 4}
            width="8"
            height="8"
            className="fill-accent stroke-base"
            strokeWidth={1.5}
            vectorEffect="non-scaling-stroke"
          />

          {/* Labels: too small to read on a phone, so drawn from sm up.
              Each sits on an opaque backing so a coverage zone passing
              behind never lowers its contrast. */}
          <g
            className="font-mono max-sm:hidden"
            fontSize="9"
            letterSpacing="0.08em"
          >
            {LABELS.filter((l) => !l.ultraOnly || style === 'ultra').map(
              (l) => {
                const w = l.text.length * LABEL_CHAR + 4
                const left =
                  l.anchor === 'end'
                    ? l.x - w + 2
                    : l.anchor === 'middle'
                      ? l.x - w / 2
                      : l.x - 2
                return (
                  <g key={l.text}>
                    <rect
                      x={left}
                      y={l.y - 8}
                      width={w}
                      height="11"
                      className="fill-base"
                    />
                    <text
                      x={l.x}
                      y={l.y}
                      textAnchor={l.anchor}
                      className={l.text === 'N' ? 'fill-text' : 'fill-subtext1'}
                    >
                      {l.text}
                    </text>
                  </g>
                )
              },
            )}
          </g>
          <path
            d={`M${W - 26} 80L${W - 31} 94L${W - 26} 90L${W - 21} 94Z`}
            className="fill-text max-sm:hidden"
          />
        </svg>
      </div>

      {/* Scale bar in page type, so it stays readable on a phone. It spans
          the drawing's width, so its offset and length are fractions of it:
          it starts on the fence line (12 of 560) and 250 ft is 175 of 560. */}
      <div className="relative h-11 border-b border-border">
        <div
          aria-hidden="true"
          className="absolute top-2.5 left-[2.14%] w-[31.25%]"
        >
          <div className="relative h-3.5">
            <span className="absolute left-0 font-mono text-[11px] leading-none text-subtext1">
              0
            </span>
            <span className="absolute left-2/5 -translate-x-1/2 font-mono max-[359px]:hidden text-[11px] leading-none whitespace-nowrap text-subtext1">
              100 ft
            </span>
            <span className="absolute right-0 font-mono text-[11px] leading-none whitespace-nowrap text-subtext1">
              250 ft
            </span>
          </div>
          <div className="flex h-1.5 shadow-[inset_0_0_0_1px_var(--color-text)]">
            <span className="w-2/5 bg-text" />
          </div>
        </div>
        <span className="sr-only">Scale: 0 to 250 feet.</span>
        <span className={`absolute top-1/2 right-4 -translate-y-1/2 ${kicker}`}>
          Site plan · typical
        </span>
      </div>

      <dl className="m-0 grid grid-cols-1 gap-px bg-border sm:grid-cols-3">
        <div className="min-w-0 bg-surface0 px-4 py-3">
          <dt className={kicker}>Field of view</dt>
          <dd className="m-0 mt-1.5 text-[15px] leading-snug font-semibold text-text">
            {spec.fovLabel}
          </dd>
        </div>
        <div className="min-w-0 bg-surface0 px-4 py-3">
          <dt className={kicker}>Effective coverage</dt>
          <dd className="m-0 mt-1.5 min-h-[2lh] text-[15px] sm:min-h-[3lh] leading-snug text-text">
            <span className="font-mono font-semibold tabular-nums">
              {spec.reachLabel}
            </span>{' '}
            <span className="text-subtext1">· {spec.bestUse}</span>
          </dd>
        </div>
        <div className="min-w-0 bg-surface0 px-4 py-3">
          <dt className={kicker}>Detail density</dt>
          <dd className="m-0 mt-1.5">
            <div
              role="meter"
              aria-valuemin={0}
              aria-valuemax={DENSITY_SEGMENTS}
              aria-valuenow={spec.density}
              aria-valuetext={`${spec.resolution}: ${spec.density} of ${DENSITY_SEGMENTS}`}
              aria-label="Detail density"
              className="flex gap-1"
            >
              {Array.from({ length: DENSITY_SEGMENTS }, (_, i) => (
                <span
                  key={i}
                  className={`h-2 flex-1 transition-colors ${
                    i < spec.density
                      ? 'bg-accent forced-colors:bg-[Highlight]'
                      : 'bg-surface1 shadow-[inset_0_0_0_1px_var(--color-border-strong)] forced-colors:border forced-colors:border-[CanvasText] forced-colors:bg-[Canvas]'
                  }`}
                />
              ))}
            </div>
            <span className="mt-1.5 block truncate font-mono text-xs text-subtext1 tabular-nums">
              {spec.resolution} · {spec.density}/{DENSITY_SEGMENTS}
            </span>
          </dd>
        </div>
      </dl>
      <ul className="m-0 flex list-none flex-wrap gap-2 border-t border-border px-4 py-3">
        {DEPLOYMENT_BADGES.map((b) => (
          <li
            key={b}
            className="rounded-[2px] border border-border-strong px-1.5 py-0.5 font-mono text-[11px] font-medium tracking-[0.06em] text-subtext1 uppercase"
          >
            {b}
          </li>
        ))}
      </ul>
    </div>
  )
}
