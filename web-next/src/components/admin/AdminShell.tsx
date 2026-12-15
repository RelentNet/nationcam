import { useEffect, useRef, useState } from 'react'
import {
  Activity,
  ArrowUpRight,
  BarChart3,
  Building2,
  CalendarDays,
  ClipboardCheck,
  Film,
  Inbox,
  Landmark,
  MapPin,
  Megaphone,
  Menu,
  Music2,
  Newspaper,
  Radio,
  RefreshCw,
  Users,
  X,
} from 'lucide-react'
import type { LucideIcon } from 'lucide-react'
import type { AdminTab } from '@/lib/adminNav'
import { ADMIN_NAV, adminTabLabel } from '@/lib/adminNav'

/* ════════════════════════════════════════════════
   The admin console's frame: a grouped sidebar that
   stays put from 1024px, and below that a compact
   section bar whose "Sections" button opens the same
   nav as a drawer.
   ════════════════════════════════════════════════ */

const ICONS: Record<AdminTab, LucideIcon> = {
  ops: Activity,
  analytics: BarChart3,
  cameras: Film,
  streams: Radio,
  sublocations: Landmark,
  states: MapPin,
  ads: Megaphone,
  accounts: Building2,
  submissions: Inbox,
  review: ClipboardCheck,
  notes: Newspaper,
  events: CalendarDays,
  audio: Music2,
  users: Users,
}

/**
 * What a nav row shows at its right edge. `count` is a quiet number, `accent`
 * work waiting for staff, `alert` something broken, `live` a pulse dot.
 */
export interface NavBadge {
  text: string
  tone: 'count' | 'accent' | 'alert' | 'live'
  /** Spoken in place of the bare number. */
  label?: string
}

export type NavBadges = Partial<Record<AdminTab, NavBadge>>

export interface ShellLink {
  label: string
  href: string
}

function Badge({ badge }: { badge: NavBadge }) {
  const title = badge.label ?? undefined
  if (badge.tone === 'live')
    return (
      <span
        className="num inline-flex items-center gap-1.5 text-xs text-subtext1"
        title={title}
      >
        <span
          aria-hidden="true"
          className="h-1.5 w-1.5 rounded-full bg-live"
          style={{ animation: 'pulse-live 2s ease-in-out infinite' }}
        />
        {badge.text}
        {title && <span className="sr-only">{title}</span>}
      </span>
    )
  const tone =
    badge.tone === 'accent'
      ? 'rounded-[2px] bg-accent px-1.5 font-semibold text-on-accent'
      : badge.tone === 'alert'
        ? 'rounded-[2px] bg-live/10 px-1.5 font-semibold text-text ring-1 ring-live/60 ring-inset'
        : 'text-subtext1'
  return (
    <span
      className={`num inline-flex h-5 min-w-5 items-center justify-center text-xs ${tone}`}
      title={title}
    >
      {badge.text}
      {title && <span className="sr-only">{title}</span>}
    </span>
  )
}

function SidebarBody({
  active,
  onSelect,
  badges,
  userName,
  links,
  refreshing,
  onRefresh,
  onClose,
}: {
  active: AdminTab
  onSelect: (tab: AdminTab) => void
  badges: NavBadges
  userName: string | null
  links: Array<ShellLink>
  refreshing: boolean
  onRefresh: () => void
  /** Set in the drawer: shows a close button in the header. */
  onClose?: () => void
}) {
  return (
    <>
      <div className="flex h-16 shrink-0 items-center gap-3 border-b border-border px-4">
        <span
          aria-hidden="true"
          className="flex h-8 w-8 shrink-0 items-center justify-center rounded-[2px] bg-surface1 font-display text-sm font-semibold text-text"
        >
          {(userName ?? 'N').charAt(0).toUpperCase()}
        </span>
        <div className="min-w-0 flex-1">
          <p className="mb-0 truncate text-sm leading-5 font-semibold text-text">
            {userName ?? 'NationCam'}
          </p>
          <p className="mono-label mb-0 mt-1">Admin console</p>
        </div>
        {onClose ? (
          <button
            type="button"
            onClick={onClose}
            aria-label="Close sections"
            className="flex h-8 w-8 shrink-0 items-center justify-center rounded-[2px] text-subtext1 transition-colors duration-150 hover:bg-surface1 hover:text-text"
          >
            <X size={16} />
          </button>
        ) : (
          <span className="shrink-0 rounded-[2px] border border-border px-1.5 py-1 font-mono text-[11px] leading-none text-subtext1 uppercase">
            Staff
          </span>
        )}
      </div>

      <nav
        aria-label="Admin sections"
        className="flex-1 space-y-5 overflow-y-auto px-2 py-4 [scrollbar-width:thin]"
      >
        {ADMIN_NAV.map((group) => (
          <div key={group.title}>
            <h2 className="mono-label mb-2 px-2.5 font-normal">
              {group.title}
            </h2>
            <ul className="m-0 list-none space-y-0.5 p-0">
              {group.items.map((item) => {
                const Icon = ICONS[item.id]
                const on = active === item.id
                const badge = badges[item.id]
                return (
                  <li key={item.id}>
                    <button
                      type="button"
                      onClick={() => onSelect(item.id)}
                      aria-current={on ? 'page' : undefined}
                      className={`relative flex h-9 w-full items-center gap-2.5 rounded-[2px] px-2.5 text-left text-sm font-medium transition-colors duration-150 ${
                        on
                          ? 'bg-surface1 text-text'
                          : 'text-subtext1 hover:bg-surface1/60 hover:text-text'
                      }`}
                    >
                      {on && (
                        <span
                          aria-hidden="true"
                          className="absolute top-2 bottom-2 left-0 w-0.5 rounded-full bg-accent"
                        />
                      )}
                      <Icon
                        size={16}
                        className={`shrink-0 ${on ? 'text-accent' : ''}`}
                      />
                      <span className="min-w-0 flex-1 truncate">
                        {item.label}
                      </span>
                      {badge && <Badge badge={badge} />}
                    </button>
                  </li>
                )
              })}
            </ul>
          </div>
        ))}
      </nav>

      <div className="shrink-0 space-y-0.5 border-t border-border p-2">
        {links.map((l) => (
          <a
            key={l.label}
            href={l.href}
            target="_blank"
            rel="noopener noreferrer"
            className="flex h-8 items-center justify-between rounded-[2px] px-2.5 text-sm text-subtext1 no-underline transition-colors duration-150 hover:bg-surface1/60 hover:text-text"
          >
            {l.label}
            <ArrowUpRight size={14} aria-label="Opens in a new tab" />
          </a>
        ))}
        <button
          type="button"
          onClick={onRefresh}
          disabled={refreshing}
          className="flex h-8 w-full items-center justify-between rounded-[2px] px-2.5 text-sm text-subtext1 transition-colors duration-150 hover:bg-surface1/60 hover:text-text disabled:opacity-60"
        >
          Refresh all
          <RefreshCw size={14} className={refreshing ? 'animate-spin' : ''} />
        </button>
      </div>
    </>
  )
}

export default function AdminShell({
  active,
  onSelect,
  badges,
  userName,
  links,
  refreshing,
  onRefresh,
  children,
}: {
  active: AdminTab
  onSelect: (tab: AdminTab) => void
  badges: NavBadges
  userName: string | null
  links: Array<ShellLink>
  refreshing: boolean
  onRefresh: () => void
  children: React.ReactNode
}) {
  const [open, setOpen] = useState(false)
  const openerRef = useRef<HTMLButtonElement>(null)
  const drawerRef = useRef<HTMLDivElement>(null)

  // While the drawer is open: Escape closes it, Tab stays inside it, the page
  // behind does not scroll, and focus goes back to the opener afterwards.
  useEffect(() => {
    if (!open) return
    const drawer = drawerRef.current
    const focusable = () =>
      Array.from(
        drawer?.querySelectorAll<HTMLElement>(
          'a[href], button:not([disabled])',
        ) ?? [],
      )
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        setOpen(false)
        return
      }
      if (e.key.toLowerCase() === 'k' && (e.ctrlKey || e.metaKey)) {
        setOpen(false)
        return
      }
      if (e.key !== 'Tab') return
      const items = focusable()
      const first = items.at(0)
      const last = items.at(-1)
      if (!first || !last) return
      const at = document.activeElement
      const leaving = e.shiftKey ? at === first : at === last
      if (leaving || !drawer?.contains(at)) {
        e.preventDefault()
        ;(e.shiftKey ? last : first).focus()
      }
    }
    // Past the lg breakpoint the sidebar takes over and the drawer is hidden
    // by CSS; left open it would keep the page scroll-locked.
    const wide = window.matchMedia('(min-width: 1024px)')
    const onWide = () => {
      if (wide.matches) setOpen(false)
    }
    const opener = openerRef.current
    const prev = document.body.style.overflow
    document.body.style.overflow = 'hidden'
    // Capture Ctrl/Cmd+K before the navbar opens CameraSearch so the drawer
    // releases its scroll lock before search saves the previous overflow.
    window.addEventListener('keydown', onKey, true)
    wide.addEventListener('change', onWide)
    focusable().at(0)?.focus()
    return () => {
      document.body.style.overflow = prev
      window.removeEventListener('keydown', onKey, true)
      wide.removeEventListener('change', onWide)
      opener?.focus()
    }
  }, [open])

  const ActiveIcon = ICONS[active]
  const activeBadge = badges[active]
  const body = { active, badges, userName, links, refreshing, onRefresh }

  return (
    // main is padded 56px for a 64px navbar; pt-2 makes up the difference.
    <div className="mx-auto flex min-h-[calc(100dvh-3.5rem)] w-full max-w-[1600px] flex-col pt-2 lg:flex-row">
      <aside className="sticky top-(--nav-h) hidden h-[calc(100dvh-var(--nav-h))] w-60 shrink-0 flex-col border-r border-border lg:flex">
        <SidebarBody {...body} onSelect={onSelect} />
      </aside>

      <div className="sticky top-(--nav-h) z-30 flex h-12 shrink-0 items-center gap-3 border-b border-border bg-base px-4 lg:hidden">
        <ActiveIcon size={16} className="shrink-0 text-accent" />
        <span className="min-w-0 truncate font-display text-body leading-6 font-semibold text-text">
          {adminTabLabel(active)}
        </span>
        {activeBadge && <Badge badge={activeBadge} />}
        <button
          ref={openerRef}
          type="button"
          onClick={() => setOpen(true)}
          aria-haspopup="dialog"
          aria-expanded={open}
          className="ml-auto inline-flex h-8 shrink-0 items-center gap-2 rounded-[2px] border border-border-input bg-surface0 px-3 text-[13px] font-semibold text-text transition-colors duration-150 hover:border-accent hover:text-accent-ink"
        >
          <Menu size={15} />
          Sections
        </button>
      </div>

      {open && (
        <div
          className="fixed inset-0 z-50 lg:hidden"
          role="dialog"
          aria-modal="true"
          aria-label="Admin sections"
        >
          <button
            type="button"
            aria-label="Close sections"
            tabIndex={-1}
            onClick={() => setOpen(false)}
            className="absolute inset-0 h-full w-full cursor-default bg-black/60"
            style={{ animation: 'fade-in 150ms ease-out' }}
          />
          <div
            ref={drawerRef}
            className="absolute inset-y-0 left-0 flex w-72 max-w-[85vw] flex-col border-r border-border bg-base shadow-2xl"
            style={{ animation: 'slide-in-left 220ms var(--spring-smooth)' }}
          >
            <SidebarBody
              {...body}
              onSelect={(tab) => {
                setOpen(false)
                onSelect(tab)
              }}
              onClose={() => setOpen(false)}
            />
          </div>
        </div>
      )}

      <div className="min-w-0 flex-1 px-4 py-6 sm:px-6 lg:px-8 lg:py-8">
        {children}
      </div>
    </div>
  )
}
