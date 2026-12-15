import { Link } from '@tanstack/react-router'
import { useEffect, useState } from 'react'
import type { StartPlan } from '@/lib/onboarding'
import { buttonClasses } from '@/components/Button'
import { fetchSelfServe } from '@/lib/api'
import { startPlanName } from '@/lib/onboarding'
import { kicker, sharp } from '@/components/PageHead'

/**
 * "Start now" on a marketing page (DAN-627): a link to
 * `/dashboard/start?plan=…`, shown only while card payment is on.
 *
 * It renders nothing on the server and nothing until the API has plainly
 * said `self_serve: true` (asked after mount, as the website itself, so a
 * signed-out visitor gets an answer). With card payment off, or the API
 * unreachable, the page is exactly what it was before this existed.
 */
export default function StartNow({
  plan,
  variant = 'button',
}: {
  plan: StartPlan
  /** `button`: a line with a button, under the quote builder. `inline`: one
   *  sentence with a link, inside running text. */
  variant?: 'button' | 'inline'
}) {
  const [on, setOn] = useState(false)
  useEffect(() => {
    let live = true
    fetchSelfServe().then((v) => {
      if (live) setOn(v)
    })
    return () => {
      live = false
    }
  }, [])

  if (!on) return null

  if (variant === 'inline') {
    return (
      <p className="mt-2 mb-0 text-body text-subtext1" data-testid="start-now">
        Have a camera already?{' '}
        <Link
          to="/dashboard/start"
          search={{ plan }}
          className="font-medium text-accent-ink underline underline-offset-2"
        >
          Start now
        </Link>{' '}
        and pay by card.
      </p>
    )
  }

  return (
    <div
      className="mt-6 flex flex-wrap items-center gap-x-4 gap-y-3 border border-border bg-surface0 px-4 py-3 shadow-[inset_3px_0_0_var(--color-accent)]"
      data-testid="start-now"
    >
      <p className="mb-0 min-w-0 flex-1 text-sm text-subtext1">
        <span className={`mb-1.5 block ${kicker}`}>Self-serve · card</span>
        Bringing your own camera? Set up your account and pay by card, with no
        quote to wait for.
      </p>
      <Link
        to="/dashboard/start"
        search={{ plan }}
        className={buttonClasses({ variant: 'primary', className: sharp })}
      >
        Start now on {startPlanName(plan)}
      </Link>
    </div>
  )
}
