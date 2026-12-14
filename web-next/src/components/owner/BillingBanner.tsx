import { Link } from '@tanstack/react-router'
import { useEffect, useState } from 'react'
import { AlertTriangle, Snowflake } from 'lucide-react'
import type { MyAccount } from '@/lib/types'
import { billingWarnings } from '@/lib/billing'

/**
 * The billing warning a member sees on their dashboard, on Overwatch and on
 * a camera's page (DAN-627): one line for each of their accounts that is
 * past due ("Payment is overdue. Private cameras stop on Mar 3."), frozen
 * ("This account is frozen. Photos are kept until Jun 1.") or ended, and one
 * for each account its admin has put over its seats ("You are paying for 2
 * cameras and have 3. Remove cameras or add seats."), with a link to that
 * account's billing page. An account nobody bills, and one
 * that is paid up, renders nothing at all.
 *
 * The dates are in the viewer's own time zone, so the lines are rendered
 * only after mount: a server cannot know the zone. `only` narrows the
 * banner to one account (the camera page shows its camera's account).
 */
export default function BillingBanner({
  accounts,
  only,
  className = '',
}: {
  accounts: Array<MyAccount>
  only?: number | null
  className?: string
}) {
  const [mounted, setMounted] = useState(false)
  useEffect(() => setMounted(true), [])
  if (!mounted) return null

  const warnings = billingWarnings(accounts, {}, only)
  if (warnings.length === 0) return null

  return (
    <div className={`space-y-2 ${className}`} data-testid="billing-banner">
      {warnings.map((w) => {
        const overdue = w.kind === 'past_due' || w.kind === 'over_seats'
        const Icon = overdue ? AlertTriangle : Snowflake
        return (
          <div
            key={`${w.account_id}-${w.kind}`}
            role="alert"
            data-billing-kind={w.kind}
            className={`flex flex-wrap items-center gap-x-3 gap-y-1 rounded-r-md border-l-2 px-3 py-2.5 text-sm font-medium text-text ${
              overdue
                ? 'border-accent bg-accent/10'
                : 'border-live bg-live-glow'
            }`}
          >
            <Icon
              size={16}
              className={`shrink-0 ${overdue ? 'text-accent' : 'text-live'}`}
            />
            <span className="min-w-0 flex-1">{w.text}</span>
            <Link
              to="/dashboard/billing/$accountId"
              params={{ accountId: String(w.account_id) }}
              className="shrink-0 font-mono text-xs font-medium text-accent-ink hover:underline"
            >
              Billing details
            </Link>
          </div>
        )
      })}
    </div>
  )
}
