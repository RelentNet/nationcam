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
import { caps, kicker, sharp } from '@/components/PageHead'

function SummaryList({ config }: { config: QuoteConfig }) {
  return (
    <dl className="m-0">
      {describeConfig(config).map((line) => (
        <div
          key={line.label}
          className="min-w-0 border-b border-border py-2.5 last:border-b-0"
        >
          <dt className="font-mono text-[11px] leading-none tracking-[0.12em] text-label uppercase">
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
      className="self-start border border-border-strong bg-surface1 shadow-[inset_0_3px_0_var(--color-accent)] lg:sticky lg:top-[calc(var(--nav-h)+16px)]"
    >
      <div className="flex h-10 items-center justify-between border-b border-border px-5 sm:px-6">
        <span className={kicker}>Running estimate</span>
        <span className={kicker}>Monthly billing</span>
      </div>
      <div className="p-5 sm:p-6">
        <h3
          id="estimate-heading"
          className={`mb-3 text-[22px] leading-none ${caps}`}
        >
          Your setup
        </h3>
        <dl className="m-0 grid border-t border-border-strong font-mono text-[13px]">
          {estimateLines(config).map((line) => (
            <div
              key={line.label}
              className="flex justify-between gap-4 border-b border-dashed border-border-strong py-2"
            >
              <dt className="min-w-0 text-subtext1">{line.label}</dt>
              <dd className="m-0 shrink-0 text-text tabular-nums">
                {formatCharge(line)}
              </dd>
            </div>
          ))}
        </dl>
        <div aria-live="polite" className="mt-5">
          <p className={`mb-2 ${kicker}`}>Monthly total</p>
          <p
            data-estimate="monthly"
            className="num mb-0 flex items-baseline justify-between gap-3 text-[56px] leading-[0.85] font-bold text-text"
          >
            {formatUSD(monthly)}
            <span className="font-mono text-xs font-medium tracking-[0.12em] text-subtext1 uppercase">
              / month
            </span>
          </p>
          {/* Always one line tall, so buying a camera moves nothing. */}
          <p
            data-estimate="upfront"
            className="mt-3 mb-0 min-h-[1lh] font-mono text-[13px] text-text tabular-nums"
          >
            {upfront > 0 && (
              <>
                {formatUSD(upfront)}
                <span className="ml-2 text-subtext1">once, for hardware</span>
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
            className: `mt-5 ${sharp}`,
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
        <p id="published-prices" className={`mb-3 leading-snug ${kicker}`}>
          What services publish, per camera per month
        </p>
        <dl
          aria-labelledby="published-prices"
          className="m-0 grid border-t border-border text-sm"
        >
          <div className="flex justify-between gap-4 py-1.5 shadow-[inset_3px_0_0_var(--color-accent)] pl-3">
            <dt className="font-semibold text-text">NationCam</dt>
            <dd className="num m-0 font-semibold text-accent-fg">
              {formatUSD(Math.min(...planPrices))}–
              {formatUSD(Math.max(...planPrices))}
            </dd>
          </div>
          {PUBLISHED.map((v) => (
            <div
              key={v.name}
              className="flex justify-between gap-4 border-t border-border py-1.5 pl-3"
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
    'font-display text-xl leading-[1.1] font-extrabold tracking-tight text-text tabular-nums'
  const from =
    'mr-1 font-sans text-xs font-normal tracking-normal text-subtext1'
  const label =
    'font-mono text-[10px] leading-tight tracking-[0.12em] text-label uppercase'
  return (
    <div
      data-summary-bar
      className="sticky bottom-0 z-30 mt-4 pb-[env(safe-area-inset-bottom)] lg:hidden"
    >
      <div className="border border-border-strong bg-mantle/90 shadow-[inset_0_3px_0_var(--color-accent)] backdrop-blur-xl backdrop-saturate-[1.3]">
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
            className="inline-flex h-10 shrink-0 cursor-pointer items-center gap-1 rounded-[2px] border border-border-input bg-surface0 px-3 font-mono text-xs font-semibold tracking-[0.08em] text-text uppercase transition-colors hover:border-accent hover:text-accent-ink"
          >
            {open ? 'Hide' : 'Details'}
            <ChevronUp
              size={16}
              aria-hidden="true"
              className={`transition-transform ${open ? '' : 'rotate-180'}`}
            />
          </button>
        </div>
      </div>
    </div>
  )
}
