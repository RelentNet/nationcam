import { useEffect, useRef, useState } from 'react'
import { Link } from '@tanstack/react-router'
import {
  ArrowUpRight,
  Building2,
  Cctv,
  ChevronsUpDown,
  KeyRound,
  LayoutDashboard,
  LayoutGrid,
  LogOut,
  MapPin,
  Menu,
  Plus,
  Receipt,
  Shield,
  Users,
  X,
} from 'lucide-react'
import type { LucideIcon } from 'lucide-react'
import type { MyAccount } from '@/lib/types'
import type { DashboardNavId, DashboardView } from '@/lib/dashboardNav'
import {
  DASHBOARD_VIEWS,
  accountName,
  administers,
  dashboardNav,
  dashboardNavLabel,
} from '@/lib/dashboardNav'
import { isBilled } from '@/lib/billing'
import { BillingStatePill, RolePill } from '@/components/owner/ownerUi'

/* ════════════════════════════════════════════════
   The customer dashboard's frame, built like the
   admin console's AdminShell: a grouped sidebar from
   1024px, and below that a compact bar whose button
   opens the same sidebar as a drawer. The account
   switcher sits at the top of the sidebar; the rows
   are views of /dashboard or links to the rest of
   the customer app.
   ════════════════════════════════════════════════ */

const ICONS: Record<DashboardNavId, LucideIcon> = {
  overview: LayoutDashboard,
  overwatch: LayoutGrid,
  locations: MapPin,
  cameras: Cctv,
  team: Users,
  tokens: KeyRound,
  billing: Receipt,
  'add-camera': Plus,
  'new-company': Building2,
  staff: Shield,
}

const isView = (id: DashboardNavId): id is DashboardView =>
  (DASHBOARD_VIEWS as ReadonlyArray<string>).includes(id)

const rowClass = (on: boolean) =>
  `relative flex h-9 w-full items-center gap-2.5 rounded-md px-2.5 text-left text-sm font-medium no-underline transition-colors duration-150 ${
    on
      ? 'bg-surface1 text-text'
      : 'text-subtext1 hover:bg-surface1/60 hover:text-text'
  }`

interface ShellProps {
  /** Sorted, personal first. */
  accounts: Array<MyAccount>
  /** The account in view; null for a brand-new user with none yet. */
  account: MyAccount | null
  /** What the caller can see of the account in view (a restricted viewer
   *  sees fewer cameras than the account holds). */
  counts: { cameras: number; sites: number }
  onAccount: (id: number) => void
  view: DashboardView
  onView: (view: DashboardView) => void
  onAddCamera: () => void
  /** Opens the confirm for leaving the account in view. */
  onLeave: () => void
  isStaff: boolean
  userName: string | null
}

function Count({ n }: { n: number }) {
  return (
    <span className="num inline-flex h-5 min-w-5 items-center justify-center text-xs text-subtext1">
      {n}
    </span>
  )
}

function AccountBlock({
  accounts,
  account,
  counts,
  onAccount,
}: Pick<ShellProps, 'accounts' | 'account' | 'counts' | 'onAccount'>) {
  const name = accountName(account)
  const { cameras, sites } = counts
  return (
    <div className="border-b border-border px-3 py-3">
      {accounts.length > 1 && account ? (
        <label className="relative block">
          <span className="sr-only">Account</span>
          <select
            value={account.account_id}
            onChange={(e) => onAccount(Number(e.target.value))}
            data-testid="account-switcher"
            className="h-10 w-full cursor-pointer appearance-none truncate rounded-md border border-border-input bg-surface0 pr-8 pl-3 text-sm font-semibold text-text transition-colors duration-150 hover:border-accent focus-visible:outline-2 focus-visible:outline-accent"
          >
            {accounts.map((a) => (
              <option key={a.account_id} value={a.account_id}>
                {accountName(a)}
              </option>
            ))}
          </select>
          <ChevronsUpDown
            size={14}
            aria-hidden="true"
            className="pointer-events-none absolute top-1/2 right-2.5 -translate-y-1/2 text-subtext1"
          />
        </label>
      ) : (
        <p className="mb-0 flex h-10 items-center truncate px-1 text-sm font-semibold text-text">
          {name}
        </p>
      )}
      <div className="mt-2.5 flex flex-wrap items-center gap-2 px-1">
        <RolePill role={administers(account) ? 'admin' : 'viewer'} />
        {account && isBilled(account.billing.state) && (
          <BillingStatePill state={account.billing.state} />
        )}
      </div>
      <p className="num mono-label mt-2.5 mb-0 px-1">
        {cameras} {cameras === 1 ? 'camera' : 'cameras'} · {sites}{' '}
        {sites === 1 ? 'site' : 'sites'}
      </p>
    </div>
  )
}

function SidebarBody({
  accounts,
  account,
  counts: shown,
  onAccount,
  view,
  onView,
  onAddCamera,
  onLeave,
  isStaff,
  userName,
  onClose,
}: ShellProps & {
  /** Set in the drawer: shows a close button in the header. */
  onClose?: () => void
}) {
  const groups = dashboardNav({ account, isStaff })
  const counts: Partial<Record<DashboardNavId, number>> = {
    cameras: shown.cameras,
    locations: shown.sites,
  }

  const row = (id: DashboardNavId) => {
    const Icon = ICONS[id]
    const label = dashboardNavLabel(id)
    const inner = (on: boolean, external = false) => (
      <>
        {on && (
          <span
            aria-hidden="true"
            className="absolute top-2 bottom-2 left-0 w-0.5 rounded-full bg-accent"
          />
        )}
        <Icon size={16} className={`shrink-0 ${on ? 'text-accent' : ''}`} />
        <span className="min-w-0 flex-1 truncate">{label}</span>
        {counts[id] !== undefined && <Count n={counts[id]} />}
        {external && (
          <ArrowUpRight size={14} aria-hidden="true" className="shrink-0" />
        )}
      </>
    )
    if (isView(id)) {
      const on = view === id
      return (
        <button
          type="button"
          onClick={() => onView(id)}
          aria-current={on ? 'page' : undefined}
          className={rowClass(on)}
        >
          {inner(on)}
        </button>
      )
    }
    if (id === 'add-camera')
      return (
        <button type="button" onClick={onAddCamera} className={rowClass(false)}>
          {inner(false)}
        </button>
      )
    if (id === 'overwatch')
      return (
        <Link to="/dashboard/overwatch" className={rowClass(false)}>
          {inner(false)}
        </Link>
      )
    if (id === 'billing' && account)
      return (
        <Link
          to="/dashboard/billing/$accountId"
          params={{ accountId: String(account.account_id) }}
          className={rowClass(false)}
        >
          {inner(false)}
        </Link>
      )
    if (id === 'new-company')
      return (
        <Link
          to="/dashboard/start"
          search={{ fresh: true }}
          className={rowClass(false)}
          data-testid="create-company-account"
        >
          {inner(false)}
        </Link>
      )
    if (id === 'staff')
      return (
        <Link to="/admin" className={rowClass(false)}>
          {inner(false, true)}
        </Link>
      )
    return null
  }

  return (
    <>
      <div className="flex h-16 shrink-0 items-center gap-3 border-b border-border px-4">
        <span
          aria-hidden="true"
          className="flex h-8 w-8 shrink-0 items-center justify-center rounded-md bg-surface1 font-display text-sm font-semibold text-text"
        >
          {(userName ?? 'N').charAt(0).toUpperCase()}
        </span>
        <div className="min-w-0 flex-1">
          <p className="mb-0 truncate text-sm leading-5 font-semibold text-text">
            {userName ?? 'My NationCam'}
          </p>
          <p className="mono-label mt-1 mb-0">My NationCam</p>
        </div>
        {onClose && (
          <button
            type="button"
            onClick={onClose}
            aria-label="Close menu"
            className="flex h-8 w-8 shrink-0 items-center justify-center rounded-md text-subtext1 transition-colors duration-150 hover:bg-surface1 hover:text-text"
          >
            <X size={16} />
          </button>
        )}
      </div>

      <AccountBlock
        accounts={accounts}
        account={account}
        counts={shown}
        onAccount={onAccount}
      />

      <nav
        aria-label="Dashboard sections"
        className="flex-1 space-y-5 overflow-y-auto px-2 py-4 [scrollbar-width:thin]"
      >
        {groups.map((group) => (
          <div key={group.title}>
            <h2 className="mono-label mb-2 px-2.5 font-normal">
              {group.title}
            </h2>
            <ul className="m-0 list-none space-y-0.5 p-0">
              {group.items.map((item) => (
                <li key={item.id}>{row(item.id)}</li>
              ))}
            </ul>
          </div>
        ))}
      </nav>

      {account !== null && !account.personal && (
        <div className="shrink-0 border-t border-border p-2">
          <button
            type="button"
            onClick={onLeave}
            className="flex h-8 w-full items-center justify-between rounded-md px-2.5 text-sm text-subtext1 transition-colors duration-150 hover:bg-live/10 hover:text-live"
          >
            Leave account
            <LogOut size={14} aria-hidden="true" />
          </button>
        </div>
      )}
    </>
  )
}

export default function DashboardShell({
  children,
  ...props
}: ShellProps & { children: React.ReactNode }) {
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
          'a[href], button:not([disabled]), select:not([disabled])',
        ) ?? [],
      )
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        setOpen(false)
        return
      }
      // The site search (Ctrl/Cmd-K) opens over everything and locks the
      // page scroll itself; close the drawer so the two never hand the
      // scroll lock back to each other in the wrong order.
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
    window.addEventListener('keydown', onKey)
    wide.addEventListener('change', onWide)
    focusable().at(0)?.focus()
    return () => {
      window.removeEventListener('keydown', onKey)
      wide.removeEventListener('change', onWide)
      document.body.style.overflow = prev
      opener?.focus()
    }
  }, [open])

  const ActiveIcon = ICONS[props.view]
  // Picking anything in the drawer closes it first.
  const closing =
    <T extends Array<unknown>>(fn: (...a: T) => void) =>
    (...a: T) => {
      setOpen(false)
      fn(...a)
    }

  return (
    // main is padded 56px for a 64px navbar; pt-2 makes up the difference.
    <div className="mx-auto flex min-h-[calc(100dvh-3.5rem)] w-full max-w-[1600px] flex-col pt-2 lg:flex-row">
      <aside className="sticky top-(--nav-h) hidden h-[calc(100dvh-var(--nav-h))] w-64 shrink-0 flex-col border-r border-border lg:flex">
        <SidebarBody {...props} />
      </aside>

      <div className="sticky top-(--nav-h) z-30 flex h-12 shrink-0 items-center gap-3 border-b border-border bg-base px-4 lg:hidden">
        <ActiveIcon size={16} className="shrink-0 text-accent" />
        <span className="min-w-0 truncate font-display text-body leading-6 font-semibold text-text">
          {dashboardNavLabel(props.view)}
        </span>
        <span className="min-w-0 truncate font-mono text-xs text-subtext1">
          {accountName(props.account)}
        </span>
        <button
          ref={openerRef}
          type="button"
          onClick={() => setOpen(true)}
          aria-haspopup="dialog"
          aria-expanded={open}
          className="ml-auto inline-flex h-8 shrink-0 items-center gap-2 rounded-md border border-border-input bg-surface0 px-3 text-[13px] font-semibold text-text transition-colors duration-150 hover:border-accent hover:text-accent-ink"
        >
          <Menu size={15} />
          Menu
        </button>
      </div>

      {open && (
        <div
          className="fixed inset-0 z-50 lg:hidden"
          role="dialog"
          aria-modal="true"
          aria-label="Dashboard menu"
        >
          <button
            type="button"
            aria-label="Close menu"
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
              {...props}
              onView={closing(props.onView)}
              onAddCamera={closing(props.onAddCamera)}
              onLeave={closing(props.onLeave)}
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
