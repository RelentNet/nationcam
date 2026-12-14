import { Link, createFileRoute, useNavigate } from '@tanstack/react-router'
import { useEffect, useRef, useState } from 'react'
import { ArrowLeft, Loader2, LogIn } from 'lucide-react'
import type { AccountBilling, MyAccount } from '@/lib/types'
import type { CheckoutReturn, ReturnPhase } from '@/lib/checkout'
import { useAuth } from '@/hooks/useAuth'
import Button, { buttonClasses } from '@/components/Button'
import Panel from '@/components/ui/Panel'
import SectionHead from '@/components/ui/SectionHead'
import BillingPanel from '@/components/owner/BillingPanel'
import {
  fetchAccountBilling,
  fetchMyAccounts,
  openBillingPortal,
  syncAccountBilling,
} from '@/lib/api'
import {
  CHECKOUT_POLL_LIMIT,
  CHECKOUT_POLL_MS,
  parseCheckoutReturn,
  returnPhase,
} from '@/lib/checkout'
import { ApiV1Error, errorText } from '@/lib/v1/http'

/**
 * An account's billing page for its members (DAN-627): the plan, cameras
 * used of those paid for, the paid-through date and where the account
 * stands in plain words (`GET /accounts/{id}/billing`). A viewer sees the
 * state only. Linked from the account's section on /dashboard and from the
 * billing banner.
 *
 * It is also where a customer lands after the payment provider's page.
 * `?checkout=done`: ask the API to read the subscription once
 * (`sync-account-billing`), then read the billing every two seconds until
 * the account is active, for up to a minute. `?checkout=cancelled`: say
 * nothing was charged. Either marker is taken out of the address once read.
 *
 * `/dashboard_` (trailing underscore) keeps this route out of the
 * dashboard's layout, same as the camera page and Overwatch.
 */
export const Route = createFileRoute('/dashboard_/billing/$accountId')({
  ssr: false,
  validateSearch: (
    search: Record<string, unknown>,
  ): { checkout?: CheckoutReturn } => {
    const checkout = parseCheckoutReturn(search.checkout)
    return checkout ? { checkout } : {}
  },
  component: BillingRoute,
})

/* ════════════════════════════════════════════════
   Auth gate — same shape as /dashboard
   ════════════════════════════════════════════════ */

function BillingRoute() {
  const { accountId } = Route.useParams()
  const { checkout } = Route.useSearch()
  const navigate = useNavigate()
  const { isAuthenticated, isLoading, login } = useAuth()

  // Where the customer came back from, kept for this visit; the marker
  // itself leaves the address so a reload does not replay it.
  const [returned, setReturned] = useState<CheckoutReturn | null>(null)
  useEffect(() => {
    if (!checkout) return
    setReturned(checkout)
    navigate({
      to: '/dashboard/billing/$accountId',
      params: { accountId },
      search: {},
      replace: true,
    })
  }, [checkout, accountId, navigate])

  // The auth state may report loading more than once; once the first
  // check settles, never unmount the page for it (see routes/dashboard.tsx).
  const authSettled = useRef(false)
  if (!isLoading) authSettled.current = true

  if (!authSettled.current) {
    return (
      <div className="flex min-h-[60vh] items-center justify-center">
        <Loader2 size={22} className="animate-spin text-subtext0" />
      </div>
    )
  }

  if (!isAuthenticated) {
    return (
      <div className="flex min-h-[60vh] items-center justify-center px-4">
        <div className="w-full max-w-sm">
          <Panel accentTop padding="lg">
            <div className="mb-6 flex flex-col items-center gap-3 text-center">
              <LogIn size={24} className="text-accent" />
              <h2 className="mb-0 font-display text-h3">Sign in to continue</h2>
              <p className="mb-0 text-sm text-subtext1">
                An account's billing is shown to its members.
              </p>
            </div>
            <Button size="lg" block onClick={login}>
              Sign In
            </Button>
          </Panel>
        </div>
      </div>
    )
  }

  return <BillingPage id={Number(accountId)} returned={returned} />
}

/* ════════════════════════════════════════════════
   Page
   ════════════════════════════════════════════════ */

function BillingPage({
  id,
  returned,
}: {
  id: number
  returned: CheckoutReturn | null
}) {
  const { getToken } = useAuth()
  const [billing, setBilling] = useState<AccountBilling | null>(null)
  const [account, setAccount] = useState<MyAccount | null>(null)
  const [state, setState] = useState<'loading' | 'ready' | 'missing' | 'error'>(
    'loading',
  )
  const [error, setError] = useState('')

  // Fetch once per account. Deliberately not keyed on the auth state (the
  // loading flicker described in routes/dashboard.tsx would refetch in a loop).
  useEffect(() => {
    const run = { cancelled: false }
    setState('loading')
    ;(async () => {
      try {
        if (!Number.isInteger(id) || id < 1) {
          setState('missing')
          return
        }
        const token = await getToken()
        const [b, accounts] = await Promise.all([
          fetchAccountBilling(id, token),
          // The name and plan come from the caller's own list; the page
          // still works without it.
          fetchMyAccounts(token).catch(() => [] as Array<MyAccount>),
        ])
        if (run.cancelled) return
        setBilling(b)
        setAccount(accounts.find((a) => a.account_id === id) ?? null)
        setState('ready')
      } catch (err) {
        if (run.cancelled) return
        if (err instanceof ApiV1Error && err.status === 404) {
          setState('missing')
          return
        }
        setError(errorText(err, 'Failed to load.'))
        setState('error')
      }
    })()
    return () => {
      run.cancelled = true
    }
  }, [id])

  // Back from paying: one sync, then read until the payment shows.
  const [phase, setPhase] = useState<ReturnPhase | null>(null)
  const ready = state === 'ready'
  useEffect(() => {
    if (returned !== 'done' || !ready) return
    const run = { cancelled: false }
    let timer: ReturnType<typeof setTimeout> | undefined
    const step = async (tries: number) => {
      let next: ReturnPhase = 'waiting'
      try {
        const token = await getToken()
        const b =
          tries === 0
            ? await syncAccountBilling(id, token)
            : await fetchAccountBilling(id, token)
        if (run.cancelled) return
        setBilling(b)
        next = returnPhase(b, tries + 1)
      } catch {
        // A failed read is one try used; the next may work.
        next = tries + 1 >= CHECKOUT_POLL_LIMIT ? 'slow' : 'waiting'
      }
      if (run.cancelled) return
      setPhase(next)
      if (next === 'waiting') {
        timer = setTimeout(() => step(tries + 1), CHECKOUT_POLL_MS)
      }
    }
    setPhase('waiting')
    step(0)
    return () => {
      run.cancelled = true
      if (timer) clearTimeout(timer)
    }
  }, [returned, ready, id])

  const manage = async () => {
    const token = await getToken()
    window.location.assign(await openBillingPortal(id, token))
  }

  const back = (
    <Link
      to="/dashboard"
      className="mb-6 inline-flex items-center gap-1.5 font-mono text-xs text-label transition-colors hover:text-accent-ink"
    >
      <ArrowLeft size={13} />
      My NationCam
    </Link>
  )

  if (state === 'loading') {
    return (
      <div className="page-container">
        {back}
        <div className="flex min-h-[40vh] items-center justify-center">
          <Loader2 size={22} className="animate-spin text-subtext0" />
        </div>
      </div>
    )
  }

  if (state !== 'ready' || !billing) {
    return (
      <div className="page-container">
        {back}
        <Panel className="mx-auto max-w-md text-center">
          <h2 className="mb-1 font-display text-h3">
            {state === 'error'
              ? 'Could not load this account'
              : 'Account not found'}
          </h2>
          <p className="mb-4 text-sm text-subtext1">
            {state === 'error'
              ? error
              : "It doesn't exist, or you are not a member of it."}
          </p>
          <Link
            to="/dashboard"
            className={buttonClasses({ variant: 'primary' })}
          >
            Back to my dashboard
          </Link>
        </Panel>
      </div>
    )
  }

  const name = account
    ? account.personal
      ? 'Personal'
      : account.name
    : `Account #${id}`

  return (
    <div className="page-container page-enter space-y-6">
      <div>
        {back}
        <SectionHead as="h1" eyebrow="Billing" title={name} className="mb-0" />
      </div>
      <div className="max-w-2xl space-y-4">
        {returned === 'cancelled' && (
          <p
            className="mb-0 rounded-r-md border-l-2 border-border bg-surface0 px-3 py-2 text-sm text-text"
            data-testid="checkout-cancelled"
          >
            The payment was not completed, and nothing was charged. You can
            choose a plan again whenever you are ready.
          </p>
        )}
        {phase && (
          <p
            role="status"
            className="mb-0 flex items-center gap-2 rounded-r-md border-l-2 border-accent bg-accent-glow px-3 py-2 text-sm font-medium text-text"
            data-testid="checkout-return"
            data-phase={phase}
          >
            {phase === 'waiting' && (
              <Loader2 size={14} className="shrink-0 animate-spin" />
            )}
            {phase === 'waiting' && 'Thank you. Confirming your payment...'}
            {phase === 'active' &&
              'Payment received. Your account is active, and its cameras can be private to your team.'}
            {phase === 'slow' &&
              'Your payment is taking longer than usual to show here. Nothing more is needed from you: reload this page in a few minutes, and contact us if it still says unpaid.'}
          </p>
        )}
        <BillingPanel
          billing={billing}
          account={account}
          accountId={id}
          onManage={manage}
        />
        {phase === 'active' && (
          <Link
            to="/dashboard/start"
            search={{ account: id }}
            className={buttonClasses({ variant: 'primary' })}
          >
            Add your first location
          </Link>
        )}
      </div>
    </div>
  )
}
