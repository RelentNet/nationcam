import { useState } from 'react'
import { Link2 } from 'lucide-react'
import type { AccountRole, CreatedCustomer, Plan } from '@/lib/types'
import type { FormMsg } from '@/components/dashboardUi'
import {
  ClearableDateField,
  FormField,
  FormFooter,
  ModalShell,
  SelectField,
  ToggleRow,
} from '@/components/dashboardUi'
import Button from '@/components/Button'
import InviteLinkBox from '@/components/InviteLinkBox'
import { createCustomer } from '@/lib/api'
import { dateInputToInstant, formatInstantDay } from '@/lib/billing'
import { errorText } from '@/lib/v1/http'
import { useAuth } from '@/hooks/useAuth'

/* ════════════════════════════════════════════════
   New customer (DAN-627) — NationCam staff only.
   A customer sold by NationCam, set up in one call
   (POST /staff/accounts): the company's account, its
   plan, invoice billing, and the invitation for its
   first person. Staff never become a member; the
   customer joins through the link, which is shown here
   once and never stored.
   ════════════════════════════════════════════════ */

const ROLE_OPTIONS: Array<{ value: AccountRole; label: string }> = [
  { value: 'admin', label: 'Admin: manages the account and its people' },
  { value: 'viewer', label: 'Viewer: only watches' },
]

export default function NewCustomerDialog({
  plans,
  plansError,
  onCreated,
  onClose,
}: {
  plans: Array<Plan>
  plansError: string | null
  /** The account exists; the list behind the dialog can reload. */
  onCreated: () => void
  onClose: () => void
}) {
  const { getToken } = useAuth()
  const [name, setName] = useState('')
  const [plan, setPlan] = useState('')
  const [invoice, setInvoice] = useState(true)
  const [seats, setSeats] = useState('')
  const [paidThrough, setPaidThrough] = useState('')
  const [role, setRole] = useState<AccountRole>('admin')
  const [busy, setBusy] = useState(false)
  const [msg, setMsg] = useState<FormMsg>(null)
  const [created, setCreated] = useState<CreatedCustomer | null>(null)

  const submit = async (e: React.FormEvent) => {
    e.preventDefault()
    if (!name.trim()) {
      setMsg({ text: 'Company name is required.', ok: false })
      return
    }
    let cameraSeats: number | null = null
    if (invoice && seats.trim() !== '') {
      cameraSeats = Number(seats)
      if (!Number.isInteger(cameraSeats) || cameraSeats < 1) {
        setMsg({
          text: 'Cameras must be a whole number, 1 or more.',
          ok: false,
        })
        return
      }
    }
    setBusy(true)
    setMsg(null)
    try {
      const res = await createCustomer(
        {
          name,
          plan,
          invoice,
          camera_seats: cameraSeats,
          paid_through: invoice ? dateInputToInstant(paidThrough) : null,
          role,
        },
        await getToken(),
      )
      setCreated(res)
      onCreated()
    } catch (err) {
      setMsg({
        text: errorText(err, 'Failed to create the customer.'),
        ok: false,
      })
    } finally {
      setBusy(false)
    }
  }

  if (created) {
    const expires = formatInstantDay(created.invite_expires_at)
    return (
      <ModalShell title="Customer created" onClose={onClose}>
        <div className="space-y-3" data-testid="new-customer-invite">
          <div className="flex items-center gap-2">
            <Link2 size={16} className="text-accent" />
            <h3 className="mb-0 font-display text-body font-semibold text-text">
              Invite link for {created.account.name}
            </h3>
          </div>
          <InviteLinkBox token={created.invite_token} />
          <p className="mb-0 text-xs text-subtext1">
            Send this link to the customer. Whoever opens it and signs in joins
            as <span className="font-medium text-text">{role}</span> and is the
            account's first member. It works once
            {expires ? ` and expires ${expires}` : ''}. This link is shown only
            now: copy it before you close this box. If it is lost, an invite can
            be made again from the account's members.
          </p>
          <Button variant="secondary" onClick={onClose} className="w-full">
            Done
          </Button>
        </div>
      </ModalShell>
    )
  }

  return (
    <ModalShell title="New customer" onClose={onClose}>
      <form onSubmit={submit} className="space-y-4">
        <p className="mb-0 text-sm text-subtext1">
          Sets up a customer's account in one step and gives you the link to
          send them. You are not added to the account.
        </p>
        <FormField
          label="Company name"
          value={name}
          onChange={setName}
          placeholder="e.g. Harbour Build"
        />
        {plansError && (
          <p
            role="alert"
            className="mb-0 rounded-lg bg-live/10 px-3.5 py-2.5 text-sm text-live"
          >
            {plansError}
          </p>
        )}
        <SelectField
          label="Plan"
          options={[
            { value: '', label: 'No plan' },
            ...plans.map((p) => ({ value: p.id, label: p.name })),
          ]}
          selectedValue={plan}
          onSelect={(v) => setPlan(String(v))}
        />
        <ToggleRow
          label="Billed by invoice"
          description={
            invoice
              ? 'On. The account starts active; if a paid-through date passes it goes past due, then frozen.'
              : 'Off. The account is not billed here: its plan alone decides what it gets.'
          }
          checked={invoice}
          onChange={setInvoice}
        />
        {invoice && (
          <>
            <FormField
              label="Cameras paid for (optional)"
              type="number"
              value={seats}
              onChange={setSeats}
              placeholder="e.g. 4"
            />
            <ClearableDateField
              label="Paid through (optional)"
              value={paidThrough}
              onChange={setPaidThrough}
              hint="The last day the invoice covers. Empty for an open-ended contract that never lapses."
            />
          </>
        )}
        <SelectField
          label="First person's role"
          options={ROLE_OPTIONS}
          selectedValue={role}
          onSelect={(v) => setRole(v === 'viewer' ? 'viewer' : 'admin')}
        />
        <FormFooter msg={msg} submitting={busy} label="Create customer" />
      </form>
    </ModalShell>
  )
}
