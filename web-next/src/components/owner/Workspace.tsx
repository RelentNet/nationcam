import { ChevronRight, Loader2, LogIn } from 'lucide-react'
import type { ReactNode } from 'react'
import Button from '@/components/Button'

/* ════════════════════════════════════════════════
   The customer app's page frame, for the pages that
   stand on their own (a site, a camera, billing,
   setup, an invite): the same 1600px workspace as
   /admin and /dashboard, with a sticky breadcrumb bar
   where the console has its section bar, then a title
   row and the page. /dashboard itself adds a sidebar
   (DashboardShell); Overwatch has its own bar.
   ════════════════════════════════════════════════ */

/** Classes for a breadcrumb that is a link. */
export const crumbLink =
  'rounded-sm text-subtext1 no-underline transition-colors duration-150 hover:text-text'

export function WorkspacePage({
  crumbs,
  actions,
  narrow = false,
  children,
}: {
  /** Left to right; the last one is the page itself. */
  crumbs: Array<ReactNode>
  /** Small controls on the right of the breadcrumb bar. */
  actions?: ReactNode
  /** A reading column (forms, one card) instead of the full workspace. */
  narrow?: boolean
  children: ReactNode
}) {
  return (
    // main is padded 56px for a 64px navbar; pt-2 makes up the difference.
    <div className="mx-auto flex min-h-[calc(100dvh-3.5rem)] w-full max-w-[1600px] flex-col pt-2">
      <div className="sticky top-(--nav-h) z-30 flex h-12 shrink-0 items-center gap-3 border-b border-border bg-base px-4 sm:px-6 lg:px-8">
        <nav aria-label="Breadcrumb" className="min-w-0 flex-1">
          <ol className="m-0 flex min-w-0 list-none items-center gap-1.5 p-0 text-sm">
            {crumbs.map((c, i) => {
              const last = i === crumbs.length - 1
              return (
                <li
                  key={i}
                  aria-current={last ? 'page' : undefined}
                  className={`flex min-w-0 items-center gap-1.5 ${
                    last
                      ? 'font-semibold text-text'
                      : 'hidden max-w-[45%] shrink text-subtext1 sm:flex sm:max-w-[16rem]'
                  } ${i === crumbs.length - 2 ? 'flex!' : ''}`}
                >
                  {i > 0 && (
                    <ChevronRight
                      size={14}
                      aria-hidden="true"
                      className={`shrink-0 text-subtext0 ${i === crumbs.length - 2 ? 'hidden sm:block' : ''}`}
                    />
                  )}
                  {/* A long site name is cut with an ellipsis, never pushed
                      past the screen edge. */}
                  <span className="block min-w-0 truncate">{c}</span>
                </li>
              )
            })}
          </ol>
        </nav>
        {actions && (
          <div className="flex shrink-0 items-center gap-2">{actions}</div>
        )}
      </div>
      {/* No entrance animation here: a transform on this element would
          make it the containing block of every fixed dialog inside the page
          (ModalShell, the rules dialog, the lightbox) and pull them off the
          viewport. */}
      <div
        className={`w-full min-w-0 flex-1 px-4 py-6 sm:px-6 lg:px-8 lg:py-8 ${
          narrow ? 'mx-auto max-w-3xl' : ''
        }`}
      >
        {children}
      </div>
    </div>
  )
}

/** The title row of a workspace page: what it is, its state, its actions. */
export function WorkspaceHeader({
  eyebrow,
  title,
  badges,
  meta,
  actions,
}: {
  eyebrow?: ReactNode
  title: ReactNode
  /** Pills beside the title. */
  badges?: ReactNode
  /** One quiet line under the title. */
  meta?: ReactNode
  actions?: ReactNode
}) {
  return (
    <header className="mb-8 flex flex-wrap items-end justify-between gap-x-6 gap-y-4">
      <div className="max-w-full min-w-0">
        {eyebrow && <p className="mono-label mb-2">{eyebrow}</p>}
        <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
          <h1 className="mb-0 max-w-full min-w-0 font-display text-h2 font-semibold tracking-(--tracking-display) [overflow-wrap:anywhere] text-text">
            {title}
          </h1>
          {badges}
        </div>
        {meta && (
          <div className="mt-2 text-sm [overflow-wrap:anywhere] text-subtext1">
            {meta}
          </div>
        )}
      </div>
      {actions && (
        <div className="flex flex-wrap items-center gap-2">{actions}</div>
      )}
    </header>
  )
}

/** One titled block of a workspace page, ruled off from the next. */
export function WorkspaceSection({
  id,
  title,
  note,
  actions,
  children,
  testId,
}: {
  id: string
  title: string
  note?: ReactNode
  actions?: ReactNode
  children: ReactNode
  testId?: string
}) {
  return (
    <section
      aria-labelledby={id}
      className="min-w-0 space-y-4"
      data-testid={testId}
    >
      <div className="flex flex-wrap items-end justify-between gap-3 border-b border-border pb-3">
        <div className="min-w-0">
          <h2
            id={id}
            className="mb-0 font-display text-lg font-semibold text-text"
          >
            {title}
          </h2>
          {note && <p className="mt-1 mb-0 text-sm text-subtext1">{note}</p>}
        </div>
        {actions && (
          <div className="flex flex-wrap items-center gap-2">{actions}</div>
        )}
      </div>
      {children}
    </section>
  )
}

/** Centred spinner while a page loads. */
export function WorkspaceLoading({ label }: { label?: string }) {
  return (
    <div
      className="flex min-h-[40vh] items-center justify-center"
      role="status"
    >
      <Loader2 size={22} className="animate-spin text-subtext0" />
      <span className="sr-only">{label ?? 'Loading'}</span>
    </div>
  )
}

/** A centred card for "not found", "could not load" and the like. */
export function WorkspaceNotice({
  icon,
  title,
  children,
  action,
}: {
  icon?: ReactNode
  title: string
  children?: ReactNode
  action?: ReactNode
}) {
  return (
    <div className="flex min-h-[40vh] items-center justify-center">
      <div className="w-full max-w-md rounded-xl border border-border bg-surface0 p-6 text-center sm:p-8">
        {icon && (
          <div className="mx-auto mb-4 flex h-10 w-10 items-center justify-center rounded-lg bg-surface1 text-subtext1">
            {icon}
          </div>
        )}
        <h2 className="mb-1 font-display text-lg font-semibold text-text">
          {title}
        </h2>
        {children && (
          <div className="mb-0 text-sm text-subtext1">{children}</div>
        )}
        {action && <div className="mt-5 flex justify-center">{action}</div>}
      </div>
    </div>
  )
}

/** The signed-out card every customer page shows. */
export function SignInCard({
  text,
  onLogin,
}: {
  text: string
  onLogin: () => void
}) {
  return (
    <div className="flex min-h-[60vh] items-center justify-center px-4">
      <div
        className="w-full max-w-sm rounded-xl border border-border bg-surface0 p-6 sm:p-8"
        style={{
          opacity: 0,
          animation: 'scale-fade-in 400ms var(--spring-poppy) forwards',
        }}
      >
        <div className="mb-6 flex flex-col items-center gap-3 text-center">
          <span className="flex h-10 w-10 items-center justify-center rounded-lg bg-accent/10 text-accent">
            <LogIn size={20} />
          </span>
          <h2 className="mb-0 font-display text-lg font-semibold text-text">
            Sign in to continue
          </h2>
          <p className="mb-0 text-sm text-subtext1">{text}</p>
        </div>
        <Button size="lg" block onClick={onLogin}>
          Sign In
        </Button>
      </div>
    </div>
  )
}

/** Shown until the first sign-in check settles. */
export function AuthPending() {
  return (
    <div
      className="flex min-h-[60vh] items-center justify-center"
      role="status"
    >
      <Loader2 size={22} className="animate-spin text-subtext0" />
      <span className="sr-only">Checking your sign-in</span>
    </div>
  )
}
