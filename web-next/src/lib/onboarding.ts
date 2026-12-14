import type { MyAccount } from '@/lib/types'

/* ════════════════════════════════════════════════
   Getting a company account going (DAN-627), the
   rules only. /dashboard/start keeps no state of its
   own: every step below is worked out from what the
   API says about the account, so leaving and coming
   back, on any device, lands on the same step.

   The one thing parked in the browser is a plan picked
   on a marketing page before signing in; it rides
   through sign-in in sessionStorage the way an invite
   token does (lib/inviteToken.ts), and an invite still
   wins.
   ════════════════════════════════════════════════ */

export type StartStepId = 'company' | 'plan' | 'location' | 'camera' | 'invite'

/** `done`: finished. `current`: the one to do now. `todo`: comes later, or
 *  cannot be done yet (`blocked` says why). `optional` steps never hold up
 *  the ones after them. */
export interface StartStep {
  id: StartStepId
  status: 'done' | 'current' | 'todo'
  optional: boolean
  blocked: string
}

/** What the page knows about the account being set up; all of it comes from
 *  `GET /accounts`, `/accounts/{id}/locations`, `/cameras` and `/members`. */
export interface StartFacts {
  /** null before the company account exists. */
  account: MyAccount | null
  locations: number
  cameras: number
  /** People in the account, the caller included. */
  members: number
}

/** A plan and a state that serves: such an account may hold private
 *  locations, and they skip review. The API decides (`visibility: private`
 *  is refused with 403 anywhere else); this only picks what to offer. */
export function isPayingAccount(a: MyAccount | null): boolean {
  if (!a || a.personal || !a.plan) return false
  return (
    a.billing.state === 'exempt' ||
    a.billing.state === 'active' ||
    a.billing.state === 'past_due'
  )
}

/** Not paid for yet: the API refuses locations and cameras on it. */
export function isUnpaidAccount(a: MyAccount | null): boolean {
  return a !== null && a.billing.state === 'unpaid'
}

/** Frozen or ended: nothing can be added until the bill is paid. */
export function isStoppedAccount(a: MyAccount | null): boolean {
  return (
    a !== null && (a.billing.state === 'frozen' || a.billing.state === 'ended')
  )
}

const NEEDS_ACCOUNT = 'Name your company first.'
const NEEDS_PLAN = 'Choose a plan first.'
const NEEDS_LOCATION = 'Add a location first.'
const STOPPED = 'This account cannot add anything until its bill is paid.'

/**
 * The checklist, in order. Exactly one step is `current` unless every
 * required step is done, in which case none is.
 *
 * - company: done once the account exists.
 * - plan: done once the account is on a plan and in service.
 * - location: done with one location. An unpaid account cannot have one
 *   (blocked); an account nobody bills can, without a plan, so there the
 *   plan step does not hold it up.
 * - camera: done with one camera; needs a location.
 * - invite: optional; done once someone else is in the account.
 */
export function startSteps(f: StartFacts): Array<StartStep> {
  const a = f.account
  const hasAccount = a !== null
  const planDone = isPayingAccount(a)
  // An unpaid or stopped account is a shell: the API refuses the rest.
  const shell = isUnpaidAccount(a) || isStoppedAccount(a)
  const shellReason = isStoppedAccount(a) ? STOPPED : NEEDS_PLAN

  const done: Record<StartStepId, boolean> = {
    company: hasAccount,
    plan: planDone,
    location: f.locations > 0,
    camera: f.cameras > 0,
    invite: f.members > 1,
  }
  const blocked: Record<StartStepId, string> = {
    company: '',
    plan: hasAccount ? '' : NEEDS_ACCOUNT,
    location: !hasAccount ? NEEDS_ACCOUNT : shell ? shellReason : '',
    camera: !hasAccount
      ? NEEDS_ACCOUNT
      : shell
        ? shellReason
        : f.locations === 0
          ? NEEDS_LOCATION
          : '',
    invite: hasAccount ? '' : NEEDS_ACCOUNT,
  }

  const order: Array<StartStepId> = [
    'company',
    'plan',
    'location',
    'camera',
    'invite',
  ]
  // The first required step that is neither done nor blocked is the one to
  // do now. The plan step comes first when it is open, since a plan is what
  // makes the next location private.
  const current = order.find(
    (id) => id !== 'invite' && !done[id] && blocked[id] === '',
  )
  return order.map((id) => ({
    id,
    status: done[id] ? 'done' : id === current ? 'current' : 'todo',
    optional: id === 'invite',
    blocked: done[id] ? '' : blocked[id],
  }))
}

/** True when nothing required is left. */
export function startFinished(steps: Array<StartStep>): boolean {
  return steps.every((s) => s.optional || s.status === 'done')
}

/**
 * Which of the caller's accounts /dashboard/start works on: the one asked
 * for by id when they administer it, else the company account they
 * administer that has the least done (no plan first, then fewest cameras),
 * else none, and the page starts with the company name.
 */
export function pickStartAccount(
  accounts: Array<MyAccount>,
  wanted: number | null,
): MyAccount | null {
  const mine = accounts.filter((a) => !a.personal && a.role === 'admin')
  const asked = mine.find((a) => a.account_id === wanted)
  if (asked) return asked
  const rank = (a: MyAccount) => (isPayingAccount(a) ? 1 : 0)
  return (
    [...mine].sort(
      (a, b) =>
        rank(a) - rank(b) ||
        a.video_count - b.video_count ||
        b.account_id - a.account_id,
    )[0] ?? null
  )
}

/* ──── A plan picked before signing in ──── */

const PLAN_KEY = 'nc_start_plan'

/** The plans a marketing page may hand over. Anything else is dropped, so
 *  nothing from a URL is stored or shown as given. */
export const START_PLANS = ['essential', 'pro', 'premium'] as const
export type StartPlan = (typeof START_PLANS)[number]

export function parseStartPlan(value: unknown): StartPlan | null {
  return START_PLANS.find((p) => p === value) ?? null
}

export function readParkedPlan(): StartPlan | null {
  try {
    return parseStartPlan(window.sessionStorage.getItem(PLAN_KEY))
  } catch {
    return null
  }
}

export function parkPlan(plan: StartPlan): void {
  try {
    window.sessionStorage.setItem(PLAN_KEY, plan)
  } catch {
    /* storage unavailable: the plan then only survives while the URL does */
  }
}

export function clearParkedPlan(): void {
  try {
    window.sessionStorage.removeItem(PLAN_KEY)
  } catch {
    /* ignore */
  }
}

export function startPlanName(plan: StartPlan): string {
  return plan === 'essential' ? 'Essential' : plan === 'pro' ? 'Pro' : 'Premium'
}
