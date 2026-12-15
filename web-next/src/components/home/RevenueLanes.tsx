import { Link } from '@tanstack/react-router'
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
import { buttonClasses } from '@/components/Button'

/**
 * "Put NationCam to work": the three private plans and the public-camera
 * lane, side by side. Every price comes from `constructionPricing` (plans and
 * hardware, which are separate charges) or `homeWall` (sponsorship); the
 * features are ones that exist today.
 */
export default function RevenueLanes() {
  const low = lowestPrices()
  // Each lane lists what that plan adds; nothing every plan has is shown as
  // one plan's feature.
  const lanes = [
    {
      plan: getPlan('essential'),
      forWho: 'The private wall and a photo record of the job.',
      points: [
        'Private Overwatch wall, unlimited team users',
        'A photo every 15 minutes, kept 1 year after the project',
        'Site weather, lightning and NWS alerts',
      ],
    },
    {
      plan: getPlan('pro'),
      recommended: true,
      forWho: 'For sites that need the full record.',
      points: [
        'Everything in Essential',
        'A photo every minute',
        'Photos kept 3 years',
      ],
    },
    {
      plan: getPlan('premium'),
      forWho: 'For flagship projects.',
      points: [
        'Everything in Pro, with photos kept permanently',
        `Weather station service included (station ${formatUSD(WEATHER_STATION_UPFRONT)} one-time)`,
        'Edited time-lapse film when the project ends',
      ],
    },
  ]

  return (
    <section className="measure pt-14 sm:pt-16" aria-labelledby="home-lanes">
      <h2 id="home-lanes" className="mb-2">
        Put NationCam to work
      </h2>
      <p className="mb-8 max-w-[60ch] text-lg text-subtext1">
        Three private plans for your own sites, priced per camera, and one way
        to reach the people watching a public camera.
      </p>
      <div className="lanes">
        {lanes.map(({ plan, recommended, forWho, points }) => (
          <article key={plan.id} className="lane">
            <div>
              <h3 className="mb-0 text-[22px] leading-tight">{plan.name}</h3>
              {recommended && (
                <span className="mt-2 inline-block rounded-sm border border-accent/35 bg-accent/15 px-2 text-sm leading-6 font-semibold text-accent-hover">
                  Recommended
                </span>
              )}
            </div>
            <p>
              <span className="num block text-[44px] leading-none font-medium text-text">
                {formatUSD(plan.monthly)}
              </span>
              <span className="mt-1 block text-sm text-subtext1">
                per camera, per month
              </span>
            </p>
            <p className="text-subtext1">{forWho}</p>
            {points.map((point) => (
              <p key={point} className="text-text">
                {point}
              </p>
            ))}
            <div>
              <Link
                to="/construction"
                search={{ plan: plan.id }}
                className={buttonClasses({
                  variant: recommended ? 'primary' : 'secondary',
                  size: 'lg',
                  block: true,
                })}
              >
                Price this plan
              </Link>
            </div>
          </article>
        ))}

        <article className="lane alt">
          <div>
            <h3 className="mb-0 text-[22px] leading-tight">
              Sponsor or host a public camera
            </h3>
          </div>
          <p>
            <span className="num block text-[44px] leading-none font-medium text-text">
              {formatUSD(SPONSOR_SHARED_MONTHLY)}
            </span>
            <span className="mt-1 block text-sm text-subtext1">
              per month shared, or {formatUSD(SPONSOR_EXCLUSIVE_MONTHLY)}{' '}
              exclusive
            </span>
          </p>
          <p className="text-subtext1">
            For local businesses near a camera people already watch.
          </p>
          <p className="text-text">
            Your 10-second video plays before the live feed
          </p>
          <p className="text-text">A tracked link to your site</p>
          <p className="text-text">
            Have the view instead? Hosting a camera is free
          </p>
          <div className="grid gap-2">
            <Link
              to="/contact"
              search={{ topic: 'sponsor' }}
              className={buttonClasses({
                variant: 'secondary',
                size: 'lg',
                block: true,
              })}
            >
              Sponsor a camera
            </Link>
            <Link
              to="/free-camera"
              className={buttonClasses({
                variant: 'ghost',
                size: 'lg',
                block: true,
              })}
            >
              Host a free camera
            </Link>
          </div>
        </article>
      </div>
      <p className="mt-3 mb-0 text-sm text-subtext1">
        Plans are the software. The camera is separate: bring your own RTSP
        camera for $0, or get an Axis kit that arrives set up, rented from +
        {formatUSD(low.rent)}/mo or bought from {formatUSD(low.buy)}. Recorded
        video is coming soon and is not part of any plan today.
      </p>
    </section>
  )
}
