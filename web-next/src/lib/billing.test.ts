import { describe, expect, it } from 'vitest'
import type {
  AccountBilling,
  AdminAccount,
  BillingEvent,
  BillingState,
  BillingSummary,
  MyAccount,
} from '@/lib/types'
import {
  BILLING_FILTERS,
  alwaysReviewChange,
  billingFilterCounts,
  billingWarnings,
  dateInputToInstant,
  daysUntil,
  eventActor,
  eventSentence,
  formatInstant,
  formatInstantDay,
  holdEnding,
  instantToDateInput,
  isBilled,
  isFutureDay,
  matchesBillingFilter,
  nextPaidThrough,
  overSeats,
  overSeatsColumn,
  overSeatsText,
  overrideChange,
  overrideDraft,
  overrideSentence,
  recordPaymentChange,
  seatsLine,
  sourceLabel,
  startInvoiceChange,
  stateColumn,
  stateLabel,
  stateSentence,
  stopBillingChange,
} from '@/lib/billing'

const UTC = { timeZone: 'UTC' }
const NOW = new Date('2027-03-01T12:00:00Z')

function summary(
  state: BillingState,
  dates: Partial<BillingSummary> = {},
): BillingSummary {
  return {
    state,
    grace_ends_at: null,
    hold_ends_at: null,
    over_seats: null,
    ...dates,
  }
}

function mine(
  id: number,
  name: string,
  billing: BillingSummary,
  personal = false,
): Pick<MyAccount, 'account_id' | 'name' | 'personal' | 'billing'> {
  return { account_id: id, name, personal, billing }
}

describe('dates', () => {
  it('prints an instant as a day, in the zone asked for', () => {
    expect(formatInstantDay('2027-03-03T18:00:00Z', UTC)).toBe('Mar 3, 2027')
    // The same instant is the next day in Tokyo: the day is the viewer's.
    expect(
      formatInstantDay('2027-03-03T18:00:00Z', { timeZone: 'Asia/Tokyo' }),
    ).toBe('Mar 4, 2027')
    expect(formatInstant('2027-03-03T18:05:00Z', UTC)).toBe(
      'Mar 3, 2027, 6:05 PM',
    )
  })

  it('prints nothing for a missing or broken date', () => {
    for (const v of [null, undefined, '', 'soon']) {
      expect(formatInstantDay(v, UTC)).toBe('')
      expect(formatInstant(v, UTC)).toBe('')
    }
  })

  it('counts whole days until an instant, never below zero', () => {
    expect(daysUntil('2027-03-15T12:00:00Z', NOW)).toBe(14)
    expect(daysUntil('2027-03-15T12:00:01Z', NOW)).toBe(15)
    expect(daysUntil('2027-03-01T13:00:00Z', NOW)).toBe(1)
    expect(daysUntil('2027-03-01T12:00:00Z', NOW)).toBe(0)
    expect(daysUntil('2027-02-01T12:00:00Z', NOW)).toBe(0)
    expect(daysUntil(null, NOW)).toBeNull()
    expect(daysUntil('never', NOW)).toBeNull()
  })

  it('reads a date input as the end of that day, in the viewer’s time', () => {
    const iso = dateInputToInstant('2027-03-31')
    expect(iso).not.toBeNull()
    const at = new Date(iso as string)
    expect([at.getFullYear(), at.getMonth(), at.getDate()]).toEqual([
      2027, 2, 31,
    ])
    expect([at.getHours(), at.getMinutes(), at.getSeconds()]).toEqual([
      23, 59, 59,
    ])
    // And back: the input shows the day that was picked.
    expect(instantToDateInput(iso)).toBe('2027-03-31')
  })

  it('refuses an empty, malformed or impossible day', () => {
    for (const v of [
      '',
      '31/03/2027',
      '2027-3-1',
      '2027-02-30',
      '2027-13-01',
    ]) {
      expect(dateInputToInstant(v)).toBeNull()
    }
    expect(instantToDateInput(null)).toBe('')
    expect(instantToDateInput('nope')).toBe('')
  })

  it('knows a day that has not ended yet from one that has', () => {
    const now = new Date(2027, 2, 1, 12, 0, 0)
    expect(isFutureDay('2027-03-01', now)).toBe(true) // today still counts
    expect(isFutureDay('2027-03-02', now)).toBe(true)
    expect(isFutureDay('2027-02-28', now)).toBe(false)
    expect(isFutureDay('', now)).toBe(false)
  })

  it('offers the next paid-through day one month on', () => {
    const now = new Date(2027, 2, 10, 9, 0, 0)
    // Paid through a later day: a month after that day.
    expect(
      nextPaidThrough(new Date(2027, 2, 31, 23, 59, 59).toISOString(), now),
    ).toBe('2027-04-30')
    expect(
      nextPaidThrough(new Date(2027, 3, 15, 23, 59, 59).toISOString(), now),
    ).toBe('2027-05-15')
    // Lapsed, or never set: a month from today.
    expect(
      nextPaidThrough(new Date(2027, 0, 5, 23, 59, 59).toISOString(), now),
    ).toBe('2027-04-10')
    expect(nextPaidThrough(null, now)).toBe('2027-04-10')
    expect(nextPaidThrough('junk', now)).toBe('2027-04-10')
    // Month ends and the year's end.
    expect(nextPaidThrough(null, new Date(2027, 0, 31, 9))).toBe('2027-02-28')
    expect(nextPaidThrough(null, new Date(2028, 0, 31, 9))).toBe('2028-02-29')
    expect(nextPaidThrough(null, new Date(2027, 11, 15, 9))).toBe('2028-01-15')
  })
})

describe('states in words', () => {
  it('labels every state', () => {
    const labels: Record<BillingState, string> = {
      exempt: 'Not billed',
      unknown: 'Not billed',
      unpaid: 'Not paid yet',
      active: 'Paid',
      past_due: 'Past due',
      frozen: 'Frozen',
      ended: 'Ended',
    }
    for (const [state, label] of Object.entries(labels)) {
      expect(stateLabel(state as BillingState)).toBe(label)
    }
  })

  it('treats exempt and unknown as not billed', () => {
    expect(isBilled('exempt')).toBe(false)
    expect(isBilled('unknown')).toBe(false)
    for (const s of ['unpaid', 'active', 'past_due', 'frozen', 'ended']) {
      expect(isBilled(s as BillingState)).toBe(true)
    }
  })

  it('says each state in a sentence, with its date', () => {
    expect(stateSentence(summary('active'), UTC)).toBe(
      'This account is paid up. Everything is working.',
    )
    expect(
      stateSentence(
        summary('past_due', { grace_ends_at: '2027-03-03T12:00:00Z' }),
        UTC,
      ),
    ).toBe(
      'Payment is overdue. Everything keeps working until Mar 3, 2027; after that, private cameras stop until the bill is paid.',
    )
    expect(
      stateSentence(
        summary('frozen', { hold_ends_at: '2027-06-01T12:00:00Z' }),
        UTC,
      ),
    ).toContain('every photo is kept until Jun 1, 2027')
    expect(stateSentence(summary('ended'), UTC)).toContain('has ended')
    expect(stateSentence(summary('unpaid'), UTC)).toContain('not been paid')
    expect(stateSentence(summary('exempt'), UTC)).toBe(
      'This account is not billed here.',
    )
    expect(stateSentence(summary('unknown'), UTC)).toBe(
      'This account is not billed here.',
    )
  })

  it('still makes sense when the date is missing', () => {
    expect(stateSentence(summary('past_due'), UTC)).toBe(
      'Payment is overdue. Private cameras stop if the bill stays unpaid.',
    )
    expect(stateSentence(summary('frozen'), UTC)).not.toContain('until')
  })
})

describe('the customer’s banner', () => {
  it('shows nothing for accounts that are exempt, unpaid, paid or unknown', () => {
    for (const s of ['exempt', 'unknown', 'active', 'unpaid']) {
      expect(
        billingWarnings([mine(1, 'A', summary(s as BillingState))], UTC),
      ).toEqual([])
    }
    expect(billingWarnings([], UTC)).toEqual([])
  })

  it('warns that payment is overdue, with the day cameras stop', () => {
    expect(
      billingWarnings(
        [
          mine(
            4,
            'Harbour Build',
            summary('past_due', { grace_ends_at: '2027-03-03T18:00:00Z' }),
          ),
        ],
        UTC,
      ),
    ).toEqual([
      {
        account_id: 4,
        kind: 'past_due',
        text: 'Payment is overdue. Private cameras stop on Mar 3, 2027.',
      },
    ])
  })

  it('warns that an account is frozen, with the day photos are kept until', () => {
    expect(
      billingWarnings(
        [
          mine(
            4,
            'Harbour Build',
            summary('frozen', { hold_ends_at: '2027-06-01T12:00:00Z' }),
          ),
        ],
        UTC,
      )[0].text,
    ).toBe('This account is frozen. Photos are kept until Jun 1, 2027.')
  })

  it('leaves the date out when there is none', () => {
    expect(
      billingWarnings([mine(1, 'A', summary('past_due'))], UTC)[0].text,
    ).toBe('Payment is overdue.')
    expect(
      billingWarnings([mine(1, 'A', summary('frozen'))], UTC)[0].text,
    ).toBe('This account is frozen.')
    expect(billingWarnings([mine(1, 'A', summary('ended'))], UTC)[0]).toEqual({
      account_id: 1,
      kind: 'ended',
      text: 'This account has ended. Its private cameras are off.',
    })
  })

  it('names the account when the viewer has several, frozen ones first', () => {
    const got = billingWarnings(
      [
        mine(1, 'Mine', summary('exempt'), true),
        mine(
          2,
          'Docks',
          summary('past_due', { grace_ends_at: '2027-03-03T12:00:00Z' }),
        ),
        mine(3, 'Harbour', summary('frozen')),
      ],
      UTC,
    )
    expect(got.map((w) => [w.account_id, w.text])).toEqual([
      [3, 'Harbour: This account is frozen.'],
      [2, 'Docks: Payment is overdue. Private cameras stop on Mar 3, 2027.'],
    ])
    expect(
      billingWarnings(
        [
          mine(1, 'x', summary('frozen'), true),
          mine(2, 'Docks', summary('active')),
        ],
        UTC,
      )[0].text,
    ).toBe('Personal: This account is frozen.')
  })

  it('narrows to one account for the camera page', () => {
    const accounts = [
      mine(2, 'Docks', summary('past_due')),
      mine(3, 'Harbour', summary('frozen')),
    ]
    expect(billingWarnings(accounts, UTC, 3).map((w) => w.account_id)).toEqual([
      3,
    ])
    expect(billingWarnings(accounts, UTC, 99)).toEqual([])
    // No account to narrow to: every warning.
    expect(billingWarnings(accounts, UTC, null)).toHaveLength(2)
  })

  const MESSAGE =
    'You are paying for 2 cameras and have 3. Remove cameras or add seats.'
  const over = { seats: 2, cameras: 3, message: MESSAGE }

  it('warns an account over its seats, in the API’s words', () => {
    const a = mine(
      4,
      'Docks',
      summary('active', {
        over_seats: { ...over, since: null, stops_at: null },
      }),
    )
    expect(billingWarnings([a], UTC)).toEqual([
      { account_id: 4, kind: 'over_seats', text: MESSAGE },
    ])
  })

  it('says when the newest cameras stop, once the grace is counting', () => {
    expect(
      overSeatsText({ ...over, stops_at: '2027-03-15T12:00:00Z' }, UTC),
    ).toBe(
      `${MESSAGE} The newest cameras beyond what you pay for stop on Mar 15, 2027.`,
    )
    expect(overSeatsText({ ...over, stops_at: null }, UTC)).toBe(MESSAGE)
    // An answer with no sentence still says the two numbers.
    expect(
      overSeatsText({ seats: 1, cameras: 2, message: '', stops_at: null }, UTC),
    ).toBe(
      'You are paying for 1 camera and have 2. Remove cameras or add seats.',
    )
  })

  it('keeps a payment warning and the seats warning apart, payment first', () => {
    const accounts = [
      mine(
        4,
        'Docks',
        summary('active', {
          over_seats: { ...over, since: null, stops_at: null },
        }),
      ),
      mine(
        5,
        'Harbour',
        summary('past_due', {
          grace_ends_at: '2027-03-03T18:00:00Z',
          over_seats: { ...over, since: null, stops_at: null },
        }),
      ),
    ]
    expect(
      billingWarnings(accounts, UTC).map((w) => [w.account_id, w.kind]),
    ).toEqual([
      [5, 'past_due'],
      [4, 'over_seats'],
      [5, 'over_seats'],
    ])
    expect(billingWarnings(accounts, UTC)[1].text).toBe(`Docks: ${MESSAGE}`)
    // An account within its seats says nothing about them.
    expect(billingWarnings([mine(6, 'Quiet', summary('active'))], UTC)).toEqual(
      [],
    )
  })
})

describe('cameras used of paid', () => {
  it('writes the line', () => {
    expect(seatsLine(3, 4)).toBe('3 of 4 cameras')
    expect(seatsLine(1, 1)).toBe('1 of 1 camera')
    expect(seatsLine(0, 4)).toBe('0 of 4 cameras')
    expect(seatsLine(3, null)).toBe('3 cameras')
    expect(seatsLine(1, null)).toBe('1 camera')
    expect(seatsLine(null, null)).toBe('0 cameras')
  })

  it('knows when an account has more cameras than it pays for', () => {
    expect(overSeats(5, 4)).toBe(true)
    expect(overSeats(4, 4)).toBe(false)
    expect(overSeats(9, null)).toBe(false)
    expect(overSeats(null, 4)).toBe(false)
  })

  it('names how the account is billed', () => {
    expect(sourceLabel('invoice')).toBe('Billed by invoice')
    expect(sourceLabel('stripe')).toBe('Billed by card')
    expect(sourceLabel(null)).toBe('Not billed')
  })
})

describe('the staff list', () => {
  type Row = Pick<
    AdminAccount,
    'billing_state' | 'paid_through' | 'grace_ends_at' | 'hold_ends_at'
  > &
    Partial<Pick<AdminAccount, 'over_seats' | 'camera_seats' | 'seat_cameras'>>
  const row = (billing_state: BillingState, dates: Partial<Row> = {}): Row => ({
    billing_state,
    paid_through: null,
    grace_ends_at: null,
    hold_ends_at: null,
    ...dates,
  })
  const rows = [
    row('exempt'),
    row('active', { paid_through: '2027-03-31T23:59:59Z' }),
    row('past_due', { grace_ends_at: '2027-03-10T12:00:00Z' }),
    row('frozen', { hold_ends_at: '2027-03-15T12:00:00Z' }), // 14 days: ending
    row('frozen', { hold_ends_at: '2027-03-15T12:00:01Z' }), // 15 days: not yet
    row('frozen', { hold_ends_at: '2027-02-20T12:00:00Z' }), // overdue for the job
    row('ended', { hold_ends_at: '2027-02-01T12:00:00Z' }),
  ]

  it('offers All, Past due, Frozen, Hold ending and Over seats', () => {
    expect(BILLING_FILTERS.map((f) => f.label)).toEqual([
      'All',
      'Past due',
      'Frozen',
      'Hold ending',
      'Over seats',
    ])
  })

  it('finds the accounts over their seats, whatever their state', () => {
    const over = [
      row('active', { over_seats: true, camera_seats: 2, seat_cameras: 3 }),
      row('past_due', { over_seats: true, camera_seats: 1, seat_cameras: 4 }),
      row('active', { camera_seats: 2, seat_cameras: 2 }),
      row('exempt'),
    ]
    expect(over.map((r) => matchesBillingFilter(r, 'over_seats', NOW))).toEqual(
      [true, true, false, false],
    )
    expect(billingFilterCounts(over, NOW).over_seats).toBe(2)
    expect(over.map(overSeatsColumn)).toEqual([
      'Over seats: 3 of 2',
      'Over seats: 4 of 1',
      '',
      '',
    ])
    // The other filters are not moved by it.
    expect(billingFilterCounts(over, NOW)).toMatchObject({
      all: 4,
      past_due: 1,
      frozen: 0,
      hold_ending: 0,
    })
  })

  it('finds a hold that ends within 14 days, on frozen accounts only', () => {
    expect(rows.map((r) => holdEnding(r, NOW))).toEqual([
      false,
      false,
      false,
      true,
      false,
      true,
      false,
    ])
    expect(holdEnding(row('frozen'), NOW)).toBe(false)
  })

  it('filters and counts by the same rule', () => {
    const counts = billingFilterCounts(rows, NOW)
    expect(counts).toEqual({
      all: 7,
      past_due: 1,
      frozen: 3,
      hold_ending: 2,
      over_seats: 0,
    })
    for (const f of BILLING_FILTERS) {
      expect(
        rows.filter((r) => matchesBillingFilter(r, f.value, NOW)),
      ).toHaveLength(counts[f.value])
    }
    expect(billingFilterCounts([], NOW)).toEqual({
      all: 0,
      past_due: 0,
      frozen: 0,
      hold_ending: 0,
      over_seats: 0,
    })
  })

  it('fills the State column with the date that matters next', () => {
    expect(rows.slice(0, 4).map((r) => stateColumn(r, UTC))).toEqual([
      { label: 'Not billed', detail: '' },
      { label: 'Paid', detail: 'Paid through Mar 31, 2027' },
      { label: 'Past due', detail: 'Cameras stop Mar 10, 2027' },
      { label: 'Frozen', detail: 'Photos held until Mar 15, 2027' },
    ])
    expect(stateColumn(row('active'), UTC).detail).toBe('Open-ended')
    expect(stateColumn(row('ended'), UTC)).toEqual({
      label: 'Ended',
      detail: '',
    })
  })
})

describe('what the staff dialog sends', () => {
  const day = '2027-04-30'
  const instant = dateInputToInstant(day)

  it('starts invoice billing as active', () => {
    expect(startInvoiceChange(4, day)).toEqual({
      source: 'invoice',
      status: 'active',
      camera_seats: 4,
      paid_through: instant,
    })
    // No seats: left alone. No day: open-ended.
    expect(startInvoiceChange(null, '')).toEqual({
      source: 'invoice',
      status: 'active',
      paid_through: null,
    })
  })

  it('records a payment by moving paid-through only', () => {
    expect(recordPaymentChange(day)).toEqual({ paid_through: instant })
    expect(recordPaymentChange('')).toEqual({ paid_through: null })
  })

  it('turns "review every camera" on and off, touching nothing else', () => {
    expect(alwaysReviewChange(true)).toEqual({ always_review: true })
    expect(alwaysReviewChange(false)).toEqual({ always_review: false })
  })

  it('stops billing by going back to exempt with no source', () => {
    expect(stopBillingChange()).toEqual({
      status: 'exempt',
      source: null,
      paid_through: null,
    })
  })

  it('reads an override into the form and writes it back', () => {
    expect(overrideDraft(null)).toEqual({ mode: '', until: '', note: '' })
    const draft = overrideDraft({
      mode: 'active',
      until: instant,
      note: 'Cheque in the post',
    })
    expect(draft).toEqual({
      mode: 'active',
      until: day,
      note: 'Cheque in the post',
    })
    expect(overrideChange(draft)).toEqual({
      override: { mode: 'active', until: instant, note: 'Cheque in the post' },
    })
    expect(
      overrideChange({ mode: 'frozen', until: '', note: '  Chargeback ' }),
    ).toEqual({ override: { mode: 'frozen', until: null, note: 'Chargeback' } })
    // Clearing sends the mode alone: the API drops the date and the note.
    expect(overrideChange({ mode: '', until: day, note: 'x' })).toEqual({
      override: { mode: null },
    })
  })

  it('says an override in words', () => {
    const o = (
      mode: 'active' | 'frozen',
      until: string | null,
    ): AccountBilling['override'] => ({ mode, until, note: '' })
    expect(overrideSentence(null, UTC)).toBe('')
    expect(overrideSentence(o('active', '2027-04-01T12:00:00Z'), UTC)).toBe(
      'NationCam is keeping this account active until Apr 1, 2027.',
    )
    expect(overrideSentence(o('frozen', null), UTC)).toBe(
      'NationCam has frozen this account until NationCam changes it.',
    )
  })
})

describe('the ledger', () => {
  const event = (over: Partial<BillingEvent>): BillingEvent => ({
    event_id: 1,
    provider: 'staff',
    kind: 'state.changed',
    from_status: '',
    to_status: '',
    detail: {},
    actor: 'user-1',
    created_at: '2027-03-01T12:00:00Z',
    ...over,
  })

  it('says an account going over its seats and coming back', () => {
    expect(
      eventSentence(
        event({
          provider: 'job',
          kind: 'seats.over',
          detail: {
            camera_seats: 2,
            cameras: 3,
            stops_at: '2027-03-15T12:00:00Z',
          },
        }),
        UTC,
      ),
    ).toBe(
      'Over its seats: 3 private cameras, 2 paid for. The newest stop on Mar 15, 2027',
    )
    expect(eventSentence(event({ kind: 'seats.over' }), UTC)).toBe(
      'Over its seats',
    )
    expect(eventSentence(event({ kind: 'seats.within' }), UTC)).toBe(
      'Back within its seats',
    )
    expect(eventSentence(event({ kind: 'notice.over_seats' }), UTC)).toBe(
      'Notice: more cameras than it pays for',
    )
    expect(
      eventSentence(
        event({ kind: 'billing.updated', detail: { always_review: true } }),
        UTC,
      ),
    ).toBe('Updated: everything it adds is reviewed')
    expect(
      eventSentence(
        event({ kind: 'billing.updated', detail: { always_review: false } }),
        UTC,
      ),
    ).toBe('Updated: back to the usual review rule')
  })

  it('says a change of state', () => {
    expect(
      eventSentence(event({ from_status: 'exempt', to_status: 'active' }), UTC),
    ).toBe('Not billed → Paid')
    expect(
      eventSentence(
        event({ from_status: 'past_due', to_status: 'frozen' }),
        UTC,
      ),
    ).toBe('Past due → Frozen')
  })

  it('says an override being set and cleared', () => {
    expect(
      eventSentence(
        event({
          kind: 'override.set',
          detail: { mode: 'active', until: '2027-04-01T12:00:00Z', note: '' },
        }),
        UTC,
      ),
    ).toBe('Held active until Apr 1, 2027')
    expect(
      eventSentence(
        event({
          kind: 'override.set',
          detail: { mode: 'frozen', until: null },
        }),
        UTC,
      ),
    ).toBe('Held frozen')
    expect(
      eventSentence(
        event({ kind: 'override.set', detail: { mode: null } }),
        UTC,
      ),
    ).toBe('Override cleared')
  })

  it('says what an update changed', () => {
    expect(
      eventSentence(
        event({
          kind: 'billing.updated',
          detail: { paid_through: '2027-04-30T12:00:00Z', camera_seats: 6 },
        }),
        UTC,
      ),
    ).toBe('Updated: paid through Apr 30, 2027, 6 cameras paid for')
    expect(
      eventSentence(
        event({
          kind: 'billing.updated',
          detail: { paid_through: null, camera_seats: null, source: '' },
        }),
        UTC,
      ),
    ).toBe(
      'Updated: made open-ended, cameras paid for cleared, no longer billed',
    )
    expect(eventSentence(event({ kind: 'billing.updated' }), UTC)).toBe(
      'Updated',
    )
  })

  it('says a notice, and passes on a kind it does not know', () => {
    expect(eventSentence(event({ kind: 'notice.grace_ending' }), UTC)).toBe(
      'Notice: private cameras are about to stop',
    )
    expect(eventSentence(event({ kind: 'notice.something_new' }), UTC)).toBe(
      'Notice: something_new',
    )
    expect(eventSentence(event({ kind: 'checkout.completed' }), UTC)).toBe(
      'checkout.completed',
    )
  })

  it('names who wrote a row', () => {
    expect(eventActor(event({ provider: 'job', actor: 'billing-job' }))).toBe(
      'Hourly job',
    )
    expect(eventActor(event({ provider: 'stripe', actor: '' }))).toBe(
      'Card payments',
    )
    expect(eventActor(event({}))).toBe('user-1')
    expect(eventActor(event({ actor: '' }))).toBe('Staff')
  })
})
