import { useEffect, useState } from 'react'
import { Loader2 } from 'lucide-react'
import type { AdminAccount, BillingEvent, StaffBilling } from '@/lib/types'
import type { BillingChange, OverrideDraft } from '@/lib/billing'
import type { FormMsg } from '@/components/dashboardUi'
import {
  ClearableDateField,
  FormField,
  ModalShell,
  SelectField,
  StatusBanner,
  ToggleRow,
} from '@/components/dashboardUi'
import Button from '@/components/Button'
import { BillingStatePill } from '@/components/owner/ownerUi'
import {
  fetchBillingEvents,
  fetchStaffBilling,
  updateStaffBilling,
} from '@/lib/api'
import {
  alwaysReviewChange,
  eventActor,
  eventSentence,
  formatInstant,
  formatInstantDay,
  nextPaidThrough,
  overSeats,
  overSeatsText,
  overrideChange,
  overrideDraft,
  overrideSentence,
  recordPaymentChange,
  seatsLine,
  sourceLabel,
  startInvoiceChange,
  stateLabel,
  stateSentence,
  stopBillingChange,
} from '@/lib/billing'
import { errorText } from '@/lib/v1/http'
import { useAuth } from '@/hooks/useAuth'

/* ════════════════════════════════════════════════
   Account billing (DAN-627) — NationCam staff only.
   Where an account stands (GET /staff/accounts/{id}/
   billing), what staff can do about it (PATCH the same
   path: start invoice billing, record a payment, stop
   billing, hold the account active or frozen) and the
   ledger of what happened (…/billing/events). What a
   state gives the account is the API's decision; the
   API's own message is shown when it refuses a change.
   ════════════════════════════════════════════════ */

const OVERRIDE_OPTIONS = [
  { value: '', label: 'No override: follow the billing state' },
  { value: 'active', label: 'Keep active, whatever the state' },
  { value: 'frozen', label: 'Freeze, whatever the state' },
]

export default function AccountBillingDialog({
  account,
  onChanged,
  onClose,
}: {
  account: AdminAccount
  /** Something was saved; the list behind the dialog can reload. */
  onChanged: () => void
  onClose: () => void
}) {
  const { getToken } = useAuth()
  const id = account.account_id
  const name = account.personal ? 'this personal account' : account.name

  const [billing, setBilling] = useState<StaffBilling | null>(null)
  const [events, setEvents] = useState<Array<BillingEvent> | null>(null)
  const [loadError, setLoadError] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  const [msg, setMsg] = useState<FormMsg>(null)

  const [seats, setSeats] = useState('')
  const [payDay, setPayDay] = useState('')
  const [override, setOverride] = useState<OverrideDraft>(overrideDraft(null))
  const [confirmStop, setConfirmStop] = useState(false)

  /** Puts a fresh answer on screen and the forms back to what it says. */
  const show = (b: StaffBilling) => {
    setBilling(b)
    setSeats(b.camera_seats === null ? '' : String(b.camera_seats))
    setPayDay(nextPaidThrough(b.paid_through, new Date()))
    setOverride(overrideDraft(b.override))
    setConfirmStop(false)
  }

  const loadEvents = async () => {
    try {
      setEvents(await fetchBillingEvents(id, await getToken()))
    } catch {
      setEvents([])
    }
  }

  useEffect(() => {
    getToken()
      .then((token) => fetchStaffBilling(id, token))
      .then(show)
      .catch((err: unknown) =>
        setLoadError(errorText(err, 'Failed to load billing.')),
      )
    void loadEvents()
  }, [id])

  const save = async (change: BillingChange, done: string) => {
    if (busy) return
    setBusy(true)
    setMsg(null)
    try {
      show(await updateStaffBilling(id, change, await getToken()))
      setMsg({ text: done, ok: true })
      void loadEvents()
      onChanged()
    } catch (err) {
      setMsg({ text: errorText(err, 'Failed to save.'), ok: false })
    } finally {
      setBusy(false)
    }
  }

  const startInvoice = () => {
    let n: number | null = null
    if (seats.trim() !== '') {
      n = Number(seats)
      if (!Number.isInteger(n) || n < 1) {
        setMsg({
          text: 'Cameras must be a whole number, 1 or more.',
          ok: false,
        })
        return
      }
    }
    void save(startInvoiceChange(n, payDay), 'Invoice billing started.')
  }

  if (loadError || !billing) {
    return (
      <ModalShell title="Billing" onClose={onClose}>
        {loadError ? (
          <p
            role="alert"
            className="mb-0 rounded-lg bg-live/10 px-3.5 py-2.5 text-sm text-live"
          >
            {loadError}
          </p>
        ) : (
          <p className="mb-0 flex items-center gap-2 text-sm text-subtext0">
            <Loader2 size={15} className="animate-spin" />
            Loading...
          </p>
        )}
      </ModalShell>
    )
  }

  const card = billing.source === 'stripe'
  const facts: Array<[string, string]> = [
    ['Billing', sourceLabel(billing.source)],
    ['Cameras', seatsLine(billing.cameras_used, billing.camera_seats)],
  ]
  if (billing.source) {
    facts.push([
      'Paid through',
      formatInstantDay(billing.paid_through) || 'Open-ended',
    ])
  }
  if (billing.grace_ends_at) {
    facts.push([
      'Private cameras stop',
      formatInstantDay(billing.grace_ends_at),
    ])
  }
  if (billing.frozen_at) {
    facts.push(['Frozen on', formatInstantDay(billing.frozen_at)])
  }
  if (billing.hold_ends_at) {
    facts.push(['Photos held until', formatInstantDay(billing.hold_ends_at)])
  }
  if (billing.streams_stopped_at) {
    facts.push([
      'Streams stopped since',
      formatInstant(billing.streams_stopped_at),
    ])
  }
  if (billing.status && billing.status !== billing.state) {
    facts.push(['Recorded status', stateLabel(billing.status)])
  }

  return (
    <ModalShell title="Billing" onClose={onClose} wide>
      <div className="space-y-5" data-testid="account-billing">
        {/* ── Where it stands ── */}
        <div className="space-y-2">
          <div className="flex flex-wrap items-center gap-2">
            <p className="mb-0 font-display text-body font-semibold text-text">
              {account.personal ? 'Personal' : account.name}
            </p>
            <span className="mono-label">#{id}</span>
            <BillingStatePill state={billing.state} />
          </div>
          <p className="mb-0 text-sm text-text" data-testid="billing-sentence">
            {stateSentence(billing)}
          </p>
          {billing.override && (
            <p className="mb-0 text-sm text-subtext1">
              {overrideSentence(billing.override)}
              {billing.override.note ? ` Note: ${billing.override.note}` : ''}
            </p>
          )}
          <dl className="mb-0 grid grid-cols-[auto_1fr] gap-x-4 gap-y-1 text-sm">
            {facts.map(([k, v]) => (
              <div key={k} className="contents">
                <dt className="text-subtext0">{k}</dt>
                <dd className="mb-0 text-text">{v}</dd>
              </div>
            ))}
          </dl>
          {billing.over_seats ? (
            <p
              className="mb-0 text-xs text-live"
              data-testid="billing-over-seats"
            >
              Over seats. The customer is told: "
              {overSeatsText(billing.over_seats)}" It can add no camera and
              resume no private one. Nothing is deleted.
            </p>
          ) : (
            overSeats(billing.cameras_used, billing.camera_seats) && (
              <p className="mb-0 text-xs text-live">
                This account has more cameras than it pays for.
              </p>
            )
          )}
          {(billing.stripe_customer_id || billing.stripe_subscription_id) && (
            <p className="mono-label mb-0 break-all">
              {[billing.stripe_customer_id, billing.stripe_subscription_id]
                .filter(Boolean)
                .join(' · ')}
            </p>
          )}
        </div>

        {msg && <StatusBanner msg={msg} />}

        {/* ── Payments ── */}
        {card ? (
          <Section title="Payments">
            <p className="mb-0 text-sm text-subtext1">
              This account pays by card, so its state follows the subscription
              and is not changed here. Use the override below to hold it active
              or frozen.
            </p>
          </Section>
        ) : billing.source === 'invoice' ? (
          <Section title="Record payment">
            <ClearableDateField
              label="Paid through"
              value={payDay}
              onChange={setPayDay}
              hint={`The last day the payment covers; empty for open-ended. ${
                billing.state === 'active'
                  ? ''
                  : `Recording it puts ${name} back in service at once.`
              }`}
            />
            <div className="flex flex-wrap items-center gap-2">
              <Button
                size="sm"
                disabled={busy}
                onClick={() =>
                  void save(recordPaymentChange(payDay), 'Payment recorded.')
                }
              >
                Record payment
              </Button>
              {confirmStop ? (
                <>
                  <Button
                    size="sm"
                    variant="secondary"
                    disabled={busy}
                    onClick={() =>
                      void save(stopBillingChange(), 'Billing stopped.')
                    }
                  >
                    Yes, stop billing
                  </Button>
                  <Button
                    size="sm"
                    variant="ghost"
                    disabled={busy}
                    onClick={() => setConfirmStop(false)}
                  >
                    Cancel
                  </Button>
                </>
              ) : (
                <Button
                  size="sm"
                  variant="ghost"
                  disabled={busy}
                  onClick={() => setConfirmStop(true)}
                >
                  Stop billing
                </Button>
              )}
            </div>
            {confirmStop && (
              <p className="mb-0 text-xs text-subtext1">
                Stopping billing makes {name} "not billed": it is in service for
                as long as it exists, and its plan alone decides what it gets.
              </p>
            )}
          </Section>
        ) : (
          <Section title="Bill by invoice">
            <p className="mb-0 text-sm text-subtext1">
              This account is not billed here. Starting invoice billing makes it
              active; if the paid-through date passes it goes past due for 14
              days, then frozen.
            </p>
            <FormField
              label="Cameras paid for (optional)"
              type="number"
              value={seats}
              onChange={setSeats}
              placeholder="e.g. 4"
            />
            <ClearableDateField
              label="Paid through"
              value={payDay}
              onChange={setPayDay}
              hint="The last day the invoice covers; empty for an open-ended contract."
            />
            <Button size="sm" disabled={busy} onClick={startInvoice}>
              Start invoice billing
            </Button>
          </Section>
        )}

        {/* ── Override ── */}
        <Section title="Override">
          <SelectField
            label="Hold this account"
            options={OVERRIDE_OPTIONS}
            selectedValue={override.mode}
            onSelect={(v) =>
              setOverride({
                ...override,
                mode: v === 'active' || v === 'frozen' ? v : '',
              })
            }
          />
          {override.mode !== '' && (
            <>
              <ClearableDateField
                label="Until"
                value={override.until}
                onChange={(until) => setOverride({ ...override, until })}
                hint="The last day it applies; empty to hold until you clear it."
              />
              <FormField
                label="Note for other staff"
                value={override.note}
                onChange={(note) => setOverride({ ...override, note })}
                placeholder="Why"
              />
            </>
          )}
          <Button
            size="sm"
            variant="secondary"
            disabled={busy}
            onClick={() =>
              void save(
                overrideChange(override),
                override.mode === '' ? 'Override cleared.' : 'Override saved.',
              )
            }
          >
            Save override
          </Button>
        </Section>

        {/* ── Review ── */}
        <Section title="Review">
          <ToggleRow
            label="Review every camera"
            description="Everything this account adds waits for a review, even the private cameras and locations it pays for, which otherwise go live at once. What it already has is not changed."
            checked={billing.always_review}
            onChange={(on) =>
              void save(
                alwaysReviewChange(on),
                on
                  ? 'Everything this account adds is now reviewed.'
                  : 'Back to the usual review rule.',
              )
            }
          />
        </Section>

        {/* ── Ledger ── */}
        <Section title="History">
          {events === null ? (
            <p className="mb-0 text-sm text-subtext0">Loading...</p>
          ) : events.length === 0 ? (
            <p className="mb-0 text-sm text-subtext0">
              Nothing has happened to this account's billing yet.
            </p>
          ) : (
            <ul
              className="mb-0 max-h-56 list-none space-y-1.5 overflow-y-auto p-0"
              data-testid="billing-events"
            >
              {events.map((e) => (
                <li
                  key={e.event_id}
                  className="flex items-baseline justify-between gap-3 text-xs"
                >
                  <span className="min-w-0 text-text">{eventSentence(e)}</span>
                  <span className="shrink-0 text-right text-subtext0">
                    {eventActor(e)} &middot; {formatInstant(e.created_at)}
                  </span>
                </li>
              ))}
            </ul>
          )}
        </Section>

        <Button variant="secondary" onClick={onClose} className="w-full">
          Done
        </Button>
      </div>
    </ModalShell>
  )
}

function Section({
  title,
  children,
}: {
  title: string
  children: React.ReactNode
}) {
  return (
    <div className="space-y-3 rounded-lg border border-overlay0/60 px-3.5 py-3">
      <p className="mono-label mb-0">{title}</p>
      {children}
    </div>
  )
}
