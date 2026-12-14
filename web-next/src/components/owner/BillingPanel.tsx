import { Link } from '@tanstack/react-router'
import type { AccountBilling, MyAccount } from '@/lib/types'
import Panel from '@/components/ui/Panel'
import { BillingStatePill } from '@/components/owner/ownerUi'
import {
  formatInstantDay,
  overSeats,
  overrideSentence,
  seatsLine,
  stateSentence,
} from '@/lib/billing'
import { planName } from '@/lib/plans'

/**
 * An account's billing as its members read it (DAN-627). Read-only: where
 * the account stands in plain words and, for an account admin, the plan, the
 * cameras used of those paid for and the dates. A viewer gets the state
 * only. There is nothing to pay or change here yet; an account billed by
 * invoice is told to contact NationCam.
 */
export default function BillingPanel({
  billing,
  account,
}: {
  billing: AccountBilling
  /** The account as the caller's own list has it; null for NationCam staff
   *  who are not a member. */
  account: MyAccount | null
}) {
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
          <dl className="mb-0 grid grid-cols-[auto_1fr] gap-x-6 gap-y-1.5 border-t border-border pt-4 text-sm">
            {facts.map(([k, v]) => (
              <div key={k} className="contents">
                <dt className="text-subtext0">{k}</dt>
                <dd className="mb-0 text-text">{v}</dd>
              </div>
            ))}
          </dl>
        )}
        {billing.full &&
          overSeats(billing.cameras_used, billing.camera_seats) && (
            <p className="mb-0 text-sm text-subtext1">
              This account has more cameras than it pays for.
            </p>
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
        {billing.full && billing.source === 'stripe' && (
          <p className="mb-0 border-t border-border pt-4 text-sm text-subtext1">
            Billed by card.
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
