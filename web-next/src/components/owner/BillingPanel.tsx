import { Link } from '@tanstack/react-router'
import { useState } from 'react'
import type { AccountBilling, MyAccount } from '@/lib/types'
import Button, { buttonClasses } from '@/components/Button'
import Panel from '@/components/ui/Panel'
import { BillingStatePill } from '@/components/owner/ownerUi'
import {
  formatInstantDay,
  overSeats,
  overSeatsText,
  overrideSentence,
  seatsLine,
  stateSentence,
} from '@/lib/billing'
import { planName } from '@/lib/plans'
import { meterNow } from '@/lib/dashboardNav'
import { errorText } from '@/lib/v1/http'

/**
 * An account's billing as its members read it (DAN-627): where the account
 * stands in plain words and, for an account admin, the plan, the cameras
 * used of those paid for and the dates. A viewer gets the state only.
 *
 * What can be clicked is what the API says can be (`can_checkout`,
 * `can_manage`): "Choose a plan" leads to the plan step of
 * /dashboard/start, "Manage payment, invoices and plan" opens the payment
 * provider's own page. With card payment off both are false, and an account
 * that still needs a plan is told to talk to us; one billed by invoice is
 * told to contact NationCam, as before.
 */
export default function BillingPanel({
  billing,
  account,
  accountId,
  onManage,
}: {
  billing: AccountBilling
  /** The account as the caller's own list has it; null for NationCam staff
   *  who are not a member. */
  account: MyAccount | null
  /** Needed for the two actions; without it the panel is read-only. */
  accountId?: number
  /** Opens the payment provider's page. Rejects with the API's message. */
  onManage?: () => Promise<void>
}) {
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const manage = async () => {
    if (!onManage) return
    setBusy(true)
    setError(null)
    try {
      await onManage()
    } catch (err) {
      setError(errorText(err, 'Could not open the payment page.'))
      setBusy(false)
    }
  }
  const plan = billing.plan
    ? (account?.plan?.name ?? planName(billing.plan, []))
    : 'No plan'

  const facts: Array<[string, string]> = []
  if (billing.full) {
    facts.push(['Plan', plan])
    facts.push([
      'Cameras',
      seatsLine(billing.cameras_used, billing.camera_seats),
    ])
    if (billing.source) {
      facts.push([
        'Paid through',
        formatInstantDay(billing.paid_through) || 'Open-ended',
      ])
    }
    if (billing.cancel_at_period_end && billing.paid_through) {
      facts.push(['Plan ends', formatInstantDay(billing.paid_through)])
    }
  }
  // The two dates below reach every member, a viewer included: they are
  // what the banner on their dashboard says.
  if (billing.state === 'past_due' && billing.grace_ends_at) {
    facts.push([
      'Private cameras stop',
      formatInstantDay(billing.grace_ends_at),
    ])
  }
  if (billing.full && billing.state === 'frozen' && billing.frozen_at) {
    facts.push(['Frozen on', formatInstantDay(billing.frozen_at)])
  }
  if (billing.state === 'frozen' && billing.hold_ends_at) {
    facts.push(['Photos kept until', formatInstantDay(billing.hold_ends_at)])
  }

  return (
    <Panel>
      <div className="space-y-4" data-testid="billing-panel">
        <div className="flex flex-wrap items-center gap-2">
          <p className="mono-label mb-0">Where this account stands</p>
          <BillingStatePill state={billing.state} />
        </div>
        <p className="mb-0 text-body text-text" data-testid="billing-sentence">
          {stateSentence(billing)}
        </p>
        {billing.override && (
          <p className="mb-0 text-sm text-subtext1">
            {overrideSentence(billing.override)}
          </p>
        )}

        {facts.length > 0 && (
          <dl className="num mb-0 grid grid-cols-[auto_1fr] gap-x-6 gap-y-2 border-t border-border pt-4 text-sm">
            {facts.map(([k, v]) => (
              <div key={k} className="contents">
                <dt className="text-subtext0">{k}</dt>
                <dd className="mb-0 text-text">{v}</dd>
              </div>
            ))}
          </dl>
        )}
        {billing.full &&
          billing.camera_seats !== null &&
          billing.camera_seats > 0 &&
          billing.cameras_used !== null && (
            <div>
              <div className="mb-1.5 flex items-baseline justify-between gap-3 text-xs">
                <span className="text-subtext0">Paid cameras in use</span>
                <span className="num font-semibold text-text">
                  {billing.cameras_used} / {billing.camera_seats}
                </span>
              </div>
              <span
                className="block h-1.5 w-full overflow-hidden rounded-full bg-surface1"
                role="meter"
                aria-label="Paid cameras in use"
                aria-valuemin={0}
                aria-valuemax={billing.camera_seats}
                aria-valuenow={meterNow(
                  billing.cameras_used,
                  billing.camera_seats,
                )}
                aria-valuetext={`${billing.cameras_used} of ${billing.camera_seats} paid cameras`}
              >
                <span
                  className={`block h-full rounded-full ${
                    billing.cameras_used > billing.camera_seats
                      ? 'bg-live'
                      : 'bg-accent'
                  }`}
                  style={{
                    width: `${Math.max(2, Math.min(100, (billing.cameras_used / billing.camera_seats) * 100))}%`,
                  }}
                />
              </span>
            </div>
          )}
        {billing.over_seats ? (
          <p
            className="mb-0 text-sm font-medium text-text"
            data-testid="billing-over-seats"
          >
            {overSeatsText(billing.over_seats)} Until then no camera can be
            added, and no private camera resumed. No camera or photo is deleted.
          </p>
        ) : (
          billing.full &&
          overSeats(billing.cameras_used, billing.camera_seats) && (
            <p className="mb-0 text-sm text-subtext1">
              This account has more cameras than it pays for.
            </p>
          )
        )}

        {billing.full && billing.source === 'invoice' && (
          <p className="mb-0 border-t border-border pt-4 text-sm text-subtext1">
            Billed by invoice.{' '}
            <Link to="/contact" className="font-medium text-accent-ink">
              Contact NationCam
            </Link>{' '}
            to change your plan.
          </p>
        )}
        {billing.full && billing.source === 'stripe' && !billing.can_manage && (
          <p className="mb-0 border-t border-border pt-4 text-sm text-subtext1">
            Billed by card.
          </p>
        )}
        {billing.can_manage && onManage && (
          <div className="space-y-3 border-t border-border pt-4">
            <p className="mb-0 text-sm text-subtext1">
              Billed by card. Your card, invoices, plan and camera count are
              changed on our payment provider's page.
            </p>
            <Button
              onClick={manage}
              disabled={busy}
              data-testid="billing-manage"
            >
              {busy ? 'Opening...' : 'Manage payment, invoices and plan'}
            </Button>
          </div>
        )}
        {billing.can_checkout && accountId !== undefined && (
          <div className="space-y-3 border-t border-border pt-4">
            <p className="mb-0 text-sm text-subtext1">
              Pick a plan and pay by card to make this account's cameras private
              to your team.
            </p>
            <Link
              to="/dashboard/start"
              search={{ account: accountId }}
              className={buttonClasses({ variant: 'primary' })}
              data-testid="billing-choose-plan"
            >
              Choose a plan
            </Link>
          </div>
        )}
        {billing.full &&
          billing.state === 'unpaid' &&
          !billing.can_checkout &&
          !billing.can_manage && (
            <p className="mb-0 border-t border-border pt-4 text-sm text-subtext1">
              <Link to="/contact" className="font-medium text-accent-ink">
                Talk to us
              </Link>{' '}
              to put this account on a plan.
            </p>
          )}
        {error && (
          <p
            role="alert"
            className="mb-0 rounded-r-md border-l-2 border-live bg-live-glow px-3 py-2 text-sm font-medium text-text"
          >
            {error}
          </p>
        )}
        {!billing.full && (
          <p className="mb-0 border-t border-border pt-4 text-sm text-subtext1">
            You can watch this account's cameras but not manage it. An account
            admin can see the plan and the rest.
          </p>
        )}
      </div>
    </Panel>
  )
}
