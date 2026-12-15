import { useState } from 'react'
import { Link } from '@tanstack/react-router'
import { ArrowDown, ArrowRight } from 'lucide-react'
import { formatUSD, lowestPrices } from '@/lib/constructionPricing'
import { buttonClasses } from '@/components/Button'
import { caps, kicker, sharp } from '@/components/PageHead'

/**
 * The four live public cameras shown in the proof multiviewer, by camera id:
 * their current stills come from the same public poster route the home wall
 * uses. Every one was checked serving a clear still (Bellagio, id 20, was
 * dropped: Nevada DOT serves it black or 403 half the time).
 *
 * ponytail: a fixed list. A camera that is retired shows as an empty dark
 * tile with its callsign. Read them from the catalogue in the route loader if
 * the line-up starts to change.
 */
const PROOF_CAMERAS = [
  {
    id: 59,
    name: 'Clinton Mississippi River Bridge',
    place: 'Clinton, Iowa',
  },
  { id: 14, name: 'Bay Bridge East Span', place: 'San Francisco, California' },
  { id: 42, name: 'Downtown Duluth', place: 'Duluth, Minnesota' },
  { id: 9, name: 'Venice 3', place: 'Venice Marina, Louisiana' },
]

/**
 * The top of the pricing page: what it is and the two things to do
 * (price a site, or look at a live camera), beside a broadcast multiviewer
 * made of real live stills.
 */
export default function ConstructionHero() {
  const low = lowestPrices()
  // Stills that failed to load: their tile drops the live dot, so an empty
  // tile never claims to be live.
  const [failedIds, setFailedIds] = useState<ReadonlySet<number>>(
    () => new Set(),
  )
  const live = PROOF_CAMERAS.length - failedIds.size
  return (
    <section
      aria-labelledby="construction-heading"
      className="measure pt-10 sm:pt-14"
    >
      <div className="grid grid-cols-1 border-y border-border lg:grid-cols-[minmax(0,5fr)_minmax(0,6fr)] lg:divide-x lg:divide-border">
        <div className="flex min-w-0 flex-col py-8 lg:py-10 lg:pr-10">
          <p className={`mb-5 ${kicker}`}>
            Private Overwatch · rate card &amp; hardware ledger
          </p>
          <h1
            id="construction-heading"
            className={`mb-6 max-w-[13ch] text-[clamp(38px,4.8vw,66px)] leading-[0.95] ${caps}`}
          >
            See every site from one wall.
          </h1>
          <p className="mb-8 max-w-[52ch] text-lg text-pretty text-subtext1">
            Live view, time-lapse and site weather for construction sites,
            marinas, yards and commercial properties, private to your team. Use
            an RTSP camera you already have, or we ship an Axis kit that arrives
            set up, with no PC to run on site.
          </p>
          <div className="mb-8 flex flex-wrap gap-3">
            <a
              href="#configure"
              className={buttonClasses({
                variant: 'primary',
                size: 'lg',
                className: `max-sm:w-full ${sharp}`,
              })}
            >
              Price your site
              <ArrowDown size={16} aria-hidden="true" />
            </a>
            <Link
              to="/locations/$slug/$sublocationSlug"
              params={{ slug: 'louisiana', sublocationSlug: 'venice-marina' }}
              className={buttonClasses({
                variant: 'secondary',
                size: 'lg',
                className: `max-sm:w-full ${sharp}`,
              })}
            >
              See a live camera
              <ArrowRight size={16} aria-hidden="true" />
            </Link>
          </div>
          {/* The three "from" prices as a rate strip, not a sentence. */}
          <dl className="mt-auto grid grid-cols-3 divide-x divide-border border-t border-border">
            {[
              ['Plans from', `${formatUSD(low.plan)}`, '/ cam / mo'],
              ['Rent Axis kit', `from +${formatUSD(low.rent)}`, '/ cam / mo'],
              ['Buy Axis kit', `from ${formatUSD(low.buy)}`, 'once'],
            ].map(([label, value, unit]) => (
              <div key={label} className="min-w-0 py-4 pl-4 first:pl-0">
                <dt className={kicker}>{label}</dt>
                <dd className="m-0 mt-2.5 flex flex-wrap items-baseline gap-x-1.5">
                  <span className="num text-[28px] leading-none font-semibold text-text">
                    {value}
                  </span>
                  <span className="font-mono text-[11px] text-subtext1">
                    {unit}
                  </span>
                </dd>
              </div>
            ))}
          </dl>
        </div>

        <figure className="m-0 min-w-0 border-t border-border py-8 lg:border-t-0 lg:py-10 lg:pl-10">
          <div className="border border-border-strong bg-crust">
            {/* A real broadcast status header, not a browser window. */}
            <div className="flex h-9 items-center justify-between gap-3 border-b border-border-strong bg-[#0b0d10] px-3 font-mono text-[11px] leading-none tracking-[0.12em] text-[#c9cfd6] uppercase">
              <span className="flex min-w-0 items-center gap-2.5">
                {live > 0 && (
                  <span className="wall-live-dot" aria-hidden="true" />
                )}
                <span className="truncate">
                  Overwatch · {PROOF_CAMERAS.length} sources · {live} live
                </span>
              </span>
              <span className="shrink-0 text-[#8b929e] max-sm:hidden">
                PGM · Multiview
              </span>
            </div>
            <ul className="m-0 grid list-none grid-cols-2 gap-px bg-border-strong p-0">
              {PROOF_CAMERAS.map((cam, i) => (
                <li
                  key={cam.id}
                  className="relative aspect-video overflow-hidden bg-[#0b0d10]"
                >
                  {/* Decorative: the label below names the camera. An empty
                      alt also means a still that fails to load draws nothing,
                      and the dark tile with its callsign is what is left. */}
                  <img
                    src={`/api/hls/${cam.id}/poster.jpg`}
                    alt=""
                    width={640}
                    height={360}
                    loading="eager"
                    decoding="async"
                    hidden={failedIds.has(cam.id)}
                    // A still that failed before hydration fired its error
                    // with no listener attached: catch it on mount.
                    ref={(el) => {
                      if (
                        el?.complete &&
                        el.naturalWidth === 0 &&
                        !failedIds.has(cam.id)
                      )
                        setFailedIds((prev) => new Set(prev).add(cam.id))
                    }}
                    onError={() =>
                      setFailedIds((prev) => new Set(prev).add(cam.id))
                    }
                    className="absolute inset-0 h-full w-full object-cover"
                  />
                  <span
                    aria-hidden="true"
                    className="absolute inset-0 bg-linear-to-t from-[rgba(7,8,11,0.88)] via-transparent via-45% to-[rgba(7,8,11,0.45)]"
                  />
                  {/* Callsign top-left; the still's own watermark keeps the
                      bottom-right corner, so nothing is drawn there. */}
                  <span className="absolute top-2 left-2 flex items-center gap-1.5 bg-[rgba(9,10,12,0.82)] px-1.5 py-1 font-mono text-[10px] leading-none tracking-[0.1em] text-[#f3f2ec] uppercase">
                    {!failedIds.has(cam.id) && (
                      <span className="wall-live-dot" aria-hidden="true" />
                    )}
                    <span className="font-semibold text-[#ff7a30]">
                      CH {String(i + 1).padStart(2, '0')}
                    </span>
                    {i === 0 && <span className="max-sm:hidden">· PGM</span>}
                  </span>
                  {/* Solid backing: white text stays legible over snow or
                      sky, whatever the still shows. */}
                  <span className="absolute bottom-2 left-2 max-w-[62%] bg-black/80 px-1.5 py-1 text-[#f4f5f7]">
                    <span className="block truncate text-[13px] leading-tight font-semibold uppercase">
                      {cam.name}
                    </span>
                    <span className="mt-0.5 block truncate font-mono text-[10px] leading-tight tracking-[0.06em] text-[#c3c9d4] uppercase max-sm:hidden">
                      {cam.place}
                    </span>
                  </span>
                  {i === 0 && (
                    <span
                      aria-hidden="true"
                      className="pointer-events-none absolute inset-0 shadow-[inset_0_0_0_2px_var(--color-live)]"
                    />
                  )}
                </li>
              ))}
            </ul>
          </div>
          <figcaption className="mt-4 text-sm leading-snug text-subtext1">
            Overwatch: all your sites on one private wall, unlimited users,
            weather logged automatically. Shown here with current stills from
            four of NationCam’s public cameras.
          </figcaption>
        </figure>
      </div>
    </section>
  )
}
