import { Link } from '@tanstack/react-router'
import { ArrowDown, ArrowRight } from 'lucide-react'
import { formatUSD, lowestPrices } from '@/lib/constructionPricing'
import { buttonClasses } from '@/components/Button'

/**
 * The four live public cameras shown in the proof card, by camera id: their
 * current stills come from the same public poster route the home wall uses.
 *
 * ponytail: a fixed list. A camera that is retired shows as an empty dark
 * tile with its name. Read them from the catalogue in the route loader if the
 * line-up starts to change.
 */
const PROOF_CAMERAS = [
  { id: 20, name: 'Las Vegas Blvd at Bellagio', place: 'Las Vegas, Nevada' },
  { id: 14, name: 'Bay Bridge East Span', place: 'San Francisco, California' },
  { id: 7, name: 'Venice 2', place: 'Venice Marina, Louisiana' },
  { id: 9, name: 'Venice 3', place: 'Venice Marina, Louisiana' },
]

/**
 * The top of the pricing page: what it is and the two things to do
 * (price a site, or look at a live camera), beside a picture of the product
 * made of real live stills.
 */
export default function ConstructionHero() {
  const low = lowestPrices()
  return (
    <section
      aria-labelledby="construction-heading"
      className="measure grid grid-cols-1 items-center gap-x-14 gap-y-10 pt-10 sm:pt-14 lg:grid-cols-[minmax(0,5fr)_minmax(0,6fr)]"
    >
      <div className="min-w-0">
        <h1
          id="construction-heading"
          className="mb-5 max-w-[14ch] text-[clamp(36px,4.4vw,60px)] leading-[1.05]"
        >
          See every site from one wall.
        </h1>
        <p className="mb-8 max-w-[52ch] text-lg text-pretty text-subtext1">
          Live view, time-lapse and site weather for construction sites,
          marinas, yards and commercial properties, private to your team. Use an
          RTSP camera you already have, or we ship an Axis kit that arrives set
          up, with no PC to run on site.
        </p>
        <div className="flex flex-wrap gap-3">
          <a
            href="#configure"
            className={buttonClasses({
              variant: 'primary',
              size: 'lg',
              className: 'max-sm:w-full',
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
              className: 'max-sm:w-full',
            })}
          >
            See a live camera
            <ArrowRight size={16} aria-hidden="true" />
          </Link>
        </div>
        <p className="mt-5 mb-0 text-sm text-subtext1">
          Plans from {formatUSD(low.plan)} per camera a month. Axis kits rented
          from +{formatUSD(low.rent)}/mo or bought from {formatUSD(low.buy)}.
        </p>
      </div>

      <figure className="m-0 min-w-0">
        <div className="overflow-hidden rounded-xl border border-border-strong bg-surface0 shadow-[0_32px_64px_-32px_rgba(0,0,0,0.7)]">
          <div className="flex h-10 items-center gap-3 border-b border-border bg-surface1 px-4">
            <span className="flex gap-1.5" aria-hidden="true">
              <span className="h-2.5 w-2.5 rounded-full bg-overlay1" />
              <span className="h-2.5 w-2.5 rounded-full bg-overlay1" />
              <span className="h-2.5 w-2.5 rounded-full bg-overlay1" />
            </span>
            <span className="mx-auto truncate rounded-sm bg-base px-3 py-1 font-mono text-xs leading-none text-subtext1">
              overwatch.nationcam.com
            </span>
            {/* Balances the dots so the address sits in the middle. */}
            <span className="w-[42px]" aria-hidden="true" />
          </div>
          <ul className="m-0 grid list-none grid-cols-2 gap-1 bg-crust p-1">
            {PROOF_CAMERAS.map((cam) => (
              <li
                key={cam.id}
                className="relative aspect-video overflow-hidden rounded-sm bg-surface1"
              >
                {/* Decorative: the label below names the camera. An empty alt
                    also means a still that fails to load draws nothing, and
                    the dark tile with its label is what is left. */}
                <img
                  src={`/api/hls/${cam.id}/poster.jpg`}
                  alt=""
                  width={640}
                  height={360}
                  loading="eager"
                  decoding="async"
                  onError={(e) => {
                    e.currentTarget.hidden = true
                  }}
                  className="absolute inset-0 h-full w-full object-cover"
                />
                <span
                  aria-hidden="true"
                  className="absolute inset-0 bg-linear-to-t from-[rgba(7,8,11,0.9)] to-transparent to-55%"
                />
                <span className="absolute right-3 bottom-2 left-3 text-[#f4f5f7]">
                  <span className="flex items-center gap-2 text-sm leading-tight font-semibold">
                    <span className="wall-live-dot" aria-hidden="true" />
                    <span className="truncate">{cam.name}</span>
                  </span>
                  <span className="mt-0.5 block truncate pl-4 text-xs leading-tight text-[#c3c9d4] max-sm:hidden">
                    {cam.place}
                  </span>
                </span>
              </li>
            ))}
          </ul>
        </div>
        <figcaption className="mt-4 text-sm leading-snug text-subtext1">
          Overwatch: all your sites on one private wall, unlimited users,
          weather logged automatically. Shown here with current stills from four
          of NationCam’s public cameras.
        </figcaption>
      </figure>
    </section>
  )
}
