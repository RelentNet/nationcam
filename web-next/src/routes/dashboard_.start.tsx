import { Link, createFileRoute, useNavigate } from '@tanstack/react-router'
import { useEffect, useRef, useState } from 'react'
import { Check, Loader2 } from 'lucide-react'
import type { MyAccount, OwnerSublocation, OwnerVideo, Plan } from '@/lib/types'
import type { StartPlan, StartStep, StartStepId } from '@/lib/onboarding'
import { useAuth } from '@/hooks/useAuth'
import { identityKey } from '@/lib/dashboardNav'
import Button, { buttonClasses } from '@/components/Button'
import { FormField } from '@/components/dashboardUi'
import MyLocationsPanel from '@/components/owner/MyLocationsPanel'
import MyCamerasPanel from '@/components/owner/MyCamerasPanel'
import MembersPanel from '@/components/owner/MembersPanel'
import {
  AuthPending,
  SignInCard,
  WorkspaceHeader,
  WorkspaceLoading,
  WorkspacePage,
  crumbLink,
} from '@/components/owner/Workspace'
import {
  createCompanyAccount,
  fetchAccountBilling,
  fetchAccountMembers,
  fetchBillingConfig,
  fetchMe,
  fetchMySublocations,
  fetchMyVideos,
  fetchPlans,
  startAccountCheckout,
} from '@/lib/api'
import {
  MAX_CHECKOUT_CAMERAS,
  MIN_CHECKOUT_CAMERAS,
  clampCheckoutCameras,
  formatCents,
  initialPlan,
  monthlyTotalCents,
  sellablePlans,
} from '@/lib/checkout'
import { retentionShort } from '@/lib/plans'
import { errorText } from '@/lib/v1/http'
import {
  clearParkedPlan,
  isPayingAccount,
  parkPlan,
  parseStartPlan,
  pickStartAccount,
  readParkedPlan,
  startFinished,
  startPlanName,
  startSteps,
} from '@/lib/onboarding'

/**
 * Getting a company account going (DAN-627): name the company, get on a
 * plan, add a private location, add a camera, invite a teammate. The page
 * keeps no state of its own. Every step is worked out from the API
 * (`startSteps` in lib/onboarding.ts), so leaving and coming back resumes
 * where things stand, and `?account=` only says which account to show.
 *
 * The plan step pays by card when card payment is on and the account can
 * pay (plan cards, a camera count, the monthly total, then the payment
 * provider's page; the customer comes back to the account's billing page).
 * Otherwise it is "Talk to us": it links the contact form, and the step
 * ticks itself once NationCam has put the account on a plan.
 *
 * `?plan=` (from a marketing page) is parked in sessionStorage and taken out
 * of the address, so it survives the sign-in round trip the way an invite
 * token does; `AuthSync` sends the visitor back here after sign-in unless an
 * invite is parked, which wins.
 *
 * `/dashboard_` (trailing underscore) keeps this route out of the
 * dashboard's layout, same as the camera page and Overwatch.
 */
export const Route = createFileRoute('/dashboard_/start')({
  ssr: false,
  validateSearch: (
    search: Record<string, unknown>,
  ): { account?: number; plan?: StartPlan; fresh?: true } => {
    const account = Number(search.account)
    const plan = parseStartPlan(search.plan)
    return {
      ...(Number.isInteger(account) && account > 0 ? { account } : {}),
      ...(plan ? { plan } : {}),
      // "Create a company account" on the dashboard: start a new one even
      // when the person already has one that is not finished.
      ...(search.fresh === true || search.fresh === 'true'
        ? { fresh: true as const }
        : {}),
    }
  },
  component: StartRoute,
})

/* ════════════════════════════════════════════════
   Auth gate — same shape as /dashboard
   ════════════════════════════════════════════════ */

function StartRoute() {
  const { account, plan, fresh } = Route.useSearch()
  const navigate = useNavigate()
  const { isAuthenticated, isLoading, login, user } = useAuth()

  // A plan handed over in the address: park it, then take it out of the
  // address bar and the history entry.
  const [parked, setParked] = useState<StartPlan | null>(null)
  useEffect(() => {
    if (plan) {
      parkPlan(plan)
      setParked(plan)
      navigate({
        to: '/dashboard/start',
        search: {
          ...(account ? { account } : {}),
          ...(fresh ? { fresh } : {}),
        },
        replace: true,
      })
    } else {
      setParked(readParkedPlan())
    }
  }, [plan, account, fresh, navigate])

  // The auth state may report loading more than once; once the first check
  // settles, never unmount the page for it (see routes/dashboard.tsx).
  const authSettled = useRef(false)
  if (!isLoading) authSettled.current = true

  if (!authSettled.current) return <AuthPending />

  if (!isAuthenticated)
    return (
      <SignInCard
        text={
          parked
            ? `You picked the ${startPlanName(parked)} plan. Sign in or create a login, and you will come straight back here.`
            : 'Sign in or create a login to set up a company account.'
        }
        onLogin={login}
      />
    )

  return (
    <StartContent
      key={identityKey(user)}
      wanted={account ?? null}
      fresh={fresh === true && account === undefined}
      parked={parked}
      onPlanDone={() => {
        clearParkedPlan()
        setParked(null)
      }}
    />
  )
}

/* ════════════════════════════════════════════════
   The checklist
   ════════════════════════════════════════════════ */

type Loaded = {
  userId: string
  account: MyAccount | null
  locations: Array<OwnerSublocation>
  cameras: Array<OwnerVideo>
  members: number
}

const TITLES: Record<StartStepId, string> = {
  company: 'Name your company',
  plan: 'Choose a plan',
  location: 'Add a private location',
  camera: 'Add a camera',
  invite: 'Invite a teammate',
}

function StartContent({
  wanted,
  fresh,
  parked,
  onPlanDone,
}: {
  /** Start a new account: show the company step whatever exists already. */
  fresh: boolean
  wanted: number | null
  parked: StartPlan | null
  onPlanDone: () => void
}) {
  const { getToken } = useAuth()
  const navigate = useNavigate()

  const [data, setData] = useState<Loaded | null>(null)
  const [loadError, setLoadError] = useState<string | null>(null)
  const [busy, setBusy] = useState(true)

  // Everything shown is read here, from the API, every time.
  const load = async (accountId: number | null, startNew = false) => {
    try {
      const token = await getToken()
      const me = await fetchMe(token)
      const account = startNew ? null : pickStartAccount(me.accounts, accountId)
      if (account === null) {
        setData({
          userId: me.user_id,
          account: null,
          locations: [],
          cameras: [],
          members: 0,
        })
      } else {
        const [locations, cameras, members] = await Promise.all([
          fetchMySublocations(token, [account]),
          fetchMyVideos(token, [account]),
          fetchAccountMembers(account.account_id, token),
        ])
        setData({
          userId: me.user_id,
          account,
          locations,
          cameras,
          members: members.length,
        })
      }
      setLoadError(null)
    } catch (err) {
      setLoadError(
        err instanceof Error ? err.message : 'Could not load your account.',
      )
    } finally {
      setBusy(false)
    }
  }

  // Once on mount and when the account asked for changes; same empty-deps
  // reasoning as /dashboard (see useAuth.ts).
  useEffect(() => {
    load(wanted, fresh)
  }, [wanted, fresh])

  const account = data?.account ?? null
  const paying = isPayingAccount(account)
  // The parked plan has done its job once the account is on one.
  useEffect(() => {
    if (paying && parked) onPlanDone()
  }, [paying, parked])

  const reload = () => load(account?.account_id ?? wanted)

  const crumbs = (title: string) => [
    <Link key="d" to="/dashboard" className={crumbLink}>
      Dashboard
    </Link>,
    title,
  ]

  if (busy && data === null) {
    return (
      <WorkspacePage crumbs={crumbs('Company setup')} narrow>
        <WorkspaceLoading />
      </WorkspacePage>
    )
  }
  if (data === null) {
    return (
      <WorkspacePage crumbs={crumbs('Company setup')} narrow>
        <p
          role="alert"
          className="mb-0 rounded-r-md border-l-2 border-live bg-live-glow px-3 py-2 text-sm font-medium text-text"
        >
          {loadError ?? 'Could not load your account.'}
        </p>
      </WorkspacePage>
    )
  }

  const steps = startSteps({
    account,
    locations: data.locations.length,
    cameras: data.cameras.length,
    members: data.members,
  })
  const finished = startFinished(steps)
  const done = steps.filter((st) => st.status === 'done').length

  const body = (step: StartStep) => {
    switch (step.id) {
      case 'company':
        return (
          <CompanyForm
            onCreated={(made) => {
              navigate({
                to: '/dashboard/start',
                search: { account: made.account_id },
                replace: true,
              })
              // Same account as before the navigate when it was already
              // the one shown; load it either way.
              load(made.account_id)
            }}
          />
        )
      case 'plan':
        return account ? (
          <PlanStep parked={parked} accountId={account.account_id} />
        ) : null
      case 'location':
        return (
          <MyLocationsPanel
            locations={data.locations}
            accountId={account?.account_id ?? null}
            canEdit
            paying={paying}
            loading={false}
            loadError={null}
            onChanged={reload}
          />
        )
      case 'camera':
        return (
          <MyCamerasPanel
            videos={data.cameras}
            locations={data.locations}
            canEdit
            loading={false}
            loadError={null}
            onChanged={reload}
          />
        )
      case 'invite':
        return account ? (
          <div className="space-y-3">
            <MembersPanel
              accountId={account.account_id}
              accountName={account.name}
              cameras={data.cameras}
              currentUserId={data.userId}
            />
            <Button variant="secondary" size="sm" onClick={reload}>
              Check again
            </Button>
          </div>
        ) : null
    }
  }

  return (
    <WorkspacePage
      crumbs={crumbs(account ? account.name : 'Company setup')}
      narrow
    >
      <div data-testid="start-checklist">
        <WorkspaceHeader
          eyebrow="Company account"
          title={account ? account.name : 'Set up your company'}
          meta={
            finished
              ? 'Everything is set up. You can come back to this page any time.'
              : 'A few steps, in order. You can leave and pick up where you left off.'
          }
        />

        <div className="mb-8">
          <div className="mb-2 flex items-baseline justify-between gap-3">
            <span className="mono-label">Progress</span>
            <span className="num text-sm font-semibold text-text">
              {done} of {steps.length} done
            </span>
          </div>
          <div
            className="flex gap-1"
            role="progressbar"
            aria-label="Setup progress"
            aria-valuemin={0}
            aria-valuemax={steps.length}
            aria-valuenow={done}
          >
            {steps.map((st) => (
              <span
                key={st.id}
                className={`h-1.5 flex-1 rounded-full transition-colors duration-300 ${
                  st.status === 'done'
                    ? 'bg-accent'
                    : st.status === 'current'
                      ? 'bg-accent/35'
                      : 'bg-surface1'
                }`}
              />
            ))}
          </div>
        </div>

        {loadError && (
          <p
            role="alert"
            className="mb-6 rounded-r-md border-l-2 border-live bg-live-glow px-3 py-2 text-sm font-medium text-text"
          >
            {loadError}
          </p>
        )}

        <ol className="m-0 list-none p-0">
          {steps.map((step, i) => {
            const open =
              step.status === 'current' ||
              (step.optional && step.status !== 'done' && step.blocked === '')
            const last = i === steps.length - 1
            return (
              <li
                key={step.id}
                data-step={step.id}
                data-status={step.status}
                className="relative flex gap-4 pb-6"
              >
                {!last && (
                  <span
                    aria-hidden="true"
                    className={`absolute top-9 bottom-0 left-[15px] w-px ${
                      step.status === 'done' ? 'bg-accent/50' : 'bg-border'
                    }`}
                  />
                )}
                <StepMark status={step.status} n={i + 1} />
                <div
                  className={`min-w-0 flex-1 rounded-xl border bg-surface0 p-4 sm:p-5 ${
                    step.status === 'current'
                      ? 'border-accent/50'
                      : 'border-border'
                  }`}
                >
                  <p className="mono-label mb-1">
                    Step {i + 1}
                    {step.optional ? ' · optional' : ''}
                  </p>
                  <h2
                    className={`mb-0 font-display text-body leading-6 font-semibold ${
                      step.status === 'todo' ? 'text-subtext1' : 'text-text'
                    }`}
                  >
                    {TITLES[step.id]}
                  </h2>
                  <p className="mt-1 mb-0 text-sm text-subtext1">
                    {summary(step, account, data)}
                  </p>
                  {/* A step is open while it is the one to do, and the
                      optional one whenever it can be done. Finished steps
                      fold away. */}
                  {open && (
                    <div className="mt-5 min-w-0 border-t border-border pt-5">
                      {body(step)}
                    </div>
                  )}
                </div>
              </li>
            )
          })}
        </ol>

        {finished && (
          <Link
            to="/dashboard"
            className={buttonClasses({ variant: 'primary' })}
          >
            Go to my dashboard
          </Link>
        )}
      </div>
    </WorkspacePage>
  )
}

/** One line under a step's title: what is done, or what it waits for. */
function summary(step: StartStep, account: MyAccount | null, data: Loaded) {
  if (step.status !== 'done' && step.blocked) return step.blocked
  switch (step.id) {
    case 'company':
      return account
        ? `${account.name} is yours, and you are its admin.`
        : 'This is the account your team will share.'
    case 'plan':
      return step.status === 'done'
        ? `On the ${account?.plan?.name ?? ''} plan.`.replace('  ', ' ')
        : 'A plan is what makes cameras private to your team.'
    case 'location':
      return step.status === 'done'
        ? `${data.locations.length} location${data.locations.length === 1 ? '' : 's'} so far.`
        : 'The site your cameras look at. Private ones are ready at once.'
    case 'camera':
      return step.status === 'done'
        ? `${data.cameras.length} camera${data.cameras.length === 1 ? '' : 's'} so far.`
        : 'Give it a name and its RTSP address.'
    case 'invite':
      return step.status === 'done'
        ? `${data.members} people are in this account.`
        : 'Send a link. This step ticks once they have joined.'
  }
}

function StepMark({ status, n }: { status: StartStep['status']; n: number }) {
  if (status === 'done') {
    return (
      <span
        className="relative z-10 flex h-8 w-8 shrink-0 items-center justify-center rounded-full bg-accent text-on-accent"
        aria-label="Done"
      >
        <Check size={15} strokeWidth={2.5} />
      </span>
    )
  }
  return (
    <span
      className={`num relative z-10 flex h-8 w-8 shrink-0 items-center justify-center rounded-full border-2 bg-base text-sm font-semibold ${
        status === 'current'
          ? 'border-accent text-accent-ink'
          : 'border-border-strong text-subtext0'
      }`}
      aria-label={status === 'current' ? 'To do now' : 'Later'}
    >
      {n}
    </span>
  )
}

/* ──── Step 1: the company's name ──── */

function CompanyForm({ onCreated }: { onCreated: (a: MyAccount) => void }) {
  const { getToken } = useAuth()
  const [name, setName] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)

  const submit = async (e: React.FormEvent) => {
    e.preventDefault()
    if (!name.trim()) {
      setError('Give the company a name.')
      return
    }
    setBusy(true)
    setError(null)
    try {
      const token = await getToken()
      onCreated(await createCompanyAccount(name.trim(), token))
    } catch (err) {
      // e.g. 429: three accounts already made that are not on a plan.
      setError(
        err instanceof Error ? err.message : 'Could not create the account.',
      )
      setBusy(false)
    }
  }

  return (
    <form onSubmit={submit} className="max-w-md space-y-4">
      <FormField
        label="Company name"
        value={name}
        onChange={setName}
        placeholder="e.g. Acme Builders"
      />
      {error && (
        <p
          role="alert"
          className="mb-0 rounded-r-md border-l-2 border-live bg-live-glow px-3 py-2 text-sm font-medium text-text"
        >
          {error}
        </p>
      )}
      <Button type="submit" disabled={busy}>
        {busy ? 'Creating...' : 'Create company account'}
      </Button>
    </form>
  )
}

/* ──── Step 2: plan and payment ──── */

type PlanOffer =
  { kind: 'loading' } | { kind: 'talk' } | { kind: 'pay'; plans: Array<Plan> }

/**
 * With card payment on and this account able to pay (the API says both):
 * pick a plan and a camera count, see the monthly total, and go to the
 * payment provider's page. In every other case, and whenever anything here
 * fails to load, "Talk to us", as before card payment existed.
 */
function PlanStep({
  parked,
  accountId,
}: {
  parked: StartPlan | null
  accountId: number
}) {
  const { getToken } = useAuth()
  const [offer, setOffer] = useState<PlanOffer>({ kind: 'loading' })
  const [planId, setPlanId] = useState('')
  const [cameras, setCameras] = useState(1)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)

  useEffect(() => {
    const run = { cancelled: false }
    ;(async () => {
      try {
        const token = await getToken()
        const config = await fetchBillingConfig(token)
        if (!config.self_serve) throw new Error('off')
        const [billing, all] = await Promise.all([
          fetchAccountBilling(accountId, token),
          fetchPlans(token),
        ])
        const plans = sellablePlans(all)
        if (!billing.can_checkout || plans.length === 0) throw new Error('off')
        if (run.cancelled) return
        setPlanId(initialPlan(plans, parked))
        setOffer({ kind: 'pay', plans })
      } catch {
        if (!run.cancelled) setOffer({ kind: 'talk' })
      }
    })()
    return () => {
      run.cancelled = true
    }
  }, [accountId])

  if (offer.kind === 'loading') {
    return <Loader2 size={18} className="animate-spin text-subtext0" />
  }
  if (offer.kind === 'talk') return <TalkToUs parked={parked} />

  const plan = offer.plans.find((p) => p.id === planId)
  const total = monthlyTotalCents(plan, cameras)

  const pay = async () => {
    if (!plan) return
    setBusy(true)
    setError(null)
    try {
      const token = await getToken()
      const url = await startAccountCheckout(
        accountId,
        plan.id,
        clampCheckoutCameras(cameras),
        token,
      )
      // The payment provider's page; the customer comes back to this
      // account's billing page.
      window.location.assign(url)
    } catch (err) {
      setError(errorText(err, 'Could not start the payment.'))
      setBusy(false)
    }
  }

  return (
    <div className="space-y-5" data-testid="plan-checkout">
      <fieldset className="m-0 min-w-0 border-0 p-0">
        <legend className="mono-label mb-2 p-0">Plan</legend>
        <div className="grid gap-3 sm:grid-cols-3">
          {offer.plans.map((p) => (
            <label
              key={p.id}
              className={`flex cursor-pointer flex-col rounded-md border p-3 transition-colors ${
                p.id === planId
                  ? 'border-accent bg-accent-glow'
                  : 'border-border hover:border-overlay1'
              }`}
            >
              <span className="flex items-center gap-2">
                <input
                  type="radio"
                  name="plan"
                  value={p.id}
                  checked={p.id === planId}
                  onChange={() => setPlanId(p.id)}
                  className="accent-[var(--color-accent)]"
                />
                <span className="font-display text-body font-semibold text-text">
                  {p.name}
                </span>
              </span>
              <span className="mt-2 font-mono text-[13px] text-text">
                {formatCents(p.monthly_cents)} / camera / month
              </span>
              <span className="mt-1 text-xs text-subtext1">
                Photo every{' '}
                {p.fastest_capture_minutes === 1
                  ? 'minute'
                  : `${p.fastest_capture_minutes} minutes`}
                . {retentionShort(p.photo_retention)}.
              </span>
            </label>
          ))}
        </div>
      </fieldset>

      <label className="block max-w-[12rem]">
        <span className="mono-label mb-2 block">Cameras</span>
        <input
          type="number"
          inputMode="numeric"
          min={MIN_CHECKOUT_CAMERAS}
          max={MAX_CHECKOUT_CAMERAS}
          value={cameras}
          onChange={(e) =>
            setCameras(clampCheckoutCameras(Number(e.target.value)))
          }
          className="w-full rounded-md border border-border bg-base px-3 py-2 text-body text-text"
        />
      </label>

      <p className="mb-0 text-body text-text" data-testid="plan-total">
        <span className="font-semibold">{formatCents(total)} a month</span>{' '}
        <span className="text-subtext1">
          for {cameras} camera{cameras === 1 ? '' : 's'} on {plan?.name}. Tax,
          if any, is added at payment. Change or cancel any time.
        </span>
      </p>

      {error && (
        <p
          role="alert"
          className="mb-0 rounded-r-md border-l-2 border-live bg-live-glow px-3 py-2 text-sm font-medium text-text"
        >
          {error}
        </p>
      )}

      <div className="flex flex-wrap items-center gap-3">
        <Button onClick={pay} disabled={busy || !plan}>
          {busy ? 'Opening payment...' : 'Continue to payment'}
        </Button>
        <Link to="/contact" className="text-sm font-medium text-accent-ink">
          Or talk to us
        </Link>
      </div>
    </div>
  )
}

function TalkToUs({ parked }: { parked: StartPlan | null }) {
  return (
    <div className="space-y-3">
      <p className="mb-0 text-sm text-subtext1">
        {parked
          ? `You picked the ${startPlanName(parked)} plan. Tell us and we will set it up and send an invoice; this step ticks itself when it is done.`
          : 'Tell us how many cameras you have and we will set up a plan and send an invoice; this step ticks itself when it is done.'}
      </p>
      <div className="flex flex-wrap gap-3">
        <Link to="/contact" className={buttonClasses({ variant: 'primary' })}>
          Talk to us
        </Link>
        <Link
          to="/construction"
          className={buttonClasses({ variant: 'secondary' })}
        >
          See the plans
        </Link>
      </div>
    </div>
  )
}
