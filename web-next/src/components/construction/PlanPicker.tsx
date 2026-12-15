import { ArrowRight, Minus, Plus } from 'lucide-react'
import type {
  Acquisition,
  PlanId,
  QuoteConfig,
} from '@/lib/constructionPricing'
import {
  MAX_CAMERAS,
  MIN_CAMERAS,
  WEATHER_STATION_UPFRONT,
  clampCameras,
  estimateMonthly,
  estimateUpfront,
  formatUSD,
  getInternet,
  getPlan,
  getResolution,
  lowestPrices,
  plans,
  weatherStationMonthly,
} from '@/lib/constructionPricing'
import { buttonClasses } from '@/components/Button'

export interface PickerProps {
  config: QuoteConfig
  set: (patch: Partial<QuoteConfig>) => void
}

/** The plan we point a new customer at. A recommendation, not a sales claim. */
const RECOMMENDED: PlanId = 'pro'

/**
 * What other construction-camera services publish, per camera per month.
 * Source: docs/overwatch-vs-earthcam.md, section 3 (their public pricing
 * pages, read 3 December 2026). Nothing here is estimated: a vendor with no
 * published price says so.
 */
const PUBLISHED = [
  { name: 'TrueLook', price: '$129–$599', note: 'Hardware separate' },
  { name: 'Evercam', price: '$395–$595', note: 'Published calculator' },
  {
    name: 'EarthCam',
    price: 'By quote only',
    note: 'Hardware tied to its service',
  },
]

/** − n + for the number of cameras; shared by the estimator and the builder. */
export function CameraStepper({ config, set }: PickerProps) {
  const cameras = clampCameras(config.cameras)
  const button =
    'flex h-12 w-12 cursor-pointer items-center justify-center text-text transition-colors hover:bg-surface1 hover:text-accent-ink disabled:cursor-not-allowed disabled:opacity-40 disabled:hover:bg-transparent disabled:hover:text-text'
  return (
    <div className="inline-flex items-center rounded-md border border-border-input bg-surface0">
      <button
        type="button"
        aria-label="One camera fewer"
        disabled={cameras <= MIN_CAMERAS}
        onClick={() => set({ cameras: clampCameras(cameras - 1) })}
        className={button}
      >
        <Minus size={18} aria-hidden="true" />
      </button>
      <output
        aria-live="polite"
        aria-label={`${cameras} ${cameras === 1 ? 'camera' : 'cameras'}`}
        className="num w-14 text-center text-[22px] leading-none font-semibold text-text"
      >
        {cameras}
      </output>
      <button
        type="button"
        aria-label="One camera more"
        disabled={cameras >= MAX_CAMERAS}
        onClick={() => set({ cameras: clampCameras(cameras + 1) })}
        className={button}
      >
        <Plus size={18} aria-hidden="true" />
      </button>
    </div>
  )
}

export function SoonTag() {
  return (
    <span className="inline-block rounded-sm border border-border-strong px-1.5 py-0.5 text-xs leading-snug font-semibold text-subtext1">
      Coming soon
    </span>
  )
}

/** The estimate's parts in plain words; they add up to the two totals. */
function estimateLines(c: QuoteConfig) {
  const n = clampCameras(c.cameras)
  const plan = getPlan(c.plan)
  const res = getResolution(c.style, c.resolution)
  const internet = getInternet(c.internet)
  const lines = [
    {
      label: `${n} × ${plan.name} plan`,
      value: `${formatUSD(n * plan.monthly)}/mo`,
    },
    c.acquisition === 'own'
      ? { label: 'Your own RTSP cameras', value: '$0' }
      : c.acquisition === 'rent'
        ? {
            label: `${n} × rented ${res.label} camera`,
            value: `${formatUSD(n * res.rent)}/mo`,
          }
        : {
            label: `${n} × ${res.label} camera, bought`,
            value: `${formatUSD(n * res.buy)} once`,
          },
    internet.monthly > 0
      ? {
          label: 'Site internet from NationCam',
          value: `${formatUSD(internet.monthly)}/mo`,
        }
      : { label: 'Your own site internet', value: '$0' },
  ]
  if (c.weatherStation) {
    const monthly = weatherStationMonthly(c.plan)
    lines.push({
      label: 'On-site weather station',
      value: `${monthly > 0 ? `${formatUSD(monthly)}/mo + ` : ''}${formatUSD(WEATHER_STATION_UPFRONT)} once`,
    })
  }
  return lines
}

/**
 * The top of the construction page: the three plans as one choice, a short
 * estimator (camera, how many, internet) with its running total, and what
 * other services publish. It edits the same `QuoteConfig` as the builder and
 * the quote form below, so the number here is the number that gets sent.
 */
export default function PlanPicker({ config, set }: PickerProps) {
  const low = lowestPrices()
  const monthly = estimateMonthly(config)
  const upfront = estimateUpfront(config)
  const cameraChoices: Array<{ id: Acquisition; title: string; cost: string }> =
    [
      { id: 'own', title: 'Bring your own', cost: '$0 hardware' },
      {
        id: 'rent',
        title: 'Rent an Axis kit',
        cost: `from +${formatUSD(low.rent)}/mo`,
      },
      {
        id: 'buy',
        title: 'Buy an Axis kit',
        cost: `from ${formatUSD(low.buy)}`,
      },
    ]

  return (
    <div id="plans" className="measure scroll-mt-16 pt-10 sm:pt-14">
      <h1 className="mb-3 max-w-[20ch]">See your job site from anywhere</h1>
      <p className="mb-8 max-w-[62ch] text-lg text-subtext1">
        Live view, time-lapse and a private wall for your team. A plan is the
        software, priced per camera. The camera is separate: use one you have,
        or we ship an Axis kit that is already set up, with no PC to run on
        site.
      </p>

      <fieldset className="m-0 min-w-0 border-0 p-0">
        <legend className="sr-only">Plan</legend>
        <div className="lanes three" style={{ '--lane-rows': 5 } as never}>
          {plans.map((p) => {
            const checked = config.plan === p.id
            return (
              <label key={p.id} className="lane pick">
                <span className="flex items-start justify-between gap-3">
                  <span>
                    <span className="block font-display text-[22px] leading-tight font-semibold tracking-tight text-text">
                      {p.name}
                    </span>
                    {p.id === RECOMMENDED && (
                      <span className="mt-2 inline-block rounded-sm bg-gold px-2 text-sm leading-6 font-bold text-[#121417]">
                        Recommended
                      </span>
                    )}
                  </span>
                  <input
                    type="radio"
                    name="plan"
                    value={p.id}
                    checked={checked}
                    onChange={() => set({ plan: p.id })}
                    className="mt-1 h-5 w-5 shrink-0 accent-(--color-accent)"
                  />
                </span>
                <span>
                  <span className="num block text-[44px] leading-none font-medium text-text">
                    {formatUSD(p.monthly)}
                  </span>
                  <span className="mt-1 block text-sm text-subtext1">
                    per camera, per month
                  </span>
                </span>
                <span className="text-subtext1">
                  {p.lead ?? 'Every plan starts with:'}
                </span>
                <span className="grid content-start gap-2">
                  {p.features.map((f) => (
                    <span
                      key={f}
                      className="grid grid-cols-[12px_1fr] gap-2.5 leading-snug text-text before:mt-[0.65em] before:h-px before:w-3 before:bg-accent before:content-['']"
                    >
                      {f}
                    </span>
                  ))}
                </span>
                <span className="flex flex-wrap items-center gap-x-2 gap-y-1 text-sm text-subtext1">
                  <SoonTag />
                  {p.recordedVideoDays} days of recorded video
                </span>
              </label>
            )
          })}
        </div>
      </fieldset>

      <div className="mt-3 grid grid-cols-1 rounded-md border border-border bg-surface0 lg:grid-cols-[minmax(0,1fr)_24rem]">
        <div className="min-w-0 p-5">
          <h2 className="mb-5 text-[22px]">Estimate your site</h2>
          <div className="flex flex-wrap items-end gap-x-10 gap-y-6">
            <fieldset className="m-0 w-full max-w-[44rem] min-w-0 border-0 p-0">
              <legend className="mb-2 p-0 text-sm text-subtext1">Camera</legend>
              <div className="grid gap-1 rounded-md border border-border-input p-1 sm:grid-cols-3">
                {cameraChoices.map((c) => (
                  <label
                    key={c.id}
                    className="flex min-h-12 cursor-pointer items-center justify-between gap-x-3 rounded-sm px-4 py-2 transition-colors hover:bg-surface1 has-[:checked]:bg-text has-[:checked]:text-(--color-base) has-[:focus-visible]:outline-2 has-[:focus-visible]:outline-offset-2 has-[:focus-visible]:outline-accent-fg sm:flex-col sm:items-start sm:justify-center"
                  >
                    <input
                      type="radio"
                      name="estimate-camera"
                      value={c.id}
                      checked={config.acquisition === c.id}
                      onChange={() => set({ acquisition: c.id })}
                      className="sr-only"
                    />
                    <span className="font-semibold">{c.title}</span>
                    <span className="num text-sm opacity-80">{c.cost}</span>
                  </label>
                ))}
              </div>
            </fieldset>
            <div role="group" aria-labelledby="estimate-count">
              <p id="estimate-count" className="mb-2 text-sm text-subtext1">
                Cameras
              </p>
              <CameraStepper config={config} set={set} />
            </div>
            <label className="flex h-12 cursor-pointer items-center gap-3 text-text">
              <input
                type="checkbox"
                checked={config.internet === 'nationcam'}
                onChange={(e) =>
                  set({ internet: e.target.checked ? 'nationcam' : 'customer' })
                }
                className="h-5 w-5 accent-(--color-accent)"
              />
              Site internet from NationCam, +
              {formatUSD(getInternet('nationcam').monthly)}/mo per site
            </label>
          </div>
          <dl className="mt-6 mb-0 grid max-w-[34rem] gap-1.5 border-t border-border pt-4 text-sm">
            {estimateLines(config).map((l) => (
              <div key={l.label} className="flex justify-between gap-4">
                <dt className="text-subtext1">{l.label}</dt>
                <dd className="num m-0 shrink-0 text-text">{l.value}</dd>
              </div>
            ))}
          </dl>
        </div>

        <div className="grid content-center gap-4 border-t border-border bg-base p-5 lg:border-t-0 lg:border-l">
          <div aria-live="polite">
            <p className="num mb-0 text-[44px] leading-none font-medium text-text">
              {formatUSD(monthly)}
              <span className="ml-2 font-sans text-body font-normal tracking-normal text-subtext1">
                a month
              </span>
            </p>
            {/* Always one line tall, so buying a camera moves nothing. */}
            <p className="num mt-2 mb-0 min-h-[1lh] text-body text-text">
              {upfront > 0 && (
                <>
                  {formatUSD(upfront)}
                  <span className="ml-2 font-sans text-subtext1">
                    once, for hardware
                  </span>
                </>
              )}
            </p>
          </div>
          <div className="grid gap-2">
            <a
              href="#quote"
              className={buttonClasses({
                variant: 'primary',
                size: 'lg',
                block: true,
              })}
            >
              Send me this quote
              <ArrowRight size={16} aria-hidden="true" />
            </a>
            <a
              href="#builder"
              className={buttonClasses({
                variant: 'ghost',
                size: 'lg',
                block: true,
              })}
            >
              Choose the camera and add-ons
            </a>
          </div>
          <p className="mb-0 text-sm text-subtext1">
            Estimate only. Installation is quoted for your site.
          </p>
        </div>
      </div>

      <div
        role="group"
        aria-labelledby="published-prices"
        className="mt-3 rounded-md border border-border"
      >
        <p
          id="published-prices"
          className="mb-0 border-b border-border px-5 py-3 text-sm text-subtext1"
        >
          What construction-camera services publish, per camera per month
        </p>
        <dl className="m-0 grid grid-cols-2 lg:grid-cols-4">
          <div className="border-b border-border bg-surface0 px-5 py-4 lg:border-r lg:border-b-0">
            <dt className="font-semibold text-text">NationCam</dt>
            <dd className="num m-0 mt-1 text-[22px] leading-tight font-medium text-accent-fg">
              {formatUSD(low.plan)}–
              {formatUSD(Math.max(...plans.map((p) => p.monthly)))}
            </dd>
            <dd className="m-0 mt-1 text-sm text-subtext1">
              Hardware separate
            </dd>
          </div>
          {PUBLISHED.map((v) => (
            <div
              key={v.name}
              className="border-b border-l border-border px-5 py-4 last:border-b-0 max-lg:odd:border-l-0 lg:border-b-0 lg:border-l-0 lg:not-last:border-r"
            >
              <dt className="font-semibold text-text">{v.name}</dt>
              <dd className="num m-0 mt-1 text-[22px] leading-tight font-medium text-text">
                {v.price}
              </dd>
              <dd className="m-0 mt-1 text-sm text-subtext1">{v.note}</dd>
            </div>
          ))}
        </dl>
      </div>
      <p className="mt-2 mb-0 text-sm text-subtext1">
        Other services’ figures are their own published list prices, read 3
        December 2026. Ask each for a current quote.
      </p>
    </div>
  )
}
