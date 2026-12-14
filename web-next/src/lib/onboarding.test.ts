import { describe, expect, it } from 'vitest'
import type { BillingState, MyAccount } from '@/lib/types'
import {
  isPayingAccount,
  isUnpaidAccount,
  parseStartPlan,
  pickStartAccount,
  startFinished,
  startSteps,
} from '@/lib/onboarding'

function account(
  over: Partial<MyAccount> = {},
  state: BillingState = 'exempt',
) {
  const a: MyAccount = {
    account_id: 7,
    name: 'Acme Builders',
    personal: false,
    role: 'admin',
    all_cameras: true,
    sublocation_count: 0,
    video_count: 0,
    billing: {
      state,
      grace_ends_at: null,
      hold_ends_at: null,
      over_seats: null,
    },
    ...over,
  }
  return a
}

const pro = {
  id: 'pro',
  name: 'Pro',
  photo_retention: 'standard',
  project_end_date: null,
} as unknown as NonNullable<MyAccount['plan']>

const statuses = (facts: Parameters<typeof startSteps>[0]) =>
  Object.fromEntries(startSteps(facts).map((s) => [s.id, s.status]))

describe('isPayingAccount', () => {
  it('needs a plan, a company account and a state that serves', () => {
    expect(isPayingAccount(null)).toBe(false)
    expect(isPayingAccount(account())).toBe(false)
    expect(isPayingAccount(account({ plan: pro }))).toBe(true)
    expect(isPayingAccount(account({ plan: pro }, 'active'))).toBe(true)
    expect(isPayingAccount(account({ plan: pro }, 'past_due'))).toBe(true)
    expect(isPayingAccount(account({ plan: pro }, 'unpaid'))).toBe(false)
    expect(isPayingAccount(account({ plan: pro }, 'frozen'))).toBe(false)
    expect(isPayingAccount(account({ plan: pro }, 'ended'))).toBe(false)
    expect(isPayingAccount(account({ plan: pro, personal: true }))).toBe(false)
  })
})

describe('startSteps', () => {
  it('starts with the company name, everything else waiting on it', () => {
    const steps = startSteps({
      account: null,
      locations: 0,
      cameras: 0,
      members: 0,
    })
    expect(steps.map((s) => s.id)).toEqual([
      'company',
      'plan',
      'location',
      'camera',
      'invite',
    ])
    expect(steps.map((s) => s.status)).toEqual([
      'current',
      'todo',
      'todo',
      'todo',
      'todo',
    ])
    expect(steps.slice(1).every((s) => s.blocked !== '')).toBe(true)
    expect(steps.filter((s) => s.optional).map((s) => s.id)).toEqual(['invite'])
  })

  it('holds an unpaid account at the plan step: no location, no camera', () => {
    const unpaid = account({}, 'unpaid')
    expect(isUnpaidAccount(unpaid)).toBe(true)
    const steps = startSteps({
      account: unpaid,
      locations: 0,
      cameras: 0,
      members: 1,
    })
    expect(Object.fromEntries(steps.map((s) => [s.id, s.status]))).toEqual({
      company: 'done',
      plan: 'current',
      location: 'todo',
      camera: 'todo',
      invite: 'todo',
    })
    const blocked = Object.fromEntries(steps.map((s) => [s.id, s.blocked]))
    expect(blocked.location).toBe('Choose a plan first.')
    expect(blocked.camera).toBe('Choose a plan first.')
    // People can be invited to a shell.
    expect(blocked.invite).toBe('')
  })

  it('walks a paying account through location, camera, done', () => {
    const paid = account({ plan: pro }, 'active')
    expect(
      statuses({ account: paid, locations: 0, cameras: 0, members: 1 }),
    ).toEqual({
      company: 'done',
      plan: 'done',
      location: 'current',
      camera: 'todo',
      invite: 'todo',
    })
    expect(
      statuses({ account: paid, locations: 1, cameras: 0, members: 1 }),
    ).toEqual({
      company: 'done',
      plan: 'done',
      location: 'done',
      camera: 'current',
      invite: 'todo',
    })
    const end = startSteps({
      account: paid,
      locations: 1,
      cameras: 2,
      members: 1,
    })
    expect(end.some((s) => s.status === 'current')).toBe(false)
    // The optional step never holds the rest up.
    expect(startFinished(end)).toBe(true)
    expect(
      statuses({ account: paid, locations: 1, cameras: 2, members: 3 }).invite,
    ).toBe('done')
  })

  it('needs a location before a camera', () => {
    const steps = startSteps({
      account: account({ plan: pro }),
      locations: 0,
      cameras: 0,
      members: 1,
    })
    expect(steps.find((s) => s.id === 'camera')?.blocked).toBe(
      'Add a location first.',
    )
  })

  it('keeps the plan step first on an account nobody bills, without blocking the rest', () => {
    // Today (self-serve off) a new company account is not billed and has no
    // plan: the plan step is the one to do, yet a public location is allowed.
    const steps = startSteps({
      account: account(),
      locations: 0,
      cameras: 0,
      members: 1,
    })
    expect(steps.find((s) => s.id === 'plan')?.status).toBe('current')
    expect(steps.find((s) => s.id === 'location')?.blocked).toBe('')
    expect(startFinished(steps)).toBe(false)
  })

  it('says a frozen account cannot add anything', () => {
    const steps = startSteps({
      account: account({ plan: pro }, 'frozen'),
      locations: 1,
      cameras: 0,
      members: 1,
    })
    expect(steps.find((s) => s.id === 'camera')?.blocked).toMatch(
      /bill is paid/,
    )
    expect(steps.find((s) => s.id === 'plan')?.status).toBe('current')
  })

  it('is a function of the facts alone: the same facts give the same steps', () => {
    const facts = {
      account: account({ plan: pro }, 'active'),
      locations: 1,
      cameras: 0,
      members: 2,
    }
    expect(startSteps(facts)).toEqual(startSteps({ ...facts }))
  })
})

describe('pickStartAccount', () => {
  const personal = account({ account_id: 1, personal: true })
  const viewerOf = account({ account_id: 2, role: 'viewer' })
  const paid = account({ account_id: 3, plan: pro, video_count: 4 })
  const fresh = account({ account_id: 4 })

  it('is none for someone with no company account of their own', () => {
    expect(pickStartAccount([], null)).toBeNull()
    expect(pickStartAccount([personal, viewerOf], null)).toBeNull()
    // Asking for one they cannot administer changes nothing.
    expect(pickStartAccount([personal, viewerOf], 2)).toBeNull()
    expect(pickStartAccount([personal, viewerOf], 1)).toBeNull()
  })

  it('takes the one asked for, else the least finished', () => {
    expect(pickStartAccount([personal, paid, fresh], 3)?.account_id).toBe(3)
    expect(pickStartAccount([personal, paid, fresh], null)?.account_id).toBe(4)
    expect(pickStartAccount([personal, paid, fresh], 99)?.account_id).toBe(4)
    expect(pickStartAccount([paid], null)?.account_id).toBe(3)
  })
})

describe('parseStartPlan', () => {
  it('keeps only a known plan id', () => {
    expect(parseStartPlan('pro')).toBe('pro')
    expect(parseStartPlan('essential')).toBe('essential')
    expect(parseStartPlan('premium')).toBe('premium')
    expect(parseStartPlan('Pro')).toBeNull()
    expect(parseStartPlan('<script>')).toBeNull()
    expect(parseStartPlan(null)).toBeNull()
    expect(parseStartPlan(3)).toBeNull()
  })
})
