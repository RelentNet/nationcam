import type { QuoteConfig } from '@/lib/constructionPricing'
import { howItWorks, photoCameraNote } from '@/lib/constructionPricing'
import { caps, kicker } from '@/components/PageHead'

/**
 * "How it works", written from the visitor's current picks. Renders its head
 * and list for the parent <Section>, which labels itself by the heading id.
 */
export default function HowItWorks({ config }: { config: QuoteConfig }) {
  const steps = howItWorks(config)
  const note = photoCameraNote(config)
  return (
    <>
      <div className="mb-6 flex flex-wrap items-end justify-between gap-x-12 gap-y-2 border-b border-border pb-5">
        <h2
          id="how-it-works-heading"
          className={`mb-0 text-[clamp(28px,3.4vw,40px)] leading-none ${caps}`}
        >
          How it works
        </h2>
        <p className={`mb-0 ${kicker}`}>
          Install sequence · written from your picks above
        </p>
      </div>
      <ol className="m-0 grid list-none grid-cols-1 gap-px border border-border bg-border p-0 sm:grid-cols-2 lg:grid-cols-5">
        {steps.map((step, i) => (
          <li
            key={step.title}
            className="grid min-w-0 grid-cols-[56px_minmax(0,1fr)] content-start gap-x-3 gap-y-1.5 bg-surface0 p-5 sm:max-lg:last:odd:col-span-2 lg:grid-cols-1"
          >
            <span className="num row-span-2 text-[40px] leading-[0.8] font-bold text-accent-ink lg:row-auto lg:mb-4">
              {String(i + 1).padStart(2, '0')}
            </span>
            <h3 className={`mb-0 text-[17px] leading-tight ${caps}`}>
              {step.title}
            </h3>
            <p className="mb-0 text-sm leading-[1.55] text-subtext1 col-start-2 lg:col-start-auto">
              {step.text}
            </p>
          </li>
        ))}
      </ol>
      {note && (
        <p className="mt-0 mb-0 border-x border-b border-border bg-surface1 px-4 py-3 text-sm text-text shadow-[inset_3px_0_0_var(--color-accent)]">
          {note}
        </p>
      )}
    </>
  )
}
