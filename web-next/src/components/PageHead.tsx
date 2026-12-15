import type { ReactNode } from 'react'

/**
 * The wrapper every public content page sits in: the 1440px wide measure,
 * the same top spacing as the pricing hero, one section of rhythm below.
 */
export const pageShell = 'wide measure pt-10 pb-(--section-y) sm:pt-14'

/**
 * A public page's header on the wide canvas: the h1 on the left, the lede
 * (and any actions) on the right from 1024px, one hairline under both. No
 * eyebrow: `meta` is only for a real fact, such as a date or a version.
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
  return (
    <header className="grid grid-cols-1 gap-x-16 gap-y-5 border-b border-border pb-8 lg:grid-cols-2 lg:items-end">
      <div className="min-w-0">
        {meta && (
          <p className="mb-3 font-mono text-sm leading-none text-subtext1">
            {meta}
          </p>
        )}
        <h1
          id={id}
          className="mb-0 max-w-[18ch] text-[clamp(36px,4.4vw,56px)] leading-[1.05]"
        >
          {title}
        </h1>
      </div>
      {(lede || children) && (
        <div className="min-w-0 max-w-[56ch]">
          {lede && (
            <p className="mb-0 text-lg text-pretty text-subtext1">{lede}</p>
          )}
          {children}
        </div>
      )}
    </header>
  )
}
