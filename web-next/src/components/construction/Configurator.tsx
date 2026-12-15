import { Minus, Plus } from 'lucide-react'
import CoverageVisualizer from './CoverageVisualizer'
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
import { caps, kicker } from '@/components/PageHead'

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

const pad = (n: number) => String(n).padStart(2, '0')

/** Static class names, so Tailwind sees each one. */
const xlCols: Record<number, string> = {
  1: 'xl:grid-cols-1',
  2: 'xl:grid-cols-2',
  3: 'xl:grid-cols-3',
  4: 'xl:grid-cols-4',
}

/** The square selection mark of a ledger cell: hollow, or filled orange. */
const mark =
  'h-3.5 w-3.5 shrink-0 shadow-[inset_0_0_0_1.5px_var(--color-subtext0)] peer-checked:bg-accent peer-checked:shadow-[inset_0_0_0_3px_var(--color-surface1),0_0_0_1.5px_var(--color-accent)] forced-colors:hidden'

/** A ledger cell that is one choice: hairline grid, orange bar when picked. */
const cellBase =
  'relative cursor-pointer bg-surface0 transition-colors hover:bg-base has-[:checked]:bg-surface1 has-[:focus-visible]:outline-2 has-[:focus-visible]:-outline-offset-2 has-[:focus-visible]:outline-accent-fg'
const cell = `${cellBase} has-[:checked]:shadow-[inset_3px_0_0_var(--color-accent)]`

/** Wrapper that turns its children into a hairline-ruled grid of cells. */
const ruled = 'grid gap-px border border-border bg-border'

function SoonTag() {
  return (
    <span className="inline-block rounded-[2px] border border-border-strong bg-surface1 px-1.5 py-0.5 font-mono text-[11px] font-medium tracking-[0.06em] text-subtext1 uppercase">
      Coming soon
    </span>
  )
}

/** − n + for the number of cameras. */
function CameraStepper({ config, set }: ConfigProps) {
  const cameras = clampCameras(config.cameras)
  const button =
    'flex h-11 w-11 cursor-pointer items-center justify-center bg-surface1 text-text transition-colors hover:bg-surface2 hover:text-accent-ink disabled:cursor-not-allowed disabled:opacity-40 disabled:hover:bg-surface1 disabled:hover:text-text'
  return (
    <div className="inline-flex items-stretch border border-border-input bg-surface0">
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
        className="num flex w-14 items-center justify-center border-x border-border-input text-[24px] leading-none font-bold text-text"
      >
        {pad(cameras)}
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
 * raised cell with an orange left bar and a filled square mark.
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
    <label
      className={`${cell} grid min-w-0 grid-cols-[auto_minmax(0,1fr)] content-start gap-x-3 px-4 py-3.5`}
    >
      <input
        type={type}
        name={name}
        value={value}
        checked={checked}
        onChange={onChange}
        className="peer sr-only forced-colors:not-sr-only forced-colors:mt-1 forced-colors:h-4 forced-colors:w-4"
      />
      <span aria-hidden="true" className={`mt-1 ${mark}`} />
      <span className="min-w-0">
        {icon && <span className="mb-2 block w-16 text-subtext1">{icon}</span>}
        <span className="block leading-snug font-semibold text-text">
          {title}
        </span>
        <span className="mt-1 block font-mono text-xs leading-snug text-subtext1 tabular-nums">
          {cost}
        </span>
        {children && (
          <span className="mt-1.5 block text-sm leading-snug text-subtext1">
            {children}
          </span>
        )}
      </span>
    </label>
  )
}

/** A numbered ledger section: a rule bar with its title, then its cells. */
function Group({
  id,
  num,
  title,
  hint,
  aside,
  role = 'radiogroup',
  children,
}: {
  id: string
  num: string
  title: string
  hint?: string
  aside?: ReactNode
  role?: 'radiogroup' | 'group'
  children: ReactNode
}) {
  return (
    <div role={role} aria-labelledby={id} className="min-w-0">
      <div className="mb-3 flex flex-wrap items-end justify-between gap-x-6 gap-y-2">
        <div className="min-w-0">
          <p className={`mb-2 ${kicker}`}>
            <span className="text-accent-ink">{num}</span>
          </p>
          <h3 id={id} className={`mb-0 text-[19px] leading-none ${caps}`}>
            {title}
          </h3>
          {hint && <p className="mt-2 mb-0 text-sm text-subtext1">{hint}</p>}
        </div>
        {aside}
      </div>
      {children}
    </div>
  )
}

/**
 * The pricing page's one configurator: the three plans as one choice on a
 * rate card, then the camera, how many, its style and resolution, site
 * internet and add-ons on a numbered hardware ledger, beside a running
 * estimate. It edits the page's single `QuoteConfig`, which "How it works"
 * and the quote form below read, so the number here is the number that gets
 * sent.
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
  // Ledger numbers follow what is on screen: style and resolution drop out
  // when the visitor brings their own camera.
  let step = 1
  const next = () => pad(++step)

  return (
    <section
      id="configure"
      aria-labelledby="configure-heading"
      className="measure section-y scroll-mt-16"
    >
      <div className="mb-6 grid grid-cols-1 gap-x-12 gap-y-3 border-b border-border pb-5 lg:grid-cols-2 lg:items-end">
        <div>
          <p className={`mb-3 ${kicker}`}>
            <span className="text-accent-ink">01</span> · Plan · per camera /
            month
          </p>
          <h2
            id="configure-heading"
            className={`mb-0 text-[clamp(28px,3.4vw,40px)] leading-none ${caps}`}
          >
            Pick a plan, then your cameras
          </h2>
        </div>
        <p className="mb-0 max-w-[52ch] text-subtext1">
          A plan is the software, priced per camera, billed monthly. The camera
          is a separate line: rent it, buy it, or use one you already have.
        </p>
      </div>

      <fieldset className="m-0 min-w-0 border-0 p-0">
        <legend className="sr-only">Plan</legend>
        {/* Rate card: columns share their row lines (subgrid), so price,
            features and the recorded-video line sit level across plans. */}
        <div className="grid grid-cols-1 gap-px border border-border bg-border md:grid-cols-3">
          {plans.map((p, i) => (
            <label
              key={p.id}
              className={`${cellBase} grid min-w-0 has-[:checked]:shadow-[inset_0_3px_0_var(--color-accent)] md:row-span-4 md:grid-rows-subgrid`}
            >
              <span className="flex items-center justify-between gap-3 border-b border-border px-5 py-4">
                <span className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1.5">
                  <span className="font-mono text-xs text-subtext1">
                    {pad(i + 1)}
                  </span>
                  <span
                    className={`text-[24px] leading-none text-text ${caps}`}
                  >
                    {p.name}
                  </span>
                  {p.id === RECOMMENDED && (
                    <span className="bg-accent px-1.5 py-1 font-mono text-[10px] leading-none font-semibold tracking-[0.12em] text-on-accent uppercase">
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
                  className="peer sr-only forced-colors:not-sr-only forced-colors:h-5 forced-colors:w-5"
                />
                {/* Drawn, not the native control: a square mark. */}
                <span aria-hidden="true" className={mark} />
              </span>
              <span className="flex items-baseline gap-2 px-5 py-5">
                <span className="num text-[56px] leading-[0.85] font-bold text-text">
                  {formatUSD(p.monthly)}
                </span>
                <span className="font-mono text-xs leading-tight text-subtext1">
                  / camera
                  <br />/ month
                </span>
              </span>
              <span className="grid content-start border-t border-border">
                <span
                  className={`border-b border-border px-5 py-2.5 ${kicker}`}
                >
                  {p.lead ?? 'Every plan starts with:'}
                </span>
                {p.features.map((f, n) => (
                  <span
                    key={f}
                    className="grid grid-cols-[28px_minmax(0,1fr)] border-b border-border px-5 py-2.5 text-[15px] leading-snug text-text last:border-b-0"
                  >
                    <span className="font-mono text-[11px] leading-[1.9] text-accent-ink">
                      {pad(n + 1)}
                    </span>
                    {f}
                  </span>
                ))}
              </span>
              <span className="flex flex-wrap items-center justify-between gap-x-2 gap-y-1 border-t border-border px-5 py-3 font-mono text-xs tracking-[0.04em] text-subtext1 uppercase">
                <span>Recorded video · {p.recordedVideoDays} days</span>
                <SoonTag />
              </span>
            </label>
          ))}
        </div>
      </fieldset>

      <div className="mt-6 grid grid-cols-1 gap-6 lg:grid-cols-[minmax(0,1fr)_22rem] xl:grid-cols-[minmax(0,1fr)_25rem]">
        <div className="min-w-0">
          <div className="grid gap-9 border-t border-border pt-6">
            <Group
              id="cfg-camera"
              num={next()}
              title="Camera"
              role="group"
              aside={
                <div
                  role="group"
                  aria-labelledby="cfg-count"
                  className="flex items-center gap-3"
                >
                  <span id="cfg-count" className={kicker}>
                    How many (1–{MAX_CAMERAS})
                  </span>
                  <CameraStepper config={config} set={set} />
                </div>
              }
            >
              <div
                role="radiogroup"
                aria-labelledby="cfg-camera"
                className={`${ruled} sm:grid-cols-3`}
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
                num={next()}
                title="Camera style"
                hint="What the camera sees. Every kit is an Axis network camera."
              >
                <div className={`${ruled} grid-cols-2 xl:grid-cols-4`}>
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
                {/* The longest text's lines are held (content box, so the
                    padding is not counted) so picking a style moves nothing:
                    7 on a phone, 3 from sm, 2 from xl. */}
                <p
                  aria-live="polite"
                  className="mt-0 mb-0 box-content min-h-[7lh] sm:min-h-[3lh] border-x border-b border-border bg-base px-4 py-3 text-sm leading-snug text-subtext1 xl:min-h-[2lh]"
                >
                  {style.sees} <span className="text-text">Best for:</span>{' '}
                  {style.bestFor} {style.goodToKnow}
                </p>
                <CoverageVisualizer
                  style={config.style}
                  resolution={config.resolution}
                />
              </Group>
            )}

            {!own && (
              <Group
                id="cfg-resolution"
                num={next()}
                title={`Resolution for ${style.title}`}
              >
                {/* One column per resolution on a wide screen, and a lone
                    last cell spans the row on two columns, so no empty grid
                    area shows the hairline fill as a grey block. */}
                <div
                  className={`${ruled} grid-cols-2 *:last:odd:col-span-2 xl:*:last:odd:col-span-1 ${xlCols[style.resolutions.length] ?? 'xl:grid-cols-4'}`}
                >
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
            <div className="grid gap-9 xl:grid-cols-2">
              <Group
                id="cfg-internet"
                num={next()}
                title="Site internet"
                hint="Charged once per site, whatever the camera count."
              >
                <div className={`${ruled} sm:grid-cols-2 xl:grid-cols-1`}>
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
                num={next()}
                title="Add-ons"
                hint="Optional."
                role="group"
              >
                <div className={`${ruled} sm:grid-cols-2 xl:grid-cols-1`}>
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
                  <div className="min-w-0 bg-[repeating-linear-gradient(135deg,transparent_0_10px,var(--color-surface1)_10px_11px)] px-4 py-3.5">
                    <span className="flex flex-wrap items-center gap-x-2 gap-y-1.5 leading-snug font-semibold text-subtext1">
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
