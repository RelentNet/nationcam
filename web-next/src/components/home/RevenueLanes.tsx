import { Link } from '@tanstack/react-router'
import { ArrowRight } from 'lucide-react'
import type { ReactNode } from 'react'
import type { PlanId } from '@/lib/constructionPricing'
import {
  WEATHER_STATION_UPFRONT,
  formatUSD,
  getPlan,
  lowestPrices,
} from '@/lib/constructionPricing'
import {
  SPONSOR_EXCLUSIVE_MONTHLY,
  SPONSOR_SHARED_MONTHLY,
} from '@/lib/homeWall'

interface Rate {
  key: PlanId | 'host' | 'sponsor'
  kicker: string
  name: string
  price: ReactNode
  unit: string
  points: Array<string>
  cta: string
  recommended?: boolean
}

const cell =
  'group flex h-full flex-col bg-surface0 px-5 pt-5 pb-4 text-text no-underline transition-colors hover:bg-surface1'

function RateBody({ r }: { r: Rate }) {
  return (
    <>
      <span className="flex min-h-6 items-center justify-between gap-2 font-mono text-[11px] tracking-[0.12em] text-subtext0 uppercase">
        {r.kicker}
        {r.recommended && (
          <span className="bg-accent px-1.5 py-1 leading-none font-bold text-on-accent">
            Recommended
          </span>
        )}
      </span>
      <span className="mt-2 block font-display text-[22px] leading-none font-extrabold tracking-[0.02em] uppercase">
        {r.name}
      </span>
      <span className="num mt-4 block font-display text-[48px] leading-[0.85] font-extrabold whitespace-nowrap">
        {r.price}
      </span>
      <span className="mt-1.5 block font-mono text-[11px] tracking-[0.06em] text-subtext1 uppercase">
        {r.unit}
      </span>
      <ul className="mt-4 mb-0 list-none border-t border-border p-0 pt-3 text-sm leading-snug text-subtext1">
        {r.points.map((p) => (
          <li key={p} className="mt-1.5 first:mt-0">
            {p}
          </li>
        ))}
      </ul>
      <span
        className={`mt-auto flex items-center justify-between gap-2 pt-5 font-display text-[15px] font-bold tracking-[0.1em] uppercase ${
          r.recommended
            ? 'text-accent-ink'
            : 'text-text group-hover:text-accent-ink'
        }`}
      >
        {r.cta}
        <ArrowRight size={16} aria-hidden="true" />
      </span>
    </>
  )
}

/**
 * "Put NationCam to work": a hairline-ruled rate strip with the three private
 * plans, the free public camera and local sponsorship. Every price comes from
 * `constructionPricing` (plans and hardware, which are separate charges) or
 * `homeWall` (sponsorship); the features are ones that exist today.
 */
export default function RevenueLanes() {
  const low = lowestPrices()
  const plans = [
    {
      plan: getPlan('essential'),
      points: [
        'Private Overwatch wall, unlimited team users',
        'A photo every 15 minutes, kept 1 year after the project',
        'Site weather, lightning and NWS alerts',
      ],
    },
    {
      plan: getPlan('pro'),
      recommended: true,
      points: [
        'Everything in Essential',
        'A photo every minute',
        'Photos kept 3 years',
      ],
    },
    {
      plan: getPlan('premium'),
      points: [
        'Everything in Pro, with photos kept permanently',
        `Weather station service included (station ${formatUSD(WEATHER_STATION_UPFRONT)} one-time)`,
        'Edited time-lapse film when the project ends',
      ],
    },
  ]

  const rates: Array<Rate> = [
    ...plans.map(({ plan, points, recommended }) => ({
      key: plan.id,
      kicker: 'Private plan',
      name: plan.name,
      price: formatUSD(plan.monthly),
      unit: 'per camera, per month',
      points,
      cta: 'Price this plan',
      recommended,
    })),
    {
      key: 'host',
      kicker: 'Public camera',
      name: 'Free camera',
      price: formatUSD(0),
      unit: 'we supply the camera',
      points: [
        'For a view worth watching: a marina, a waterfront, a landmark',
        'A public page and stream on NationCam',
      ],
      cta: 'Host a free camera',
    },
    {
      key: 'sponsor',
      kicker: 'Local sponsorship',
      name: 'Sponsor a camera',
      price: (
        <>
          {formatUSD(SPONSOR_SHARED_MONTHLY)}
          <span className="px-[0.05em] text-subtext1">&ndash;</span>
          {formatUSD(SPONSOR_EXCLUSIVE_MONTHLY)}
        </>
      ),
      unit: 'per month, shared or exclusive',
      points: [
        'Your 10-second video plays before the live feed',
        'A tracked link to your site',
      ],
      cta: 'Sponsor a camera',
    },
  ]

  return (
    <section className="measure section-y" aria-labelledby="home-lanes">
      <div className="mb-6 border-t border-border pt-4">
        <p className="mb-2 font-mono text-[11px] tracking-[0.12em] text-subtext0 uppercase">
          Rate card · monthly
        </p>
        <h2
          id="home-lanes"
          className="mb-2 font-display text-[clamp(28px,3.4vw,40px)] leading-none font-extrabold tracking-[0.01em] uppercase"
        >
          Put NationCam to work
        </h2>
        <p className="mb-0 max-w-[60ch] text-lg text-subtext1">
          Three private plans for your own sites, priced per camera, a free
          public camera for a view worth sharing, and local sponsorship on the
          cameras people already watch.
        </p>
      </div>
      <ul className="m-0 grid list-none grid-cols-1 border-t border-l border-border p-0 sm:grid-cols-2 lg:grid-cols-5">
        {rates.map((r) => (
          <li
            key={r.key}
            className={`border-r border-b border-border ${
              r.recommended ? 'shadow-[inset_0_3px_0_var(--color-accent)]' : ''
            }`}
          >
            {r.key === 'host' ? (
              <Link to="/free-camera" className={cell}>
                <RateBody r={r} />
              </Link>
            ) : r.key === 'sponsor' ? (
              <Link
                to="/contact"
                search={{ topic: 'sponsor' }}
                className={cell}
              >
                <RateBody r={r} />
              </Link>
            ) : (
              <Link to="/pricing" search={{ plan: r.key }} className={cell}>
                <RateBody r={r} />
              </Link>
            )}
          </li>
        ))}
      </ul>
      <p className="mt-3 mb-0 text-sm text-subtext1">
        Plans are the software. The camera is separate: bring your own RTSP
        camera for $0, or get an Axis kit that arrives set up, rented from +
        {formatUSD(low.rent)}/mo or bought from {formatUSD(low.buy)}. Recorded
        video is coming soon and is not part of any plan today.
      </p>
    </section>
  )
}
