import type {
  AccountBilling,
  AdminAccount,
  BillingEvent,
  BillingState,
  BillingSummary,
  MyAccount,
  OverSeats,
} from '@/lib/types'

/* ════════════════════════════════════════════════
   Billing (DAN-627), the words and the dates only.
   What a state gives an account is decided by the API
   (`plans.Resolve`); this file says a state in plain
   sentences for the customer's banner and billing page
   and for the staff dialog, works out the dates those
   screens show and send, and counts the staff list's
   filters. Nothing is decided here.
   ════════════════════════════════════════════════ */

/* ──── Dates ──── */

/** How to print a day. The time zone is left out on screen, so the viewer's
 *  own is used; tests pass one. */
export interface DayFormat {
  locale?: string
  timeZone?: string
}

/** An instant as a day in the viewer's time: "Mar 3, 2027". '' when it is
 *  not a date. */
export function formatInstantDay(
  iso: string | null | undefined,
  fmt: DayFormat = {},
): string {
  if (!iso) return ''
  const at = new Date(iso)
  if (Number.isNaN(at.getTime())) return ''
  return at.toLocaleDateString(fmt.locale ?? 'en-US', {
    timeZone: fmt.timeZone,
    year: 'numeric',
    month: 'short',
    day: 'numeric',
  })
}

/** An instant with its time, for the ledger: "Mar 3, 2027, 2:15 PM". */
export function formatInstant(
  iso: string | null | undefined,
  fmt: DayFormat = {},
): string {
  if (!iso) return ''
  const at = new Date(iso)
  if (Number.isNaN(at.getTime())) return ''
  return at.toLocaleString(fmt.locale ?? 'en-US', {
    timeZone: fmt.timeZone,
    year: 'numeric',
    month: 'short',
    day: 'numeric',
    hour: 'numeric',
    minute: '2-digit',
  })
}

const DAY_MS = 24 * 60 * 60 * 1000

/** Whole days from `now` until the instant, rounded up: 0 once it has
 *  passed, null when there is no date. */
export function daysUntil(
  iso: string | null | undefined,
  now: Date,
): number | null {
  if (!iso) return null
  const at = new Date(iso).getTime()
  if (Number.isNaN(at)) return null
  return Math.max(0, Math.ceil((at - now.getTime()) / DAY_MS))
}

function pad(n: number): string {
  return String(n).padStart(2, '0')
}

/** An instant as the value of a date input, in the viewer's own time
 *  (`YYYY-MM-DD`); '' when there is none. */
export function instantToDateInput(iso: string | null | undefined): string {
  if (!iso) return ''
  const at = new Date(iso)
  if (Number.isNaN(at.getTime())) return ''
  return `${at.getFullYear()}-${pad(at.getMonth() + 1)}-${pad(at.getDate())}`
}

/**
 * A date input's day as the instant it ends, in the viewer's own time:
 * "paid through March 31" means until the last second of March 31. Null when
 * the input is empty or not a date.
 */
export function dateInputToInstant(day: string): string | null {
  const m = /^(\d{4})-(\d{2})-(\d{2})$/.exec(day)
  if (!m) return null
  const at = new Date(Number(m[1]), Number(m[2]) - 1, Number(m[3]), 23, 59, 59)
  if (
    Number.isNaN(at.getTime()) ||
    at.getMonth() !== Number(m[2]) - 1 ||
    at.getDate() !== Number(m[3])
  ) {
    return null
  }
  return at.toISOString()
}

/** Whether a date input's day ends after `now`. */
export function isFutureDay(day: string, now: Date): boolean {
  const at = dateInputToInstant(day)
  return at !== null && new Date(at).getTime() > now.getTime()
}

/**
 * The day "Record payment" offers: one month after the day the account is
 * paid through, or after today when that day has passed or was never set.
 * A day that does not exist in the next month (Jan 31) becomes that month's
 * last day. `YYYY-MM-DD`, in the viewer's own time.
 */
export function nextPaidThrough(paidThrough: string | null, now: Date): string {
  let from = now
  if (paidThrough) {
    const at = new Date(paidThrough)
    if (!Number.isNaN(at.getTime()) && at.getTime() > now.getTime()) from = at
  }
  const year = from.getFullYear()
  const month = from.getMonth() + 1
  const lastDay = new Date(year, month + 1, 0).getDate()
  const next = new Date(year, month, Math.min(from.getDate(), lastDay))
  return `${next.getFullYear()}-${pad(next.getMonth() + 1)}-${pad(next.getDate())}`
}

/* ──── States in words ──── */

/** A state as a short label. */
export function stateLabel(state: BillingState): string {
  switch (state) {
    case 'active':
      return 'Paid'
    case 'past_due':
      return 'Past due'
    case 'frozen':
      return 'Frozen'
    case 'ended':
      return 'Ended'
    case 'unpaid':
      return 'Not paid yet'
    default:
      return 'Not billed'
  }
}

/** Whether a state is one a customer is shown anything about. An exempt
 *  account (every account from before billing) sees no billing at all. */
export function isBilled(state: BillingState): boolean {
  return state !== 'exempt' && state !== 'unknown'
}

/** The state in a sentence or two, for the billing page and the staff
 *  dialog. */
export function stateSentence(
  b: Pick<BillingSummary, 'state' | 'grace_ends_at' | 'hold_ends_at'>,
  fmt: DayFormat = {},
): string {
  const grace = formatInstantDay(b.grace_ends_at, fmt)
  const hold = formatInstantDay(b.hold_ends_at, fmt)
  switch (b.state) {
    case 'active':
      return 'This account is paid up. Everything is working.'
    case 'past_due':
      return grace
        ? `Payment is overdue. Everything keeps working until ${grace}; after that, private cameras stop until the bill is paid.`
        : 'Payment is overdue. Private cameras stop if the bill stays unpaid.'
    case 'frozen':
      return hold
        ? `This account is frozen. Private cameras cannot be watched and are not being photographed. Nothing has been deleted: every photo is kept until ${hold}, and paying the bill brings everything back.`
        : 'This account is frozen. Private cameras cannot be watched and are not being photographed. Nothing has been deleted, and paying the bill brings everything back.'
    case 'ended':
      return 'This account has ended. Private cameras are off, and photos are now kept for 14 days, then one a day for a year.'
    case 'unpaid':
      return 'This account has not been paid for yet. Private cameras are off.'
    default:
      return 'This account is not billed here.'
  }
}

/* ──── The customer's banner ──── */

export interface BillingWarning {
  account_id: number
  kind: 'past_due' | 'frozen' | 'ended' | 'over_seats'
  /** The warning, with the account's name in front when the viewer belongs
   *  to more than one account. */
  text: string
}

function warningText(
  b: BillingSummary,
  fmt: DayFormat,
): { kind: BillingWarning['kind']; text: string } | null {
  switch (b.state) {
    case 'past_due': {
      const day = formatInstantDay(b.grace_ends_at, fmt)
      return {
        kind: 'past_due',
        text: day
          ? `Payment is overdue. Private cameras stop on ${day}.`
          : 'Payment is overdue.',
      }
    }
    case 'frozen': {
      const day = formatInstantDay(b.hold_ends_at, fmt)
      return {
        kind: 'frozen',
        text: day
          ? `This account is frozen. Photos are kept until ${day}.`
          : 'This account is frozen.',
      }
    }
    case 'ended':
      return {
        kind: 'ended',
        text: 'This account has ended. Its private cameras are off.',
      }
    default:
      return null
  }
}

/**
 * What an account over its seats is told: the API's own sentence ("You are
 * paying for 2 cameras and have 3. Remove cameras or add seats."), then the
 * day its newest cameras stop once the grace is counting.
 */
export function overSeatsText(
  o: Pick<OverSeats, 'seats' | 'cameras' | 'message' | 'stops_at'>,
  fmt: DayFormat = {},
): string {
  const said =
    o.message ||
    `You are paying for ${o.seats} camera${o.seats === 1 ? '' : 's'} and have ${o.cameras}. Remove cameras or add seats.`
  const day = formatInstantDay(o.stops_at, fmt)
  return day
    ? `${said} The newest cameras beyond what you pay for stop on ${day}.`
    : said
}

/**
 * The warnings to show a viewer: one for each of their accounts that is past
 * due, frozen or ended, frozen and ended first, and one for each that has
 * more private cameras than it pays for (its admins only: the API tells
 * nobody else). None for an exempt, unpaid
 * or paid-up account, so an account nobody bills changes nothing on screen.
 * `only` narrows it to one account (the camera page).
 */
export function billingWarnings(
  accounts: Array<
    Pick<MyAccount, 'account_id' | 'name' | 'personal' | 'billing'>
  >,
  fmt: DayFormat = {},
  only?: number | null,
): Array<BillingWarning> {
  const named = accounts.length > 1
  const out: Array<BillingWarning> = []
  for (const a of accounts) {
    if (only !== undefined && only !== null && a.account_id !== only) continue
    const name = a.personal ? 'Personal' : a.name
    const found = [warningText(a.billing, fmt)]
    if (a.billing.over_seats) {
      found.push({
        kind: 'over_seats',
        text: overSeatsText(a.billing.over_seats, fmt),
      })
    }
    for (const w of found) {
      if (!w) continue
      out.push({
        account_id: a.account_id,
        kind: w.kind,
        text: named ? `${name}: ${w.text}` : w.text,
      })
    }
  }
  const rank = { frozen: 0, ended: 0, past_due: 1, over_seats: 2 }
  return out.sort((x, y) => rank[x.kind] - rank[y.kind])
}

/* ──── Cameras used of paid ──── */

/** "3 of 4 cameras", or "3 cameras" when no number is paid for. */
export function seatsLine(used: number | null, seats: number | null): string {
  const n = used ?? 0
  if (seats === null) return `${n} camera${n === 1 ? '' : 's'}`
  return `${n} of ${seats} camera${seats === 1 ? '' : 's'}`
}

/** Whether the account has more cameras than it pays for. */
export function overSeats(used: number | null, seats: number | null): boolean {
  return seats !== null && (used ?? 0) > seats
}

/** How the account is billed, in words. */
export function sourceLabel(source: AccountBilling['source']): string {
  switch (source) {
    case 'invoice':
      return 'Billed by invoice'
    case 'stripe':
      return 'Billed by card'
    default:
      return 'Not billed'
  }
}

/* ──── The staff list ──── */

export type BillingFilter =
  'all' | 'past_due' | 'frozen' | 'hold_ending' | 'over_seats'

export const BILLING_FILTERS: Array<{ value: BillingFilter; label: string }> = [
  { value: 'all', label: 'All' },
  { value: 'past_due', label: 'Past due' },
  { value: 'frozen', label: 'Frozen' },
  { value: 'hold_ending', label: 'Hold ending' },
  { value: 'over_seats', label: 'Over seats' },
]

/** Staff are warned this many days before a frozen account's hold ends,
 *  the same window as the API's "hold ending" notice. */
export const HOLD_ENDING_DAYS = 14

type Billed = Pick<AdminAccount, 'billing_state' | 'hold_ends_at'> &
  Partial<
    Pick<
      AdminAccount,
      'over_seats' | 'seat_cameras' | 'camera_seats' | 'over_seats_since'
    >
  >

/** "Over seats: 3 of 2", for the staff list. '' when within its seats. */
export function overSeatsColumn(a: Billed): string {
  if (!a.over_seats) return ''
  return a.camera_seats === null || a.camera_seats === undefined
    ? 'Over seats'
    : `Over seats: ${a.seat_cameras ?? 0} of ${a.camera_seats}`
}

/** A frozen account whose hold ends within 14 days: after it, its photos
 *  fall to the standard rule. */
export function holdEnding(a: Billed, now: Date): boolean {
  if (a.billing_state !== 'frozen') return false
  const days = daysUntil(a.hold_ends_at, now)
  return days !== null && days <= HOLD_ENDING_DAYS
}

export function matchesBillingFilter(
  a: Billed,
  filter: BillingFilter,
  now: Date,
): boolean {
  switch (filter) {
    case 'past_due':
      return a.billing_state === 'past_due'
    case 'frozen':
      return a.billing_state === 'frozen'
    case 'hold_ending':
      return holdEnding(a, now)
    case 'over_seats':
      return a.over_seats === true
    default:
      return true
  }
}

/** How many accounts each filter shows. */
export function billingFilterCounts(
  accounts: Array<Billed>,
  now: Date,
): Record<BillingFilter, number> {
  const out: Record<BillingFilter, number> = {
    all: accounts.length,
    past_due: 0,
    frozen: 0,
    hold_ending: 0,
    over_seats: 0,
  }
  for (const a of accounts) {
    if (a.over_seats) out.over_seats++
    if (a.billing_state === 'past_due') out.past_due++
    if (a.billing_state === 'frozen') out.frozen++
    if (holdEnding(a, now)) out.hold_ending++
  }
  return out
}

/** The State column: the state, with the date that matters next. */
export function stateColumn(
  a: Pick<
    AdminAccount,
    'billing_state' | 'paid_through' | 'grace_ends_at' | 'hold_ends_at'
  >,
  fmt: DayFormat = {},
): { label: string; detail: string } {
  const label = stateLabel(a.billing_state)
  switch (a.billing_state) {
    case 'active': {
      const day = formatInstantDay(a.paid_through, fmt)
      return { label, detail: day ? `Paid through ${day}` : 'Open-ended' }
    }
    case 'past_due': {
      const day = formatInstantDay(a.grace_ends_at, fmt)
      return { label, detail: day ? `Cameras stop ${day}` : '' }
    }
    case 'frozen': {
      const day = formatInstantDay(a.hold_ends_at, fmt)
      return { label, detail: day ? `Photos held until ${day}` : '' }
    }
    default:
      return { label, detail: '' }
  }
}

/* ──── What the staff dialog sends ──── */

/** The body fields of `PATCH /staff/accounts/{id}/billing` the dialog uses.
 *  A field left out is left alone; null clears. */
export interface BillingChange {
  source?: 'invoice' | null
  status?: Exclude<BillingState, 'unknown'>
  camera_seats?: number | null
  paid_through?: string | null
  override?: {
    mode: 'active' | 'frozen' | null
    until?: string | null
    note?: string
  }
  /** Review everything the account adds, whatever it pays for. */
  always_review?: boolean
}

/** Turn "review every camera" on or off for an account. */
export function alwaysReviewChange(on: boolean): BillingChange {
  return { always_review: on }
}

/** Start billing an account by invoice: active from now. */
export function startInvoiceChange(
  seats: number | null,
  paidThroughDay: string,
): BillingChange {
  return {
    source: 'invoice',
    status: 'active',
    ...(seats !== null ? { camera_seats: seats } : {}),
    paid_through: dateInputToInstant(paidThroughDay),
  }
}

/** Record a payment: the account is paid through the end of that day, or
 *  open-ended when the day is empty. A lapsed account is back in service. */
export function recordPaymentChange(paidThroughDay: string): BillingChange {
  return { paid_through: dateInputToInstant(paidThroughDay) }
}

/** Stop billing: the account goes back to not being billed here, and its
 *  plan alone decides what it gets. */
export function stopBillingChange(): BillingChange {
  return { status: 'exempt', source: null, paid_through: null }
}

/** What the override form holds. '' = no override. */
export interface OverrideDraft {
  mode: '' | 'active' | 'frozen'
  /** `YYYY-MM-DD`, or '' for "until cleared". */
  until: string
  note: string
}

export function overrideDraft(o: AccountBilling['override']): OverrideDraft {
  return {
    mode: o?.mode ?? '',
    until: instantToDateInput(o?.until),
    note: o?.note ?? '',
  }
}

/** The override as the API takes it: `mode: null` clears it with its date
 *  and note. */
export function overrideChange(draft: OverrideDraft): BillingChange {
  if (draft.mode === '') return { override: { mode: null } }
  return {
    override: {
      mode: draft.mode,
      until: dateInputToInstant(draft.until),
      note: draft.note.trim(),
    },
  }
}

/** The override in words, for the dialog and the customer's page. */
export function overrideSentence(
  o: AccountBilling['override'],
  fmt: DayFormat = {},
): string {
  if (!o) return ''
  const until = formatInstantDay(o.until, fmt)
  const tail = until ? ` until ${until}` : ' until NationCam changes it'
  return o.mode === 'active'
    ? `NationCam is keeping this account active${tail}.`
    : `NationCam has frozen this account${tail}.`
}

/* ──── The ledger ──── */

function detailDay(
  detail: Record<string, unknown>,
  key: string,
  fmt: DayFormat,
) {
  const v = detail[key]
  return typeof v === 'string' ? formatInstantDay(v, fmt) : ''
}

/** One ledger row as a sentence. */
export function eventSentence(e: BillingEvent, fmt: DayFormat = {}): string {
  const d = e.detail
  if (e.kind === 'state.changed') {
    const from = stateLabel(e.from_status as BillingState)
    const to = stateLabel(e.to_status as BillingState)
    return `${from} → ${to}`
  }
  if (e.kind === 'override.set') {
    if (d.mode !== 'active' && d.mode !== 'frozen') return 'Override cleared'
    const until = detailDay(d, 'until', fmt)
    const what = d.mode === 'active' ? 'Held active' : 'Held frozen'
    return until ? `${what} until ${until}` : what
  }
  if (e.kind === 'billing.updated') {
    const parts: Array<string> = []
    if ('paid_through' in d) {
      const day = detailDay(d, 'paid_through', fmt)
      parts.push(day ? `paid through ${day}` : 'made open-ended')
    }
    if ('camera_seats' in d) {
      parts.push(
        typeof d.camera_seats === 'number'
          ? `${d.camera_seats} camera${d.camera_seats === 1 ? '' : 's'} paid for`
          : 'cameras paid for cleared',
      )
    }
    if ('source' in d) {
      parts.push(
        d.source === 'invoice' ? 'billed by invoice' : 'no longer billed',
      )
    }
    if ('grace_ends_at' in d) {
      const day = detailDay(d, 'grace_ends_at', fmt)
      if (day) parts.push(`grace until ${day}`)
    }
    if ('hold_ends_at' in d) {
      const day = detailDay(d, 'hold_ends_at', fmt)
      if (day) parts.push(`hold until ${day}`)
    }
    if ('always_review' in d) {
      parts.push(
        d.always_review === true
          ? 'everything it adds is reviewed'
          : 'back to the usual review rule',
      )
    }
    return parts.length > 0 ? `Updated: ${parts.join(', ')}` : 'Updated'
  }
  if (e.kind === 'seats.over') {
    const counts =
      typeof d.cameras === 'number' && typeof d.camera_seats === 'number'
        ? `: ${d.cameras} private cameras, ${d.camera_seats} paid for`
        : ''
    const day = detailDay(d, 'stops_at', fmt)
    return `Over its seats${counts}${day ? `. The newest stop on ${day}` : ''}`
  }
  if (e.kind === 'seats.within') return 'Back within its seats'
  if (e.kind.startsWith('notice.')) {
    const words: Record<string, string> = {
      payment_failed: 'payment failed',
      grace_ending: 'private cameras are about to stop',
      frozen: 'the account was frozen',
      hold_ending: 'the photo hold is about to end',
      reactivated: 'the account is back in service',
      welcome: 'welcome',
      over_seats: 'more cameras than it pays for',
    }
    const kind = e.kind.slice('notice.'.length)
    return `Notice: ${words[kind] ?? kind}`
  }
  return e.kind
}

/** Who wrote a ledger row. */
export function eventActor(e: BillingEvent): string {
  switch (e.provider) {
    case 'job':
      return 'Hourly job'
    case 'stripe':
      return 'Card payments'
    default:
      return e.actor || 'Staff'
  }
}
