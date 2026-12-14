import type { AccountBilling, Plan } from '@/lib/types'
import type { StartPlan } from '@/lib/onboarding'
import { START_PLANS } from '@/lib/onboarding'

/* ════════════════════════════════════════════════
   Paying by card (DAN-627), the rules only. The API
   decides everything that matters (whether card
   payment is on, who may pay, what a plan costs, where
   the customer comes back to); this file works out
   what to show.
   ════════════════════════════════════════════════ */

/** The API takes 1 to 100 cameras in one checkout. */
export const MIN_CHECKOUT_CAMERAS = 1
export const MAX_CHECKOUT_CAMERAS = 100

export function clampCheckoutCameras(n: number): number {
  if (!Number.isFinite(n)) return MIN_CHECKOUT_CAMERAS
  return Math.min(
    MAX_CHECKOUT_CAMERAS,
    Math.max(MIN_CHECKOUT_CAMERAS, Math.floor(n)),
  )
}

/** The plans that can be bought here: the three the site sells, in order,
 *  and only those the API gave a price for. */
export function sellablePlans(plans: Array<Plan>): Array<Plan> {
  return START_PLANS.flatMap((id) => {
    const p = plans.find((x) => x.id === id)
    return p && p.monthly_cents > 0 ? [p] : []
  })
}

/** The plan to have picked when the cards first show. */
export function initialPlan(
  plans: Array<Plan>,
  parked: StartPlan | null,
): string {
  const sell = sellablePlans(plans)
  return (
    sell.find((p) => p.id === parked) ??
    sell.find((p) => p.id === 'pro') ??
    sell.at(0)
  )?.id as string
}

/** Plan price times cameras, in cents. 0 for a plan with no price. */
export function monthlyTotalCents(
  plan: Plan | undefined,
  cameras: number,
): number {
  if (!plan || plan.monthly_cents <= 0) return 0
  return plan.monthly_cents * clampCheckoutCameras(cameras)
}

/** `$229` or `$229.50`: whole dollars lose the cents. */
export function formatCents(cents: number): string {
  const dollars = cents / 100
  return dollars.toLocaleString('en-US', {
    style: 'currency',
    currency: 'USD',
    minimumFractionDigits: cents % 100 === 0 ? 0 : 2,
    maximumFractionDigits: 2,
  })
}

/* ──── Coming back from the payment page ──── */

export type CheckoutReturn = 'done' | 'cancelled'

/** `?checkout=` on the billing page; anything else is dropped. */
export function parseCheckoutReturn(value: unknown): CheckoutReturn | null {
  return value === 'done' || value === 'cancelled' ? value : null
}

/** How often, and for how long, the return page asks again. */
export const CHECKOUT_POLL_MS = 2000
export const CHECKOUT_POLL_LIMIT = 30

/** The payment has landed: the account is in service on a card. */
export function checkoutSettled(b: AccountBilling): boolean {
  return b.state === 'active'
}

export type ReturnPhase = 'waiting' | 'active' | 'slow'

/**
 * Where the return page stands after a read: `active` once the payment
 * shows, `slow` when it still has not after every try (the page stops
 * asking and says so; the payment provider's event will still land),
 * `waiting` in between.
 */
export function returnPhase(b: AccountBilling, tries: number): ReturnPhase {
  if (checkoutSettled(b)) return 'active'
  return tries >= CHECKOUT_POLL_LIMIT ? 'slow' : 'waiting'
}
