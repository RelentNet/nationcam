import { Link } from '@tanstack/react-router'
import { useEffect, useRef, useState } from 'react'
import type { ReactNode } from 'react'

/* Small shared pieces of the public viewing pages (locations, state, hub,
   camera, archive, conditions, most watched), so every one of them has the
   same breadcrumb, section heading, pills and loading / not-found states. */

/** The two-column stage: content and a 340px rail from 1024px. */
export const RAIL_GRID =
  'grid items-start gap-x-4 gap-y-6 lg:grid-cols-[minmax(0,1fr)_340px]'

const crumbLink = 'transition-colors hover:text-accent-ink'

/**
 * "Locations / Louisiana / Venice Marina / Fuel Dock". The deepest part given
 * is the page itself, unless `last` names it ("Archive", "Conditions").
 */
export function LocationCrumbs({
  state,
  sublocation,
  camera,
  last,
}: {
  state?: { slug: string; name: string }
  sublocation?: { slug: string; name: string }
  camera?: { slug: string; title: string }
  last?: string
}) {
  const trail: Array<{ label: string; link?: ReactNode }> = [
    {
      label: 'Locations',
      link: (
        <Link to="/locations" className={crumbLink}>
          Locations
        </Link>
      ),
    },
  ]
  if (state) {
    trail.push({
      label: state.name,
      link: (
        <Link
          to="/locations/$slug"
          params={{ slug: state.slug }}
          className={crumbLink}
        >
          {state.name}
        </Link>
      ),
    })
  }
  if (state && sublocation) {
    trail.push({
      label: sublocation.name,
      link: (
        <Link
          to="/locations/$slug/$sublocationSlug"
          params={{ slug: state.slug, sublocationSlug: sublocation.slug }}
          className={crumbLink}
        >
          {sublocation.name}
        </Link>
      ),
    })
  }
  if (state && sublocation && camera) {
    trail.push({
      label: camera.title,
      link: (
        <Link
          to="/locations/$slug/$sublocationSlug/$cameraSlug"
          params={{
            slug: state.slug,
            sublocationSlug: sublocation.slug,
            cameraSlug: camera.slug,
          }}
          className={crumbLink}
        >
          {camera.title}
        </Link>
      ),
    })
  }
  if (last) trail.push({ label: last })

  return (
    <>
      {trail.map((item, i) => (
        <span key={i} className="inline-flex items-center gap-2">
          {i > 0 && (
            <span aria-hidden="true" className="text-overlay2">
              /
            </span>
          )}
          {i === trail.length - 1 ? (
            <span aria-current="page" className="text-text">
              {item.label}
            </span>
          ) : (
            item.link
          )}
        </span>
      ))}
    </>
  )
}

/** A section's heading row: a 20px title, with one short line beside it. */
export function SectionTitle({
  id,
  title,
  aside,
  as: Heading = 'h2',
}: {
  id?: string
  title: ReactNode
  aside?: ReactNode
  as?: 'h2' | 'h3'
}) {
  return (
    <div className="mb-4 flex flex-wrap items-end justify-between gap-x-4 gap-y-1 border-b border-border pb-3">
      <Heading
        id={id}
        className="mb-0 font-display text-[26px] leading-none font-extrabold tracking-[0.02em] text-text uppercase"
      >
        {title}
      </Heading>
      {aside && (
        <div className="font-mono text-xs tracking-[0.08em] text-subtext1 uppercase">
          {aside}
        </div>
      )}
    </div>
  )
}

/** The red live dot (the Live Wall's own). */
export function LiveDot() {
  return <span className="wall-live-dot" aria-hidden="true" />
}

/**
 * A row of filter pills, each with its count. `null` is the "All" pill. The
 * row wraps, so nothing runs off a phone.
 */
export function FilterPills<T extends string | number>({
  label,
  options,
  total,
  selected,
  onSelect,
}: {
  /** What the pills filter, for screen readers ("Filter by state"). */
  label: string
  options: Array<{ value: T; name: string; count: number }>
  total: number
  selected: T | 'all'
  onSelect: (value: T | 'all') => void
}) {
  const pill = (key: string, value: T | 'all', name: string, count: number) => {
    const active = selected === value
    return (
      <button
        key={key}
        type="button"
        aria-pressed={active}
        onClick={() => onSelect(value)}
        className={`inline-flex h-10 items-center gap-2 rounded-[2px] border px-3 font-display text-[15px] font-bold tracking-[0.06em] uppercase transition-colors ${
          active
            ? 'border-border-strong bg-surface2 text-text shadow-[inset_0_-3px_0_var(--color-accent)]'
            : 'border-border bg-surface0 text-subtext1 hover:border-border-strong hover:bg-surface1 hover:text-text'
        }`}
      >
        {name}
        <span
          className={`num font-mono text-xs font-medium ${active ? 'text-accent-ink' : 'text-subtext0'}`}
        >
          {count}
        </span>
      </button>
    )
  }
  return (
    <div role="group" aria-label={label} className="flex flex-wrap gap-2">
      {pill('all', 'all', 'All', total)}
      {options.map((o) => pill(String(o.value), o.value, o.name, o.count))}
    </div>
  )
}

/** `[copied, copy]`: copies text and, once the browser has really taken it,
 *  reads true for two seconds. */
export function useCopy(): [boolean, (text: string) => void] {
  const [copied, setCopied] = useState(false)
  const timer = useRef<ReturnType<typeof setTimeout>>(undefined)
  useEffect(() => () => clearTimeout(timer.current), [])
  const copy = (text: string) => {
    // No clipboard (an insecure origin) or a refused write: never say copied.
    Promise.resolve()
      .then(() => navigator.clipboard.writeText(text))
      .then(() => {
        setCopied(true)
        clearTimeout(timer.current)
        timer.current = setTimeout(() => setCopied(false), 2000)
      })
      .catch(() => {})
  }
  return [copied, copy]
}

/** A route's pending state. */
export function ViewingPending() {
  return (
    <div
      className="measure flex justify-center py-24"
      role="status"
      aria-label="Loading"
    >
      <div
        className="h-8 w-8 rounded-[2px] border-2 border-accent border-t-transparent"
        style={{ animation: 'spin 800ms linear infinite' }}
      />
    </div>
  )
}

/** A route's not-found state; `children` is the way back. */
export function ViewingNotFound({
  title,
  text,
  children,
}: {
  title: string
  text: string
  children: ReactNode
}) {
  return (
    <div className="measure py-24 text-center">
      <h1 className="text-display-xl">{title}</h1>
      <p>{text}</p>
      {children}
    </div>
  )
}
