import type { ReactNode } from 'react'

/**
 * The wrapper every public content page sits in: the 1440px wide measure,
 * the same top spacing as the pricing hero, one section of rhythm below.
 */
export const pageShell = 'wide measure pt-10 pb-(--section-y) sm:pt-14'

/**
 * The broadcast ledger's mono label: small caps, wide tracking, label
 * colour. Used for column heads, rule bars and cell keys on every public
 * commercial page.
 */
export const kicker =
  'font-mono text-[11px] leading-none font-medium tracking-[0.12em] text-subtext1 uppercase'

/**
 * Appended to `buttonClasses()`: square 2px corners and no bounce, so a CTA
 * reads as a control-desk key rather than a soft pill. `!` because the
 * button's own radius and scale are utilities of the same weight.
 */
export const sharp =
  'rounded-[2px]! hover:scale-100! active:scale-100! font-mono uppercase tracking-[0.08em] text-[13px]!'

/** The display face set in broadcast caps, for a section's big heading. */
export const caps = 'font-display font-bold uppercase tracking-[-0.01em]'

/**
 * A public page's masthead on the wide canvas: an optional rule bar carrying
 * a real fact (a date, a version), then the h1 on the left and the lede (and
 * any actions) on the right from 1024px, split by one hairline and closed by
 * another. No eyebrow: `meta` is only for a real fact.
 */
export default function PageHead({
  title,
  lede,
  meta,
  id,
  children,
}: {
  title: ReactNode
  lede?: ReactNode
  meta?: ReactNode
  id?: string
  children?: ReactNode
}) {
  const side = lede || children
  return (
    <header className="border-y border-border">
      {meta && (
        <p
          className={`mb-0 flex min-h-9 items-center border-b border-border py-2 ${kicker}`}
        >
          {meta}
        </p>
      )}
      <div
        className={`grid grid-cols-1 ${side ? 'lg:grid-cols-2 lg:divide-x lg:divide-border' : ''}`}
      >
        <div className="min-w-0 py-7 lg:py-9 lg:pr-10">
          <h1
            id={id}
            className={`mb-0 max-w-[18ch] text-[clamp(34px,4.4vw,58px)] leading-[0.98] ${caps}`}
          >
            {title}
          </h1>
        </div>
        {side && (
          <div className="min-w-0 border-t border-border pb-7 pt-6 lg:flex lg:flex-col lg:justify-end lg:border-t-0 lg:py-9 lg:pl-10">
            <div className="max-w-[56ch]">
              {lede && (
                <p className="mb-0 text-lg text-pretty text-subtext1">{lede}</p>
              )}
              {children}
            </div>
          </div>
        )}
      </div>
    </header>
  )
}
