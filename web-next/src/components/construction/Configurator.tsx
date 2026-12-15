import { Minus, Plus } from 'lucide-react'
import FieldOfView from './FieldOfView'
import { EstimateCard, SummaryBar } from './QuoteSummary'
import type { ReactNode } from 'react'
import type {
  Acquisition,
  PlanId,
  QuoteConfig,
} from '@/lib/constructionPricing'
import {
  MAX_CAMERAS,
  MIN_CAMERAS,
  WEATHER_STATION_MONTHLY,
  WEATHER_STATION_UPFRONT,
  acquisitions,
  clampCameras,
  formatUSD,
  getStyle,
  internetOptions,
  lowestPrices,
  plans,
  styleFromPrice,
  styles,
} from '@/lib/constructionPricing'

export interface ConfigProps {
  config: QuoteConfig
  set: (patch: Partial<QuoteConfig>) => void
}

/** The plan we point a new customer at. A recommendation, not a sales claim. */
const RECOMMENDED: PlanId = 'pro'

const cameraTitles: Record<Acquisition, string> = {
  rent: 'Rent an Axis kit',
  buy: 'Buy an Axis kit',
  own: 'Bring your own RTSP camera',
}

function SoonTag() {
  return (
    <span className="inline-block rounded-sm border border-border-strong px-1.5 py-0.5 text-xs leading-snug font-semibold text-subtext1">
      Coming soon
    </span>
  )
}

/** − n + for the number of cameras. */
function CameraStepper({ config, set }: ConfigProps) {
  const cameras = clampCameras(config.cameras)
  const button =
    'flex h-12 w-12 cursor-pointer items-center justify-center text-text transition-colors hover:bg-surface2 hover:text-accent-ink disabled:cursor-not-allowed disabled:opacity-40 disabled:hover:bg-transparent disabled:hover:text-text'
  return (
    <div className="inline-flex items-center rounded-md border border-border-input bg-base">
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

/**
 * One choice: a native radio or checkbox inside its label, so arrow keys,
 * Space and screen readers behave as for any radio group. Picked, it is a
 * raised charcoal cell with an orange edge and a filled mark, never a light
 * slab.
 */
function Pick({
  type = 'radio',
  name,
  value,
  checked,
  onChange,
  title,
  cost,
  icon,
  children,
}: {
  type?: 'radio' | 'checkbox'
  name: string
  value: string
  checked: boolean
  onChange: () => void
  title: string
  cost: string
  icon?: ReactNode
  children?: ReactNode
}) {
  return (
    <label className="relative grid min-w-0 cursor-pointer grid-cols-[auto_minmax(0,1fr)] content-start gap-x-3 rounded-md border border-border bg-base px-4 py-3 transition-colors hover:border-border-strong hover:bg-surface1 has-[:checked]:border-accent has-[:checked]:bg-surface2 has-[:checked]:ring-1 has-[:checked]:ring-accent has-[:focus-visible]:outline-2 has-[:focus-visible]:outline-offset-2 has-[:focus-visible]:outline-accent-fg">
      <input
        type={type}
        name={name}
        value={value}
        checked={checked}
        onChange={onChange}
        className="peer sr-only forced-colors:not-sr-only forced-colors:mt-1 forced-colors:h-4 forced-colors:w-4"
      />
      <span
        aria-hidden="true"
        className={`mt-1 h-4 w-4 border border-border-input peer-checked:border-accent peer-checked:bg-accent peer-checked:shadow-[inset_0_0_0_3px_var(--color-surface2)] forced-colors:hidden ${
          type === 'radio' ? 'rounded-full' : 'rounded-sm'
        }`}
      />
      <span className="min-w-0">
        {icon && <span className="mb-2 block w-16 text-subtext1">{icon}</span>}
        <span className="block leading-snug font-semibold text-text">
          {title}
        </span>
        <span className="num mt-0.5 block text-sm text-subtext1">{cost}</span>
        {children && (
          <span className="mt-1.5 block text-sm leading-snug text-subtext1">
            {children}
          </span>
        )}
      </span>
    </label>
  )
}

/** A labelled group of choices, with an optional control beside its title. */
function Group({
  id,
  title,
  hint,
  aside,
  role = 'radiogroup',
  children,
}: {
  id: string
  title: string
  hint?: string
  aside?: ReactNode
  role?: 'radiogroup' | 'group'
  children: ReactNode
}) {
  return (
    <div role={role} aria-labelledby={id}>
      <div className="mb-3 flex flex-wrap items-center justify-between gap-x-6 gap-y-2">
        <div className="min-w-0">
          <h3 id={id} className="mb-0 text-lg leading-tight">
            {title}
          </h3>
          {hint && <p className="mt-1 mb-0 text-sm text-subtext1">{hint}</p>}
        </div>
        {aside}
      </div>
      {children}
    </div>
  )
}

/**
 * The construction page's one configurator: the three plans as one choice,
 * then the camera, how many, its style and resolution, site internet and
 * add-ons, beside a running estimate. It edits the page's single
 * `QuoteConfig`, which "How it works" and the quote form below read, so the
 * number here is the number that gets sent.
 */
export default function Configurator({ config, set }: ConfigProps) {
  const low = lowestPrices()
  const own = config.acquisition === 'own'
  const mode = config.acquisition === 'buy' ? 'buy' : 'rent'
  const style = getStyle(config.style)
  const price = (rent: number, buy: number) =>
    mode === 'buy' ? formatUSD(buy) : `${formatUSD(rent)}/mo`
  const cameraCost: Record<Acquisition, string> = {
    rent: `from +${formatUSD(low.rent)}/mo each`,
    buy: `from ${formatUSD(low.buy)} each`,
    own: '$0 hardware',
  }

  return (
    <section
      id="configure"
      aria-labelledby="configure-heading"
      className="measure section-y scroll-mt-16"
    >
      <div className="mb-6 flex flex-wrap items-end justify-between gap-x-12 gap-y-2">
        <h2 id="configure-heading" className="mb-0">
          Pick a plan, then your cameras
        </h2>
        <p className="mb-0 max-w-[52ch] text-subtext1">
          A plan is the software, priced per camera. The camera is separate:
          rent it, buy it, or use one you already have.
        </p>
      </div>

      <fieldset className="m-0 min-w-0 border-0 p-0">
        <legend className="sr-only">Plan</legend>
        <div className="lanes three" style={{ '--lane-rows': 4 } as never}>
          {plans.map((p) => (
            <label key={p.id} className="lane pick">
              <span className="relative flex items-start justify-between gap-3">
                <span className="flex flex-wrap items-center gap-x-3 gap-y-1">
                  <span className="font-display text-[22px] leading-tight font-semibold tracking-tight text-text">
                    {p.name}
                  </span>
                  {p.id === RECOMMENDED && (
                    <span className="rounded-sm border border-accent/35 bg-accent/15 px-2 text-sm leading-6 font-semibold text-accent-hover">
                      Recommended
                    </span>
                  )}
                </span>
                <input
                  type="radio"
                  name="plan"
                  value={p.id}
                  checked={config.plan === p.id}
                  onChange={() => set({ plan: p.id })}
                  className="peer sr-only forced-colors:not-sr-only forced-colors:mt-1 forced-colors:h-5 forced-colors:w-5"
                />
                {/* Drawn, not the native control: an unpicked native radio
                    is a white disc on charcoal. */}
                <span
                  aria-hidden="true"
                  className="mt-1 h-5 w-5 shrink-0 rounded-full border border-border-input peer-checked:border-accent peer-checked:bg-accent peer-checked:shadow-[inset_0_0_0_4px_var(--color-surface1)] forced-colors:hidden"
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
              <span className="grid content-start gap-2">
                <span className="text-subtext1">
                  {p.lead ?? 'Every plan starts with:'}
                </span>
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
          ))}
        </div>
      </fieldset>

      <div className="mt-4 grid grid-cols-1 gap-4 lg:grid-cols-[minmax(0,1fr)_22rem] xl:grid-cols-[minmax(0,1fr)_25rem]">
        <div className="min-w-0">
          <div className="grid gap-8 rounded-md border border-border bg-surface0 p-5 sm:p-6">
            <Group
              id="cfg-camera"
              title="Camera"
              role="group"
              aside={
                <div
                  role="group"
                  aria-labelledby="cfg-count"
                  className="flex items-center gap-3"
                >
                  <span id="cfg-count" className="text-sm text-subtext1">
                    How many (up to {MAX_CAMERAS})
                  </span>
                  <CameraStepper config={config} set={set} />
                </div>
              }
            >
              <div
                role="radiogroup"
                aria-labelledby="cfg-camera"
                className="grid gap-2 sm:grid-cols-3"
              >
                {acquisitions.map((a) => (
                  <Pick
                    key={a.id}
                    name="acquisition"
                    value={a.id}
                    checked={config.acquisition === a.id}
                    onChange={() => set({ acquisition: a.id })}
                    title={cameraTitles[a.id]}
                    cost={cameraCost[a.id]}
                  >
                    {a.text}
                  </Pick>
                ))}
              </div>
            </Group>

            {!own && (
              <Group
                id="cfg-style"
                title="Camera style"
                hint="What the camera sees. Every kit is an Axis network camera."
              >
                <div className="grid grid-cols-2 gap-2 xl:grid-cols-4">
                  {styles.map((s) => (
                    <Pick
                      key={s.id}
                      name="style"
                      value={s.id}
                      checked={config.style === s.id}
                      onChange={() =>
                        set({
                          style: s.id,
                          resolution: getStyle(s.id).resolutions[0].id,
                        })
                      }
                      title={s.title}
                      cost={`from ${price(styleFromPrice(s.id, 'rent'), styleFromPrice(s.id, 'buy'))}`}
                      icon={<FieldOfView kind={s.id} />}
                    />
                  ))}
                </div>
                {/* Three lines are held so picking a style moves nothing. */}
                <p
                  aria-live="polite"
                  className="mt-3 mb-0 min-h-[3lh] text-sm leading-snug text-subtext1 xl:min-h-[2lh]"
                >
                  {style.sees} <span className="text-text">Best for:</span>{' '}
                  {style.bestFor} {style.goodToKnow}
                </p>
              </Group>
            )}

            {!own && (
              <Group
                id="cfg-resolution"
                title={`Resolution for ${style.title}`}
              >
                <div className="grid grid-cols-2 gap-2 xl:grid-cols-4">
                  {style.resolutions.map((r) => (
                    <Pick
                      key={r.id}
                      name="resolution"
                      value={r.id}
                      checked={config.resolution === r.id}
                      onChange={() => set({ resolution: r.id })}
                      title={r.label}
                      cost={`${price(r.rent, r.buy)} each`}
                    />
                  ))}
                </div>
              </Group>
            )}

            {/* Side by side on a wide screen, each with its choices stacked. */}
            <div className="grid gap-8 xl:grid-cols-2">
              <Group
                id="cfg-internet"
                title="Site internet"
                hint="Charged once per site, whatever the camera count."
              >
                <div className="grid gap-2 sm:grid-cols-2 xl:grid-cols-1">
                  {internetOptions.map((i) => (
                    <Pick
                      key={i.id}
                      name="internet"
                      value={i.id}
                      checked={config.internet === i.id}
                      onChange={() => set({ internet: i.id })}
                      title={i.title}
                      cost={
                        i.monthly > 0
                          ? `+${formatUSD(i.monthly)}/mo per site`
                          : '$0'
                      }
                    >
                      {i.text}
                    </Pick>
                  ))}
                </div>
              </Group>

              <Group
                id="cfg-addons"
                title="Add-ons"
                hint="Optional."
                role="group"
              >
                <div className="grid gap-2 sm:grid-cols-2 xl:grid-cols-1">
                  <Pick
                    type="checkbox"
                    name="weather-station"
                    value="weather-station"
                    checked={config.weatherStation}
                    onChange={() =>
                      set({ weatherStation: !config.weatherStation })
                    }
                    title="On-site weather station"
                    cost={`${
                      config.plan === 'premium'
                        ? 'Service included with Premium'
                        : `+${formatUSD(WEATHER_STATION_MONTHLY)}/mo per site`
                    }, station ${formatUSD(WEATHER_STATION_UPFRONT)} once`}
                  >
                    A weather station at your site, with its readings in your
                    dashboard.
                  </Pick>
                  {/* Not selectable: recorded video is not built yet (P8), so
                    it never reaches the estimate or the quote request. */}
                  <div className="min-w-0 rounded-md border border-dashed border-border-strong px-4 py-3">
                    <span className="flex flex-wrap items-center gap-x-2 gap-y-1 leading-snug font-semibold text-subtext1">
                      Forever video
                      <SoonTag />
                    </span>
                    <span className="mt-1.5 block text-sm leading-snug text-subtext1">
                      Keep every recorded day permanently, on any plan. Arrives
                      with recorded video.
                    </span>
                  </div>
                </div>
              </Group>
            </div>
          </div>
          <SummaryBar config={config} />
        </div>

        <EstimateCard config={config} />
      </div>
    </section>
  )
}
