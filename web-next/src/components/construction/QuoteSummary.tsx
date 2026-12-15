import { useState } from 'react'
import { ArrowDown, ChevronUp } from 'lucide-react'
import type { QuoteConfig } from '@/lib/constructionPricing'
import {
  describeConfig,
  estimateLines,
  estimateMonthly,
  estimateUpfront,
  formatCharge,
  formatUSD,
  photoCameraNote,
  plans,
} from '@/lib/constructionPricing'
import { buttonClasses } from '@/components/Button'
import StartNow from '@/components/billing/StartNow'

function SummaryList({ config }: { config: QuoteConfig }) {
  return (
    <dl className="m-0">
      {describeConfig(config).map((line) => (
        <div
          key={line.label}
          className="min-w-0 border-b border-border py-2.5 last:border-b-0"
        >
          <dt className="font-mono text-[11px] leading-none tracking-[0.02em] text-label uppercase">
            {line.label}
          </dt>
          <dd className="m-0 mt-[5px] text-sm leading-[1.45] [overflow-wrap:anywhere] text-text">
            {line.value}
          </dd>
        </div>
      ))}
    </dl>
  )
}

/**
 * What other construction-camera services publish, per camera per month.
 * Source: docs/overwatch-vs-earthcam.md, section 3 (their public pricing
 * pages, read 3 December 2026). Nothing here is estimated: a vendor with no
 * published price says so.
 */
const PUBLISHED = [
  { name: 'TrueLook', price: '$129–$599' },
  { name: 'Evercam', price: '$395–$595' },
  { name: 'EarthCam', price: 'By quote only' },
]

/**
 * "Your setup": every charge on its own line, the two totals, the way to
 * send it, and what other services publish for comparison. Sticky beside the
 * controls on wide screens; under them on narrow ones, where `SummaryBar`
 * keeps the total in view.
 */
export function EstimateCard({ config }: { config: QuoteConfig }) {
  const monthly = estimateMonthly(config)
  const upfront = estimateUpfront(config)
  const note = photoCameraNote(config)
  const planPrices = plans.map((p) => p.monthly)
  return (
    <aside
      aria-labelledby="estimate-heading"
      className="self-start overflow-hidden rounded-md border border-border-strong bg-surface1 shadow-[inset_0_2px_0_var(--color-accent)] lg:sticky lg:top-[calc(var(--nav-h)+16px)]"
    >
      <div className="p-5 sm:p-6">
        <h3 id="estimate-heading" className="mb-4 text-lg leading-tight">
          Your setup
        </h3>
        <dl className="m-0 grid gap-2 text-sm">
          {estimateLines(config).map((line) => (
            <div key={line.label} className="flex justify-between gap-4">
              <dt className="min-w-0 text-subtext1">{line.label}</dt>
              <dd className="num m-0 shrink-0 text-text">
                {formatCharge(line)}
              </dd>
            </div>
          ))}
        </dl>
        <div aria-live="polite" className="mt-4 border-t border-border pt-4">
          <p
            data-estimate="monthly"
            className="num mb-0 text-[44px] leading-none font-medium text-text"
          >
            {formatUSD(monthly)}
            <span className="ml-2 font-sans text-body font-normal tracking-normal text-subtext1">
              a month
            </span>
          </p>
          {/* Always one line tall, so buying a camera moves nothing. */}
          <p
            data-estimate="upfront"
            className="num mt-2 mb-0 min-h-[1lh] text-body text-text"
          >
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
        <a
          href="#quote"
          className={buttonClasses({
            variant: 'primary',
            size: 'lg',
            block: true,
            className: 'mt-4',
          })}
        >
          Send quote request
          <ArrowDown size={16} aria-hidden="true" />
        </a>
        {/* Only while card payment is on; otherwise nothing renders. */}
        <StartNow plan={config.plan} />
        {note && <p className="mt-3 mb-0 text-sm text-text">{note}</p>}
        <p className="mt-3 mb-0 text-sm text-subtext1">
          Estimate only. Installation is quoted for your site.
        </p>
      </div>

      <div className="border-t border-border bg-surface0 px-5 py-4 sm:px-6">
        <p id="published-prices" className="mb-2 text-sm text-subtext1">
          What services publish, per camera per month
        </p>
        <dl aria-labelledby="published-prices" className="m-0 grid text-sm">
          <div className="flex justify-between gap-4 py-1">
            <dt className="font-semibold text-text">NationCam</dt>
            <dd className="num m-0 font-semibold text-accent-fg">
              {formatUSD(Math.min(...planPrices))}–
              {formatUSD(Math.max(...planPrices))}
            </dd>
          </div>
          {PUBLISHED.map((v) => (
            <div
              key={v.name}
              className="flex justify-between gap-4 border-t border-border py-1"
            >
              <dt className="text-subtext1">{v.name}</dt>
              <dd className="num m-0 text-text">{v.price}</dd>
            </div>
          ))}
        </dl>
        <p className="mt-2 mb-0 text-xs leading-normal text-subtext1">
          Other services’ figures are their own published list prices, read 3
          December 2026. Hardware is extra at each. Ask them for a current
          quote.
        </p>
      </div>
    </aside>
  )
}

/**
 * Compact bar for phones and tablets. It is sticky to the bottom of the
 * controls column only, so once the controls are scrolled past it settles at
 * their end and never sits over the estimate card or the contact form.
 */
export function SummaryBar({ config }: { config: QuoteConfig }) {
  const [open, setOpen] = useState(false)
  const monthly = estimateMonthly(config)
  const upfront = estimateUpfront(config)
  const value =
    'font-display text-xl leading-[1.1] font-extrabold tracking-tight text-accent-fg tabular-nums'
  const from =
    'mr-1 font-sans text-xs font-normal tracking-normal text-subtext1'
  const label =
    'font-mono text-[10px] leading-tight tracking-[0.02em] text-label uppercase'
  return (
    <div
      data-summary-bar
      className="sticky bottom-0 z-30 mt-4 pb-[env(safe-area-inset-bottom)] lg:hidden"
    >
      <div className="overflow-hidden rounded-xl bg-mantle/85 shadow-[0_0_0_1px_var(--color-accent-glow),0_0_24px_-4px_var(--color-accent-glow),0_4px_16px_-4px_rgba(0,0,0,0.3)] backdrop-blur-xl backdrop-saturate-[1.3]">
        {open && (
          <div
            id="quote-summary-details"
            className="max-h-[50vh] overflow-y-auto border-b border-border px-4 py-1"
          >
            <SummaryList config={config} />
          </div>
        )}
        <div className="flex items-center gap-3 px-3.5 py-3">
          <div className="min-w-0 flex-1">
            <div className="flex flex-wrap gap-x-5 gap-y-1">
              <div data-estimate="monthly">
                <div className={label}>Monthly</div>
                <div className={value}>
                  <span className={from}>from</span>
                  {formatUSD(monthly)}
                </div>
              </div>
              {upfront > 0 && (
                <div data-estimate="upfront">
                  <div className={label}>Upfront</div>
                  <div className={value}>
                    <span className={from}>from</span>
                    {formatUSD(upfront)}
                  </div>
                </div>
              )}
            </div>
            <div className="mt-1 text-[11px] leading-snug text-subtext1">
              Estimate only. Installation is quoted for your site.
            </div>
          </div>
          <button
            type="button"
            aria-expanded={open}
            aria-controls="quote-summary-details"
            onClick={() => setOpen((v) => !v)}
            className="inline-flex h-10 shrink-0 cursor-pointer items-center gap-1 rounded-lg border border-border-input bg-surface0 px-3 font-sans text-sm font-semibold text-text transition-colors hover:border-accent hover:text-accent-ink"
          >
            {open ? 'Hide' : 'Details'}
            <ChevronUp
              size={16}
              className={`transition-transform ${open ? '' : 'rotate-180'}`}
            />
          </button>
        </div>
      </div>
    </div>
  )
}
