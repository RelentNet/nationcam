import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { describe, expect, it } from 'vitest'
import type { AccountBilling, Plan } from '@/lib/types'
import {
  CHECKOUT_POLL_LIMIT,
  clampCheckoutCameras,
  formatCents,
  initialPlan,
  monthlyTotalCents,
  parseCheckoutReturn,
  returnPhase,
  sellablePlans,
} from '@/lib/checkout'
import { plans as sitePlans } from '@/lib/constructionPricing'
import { START_PLANS } from '@/lib/onboarding'
import { toPlan } from '@/lib/v1/mappers'

/**
 * What `GET /plans` serves as `monthly_cents`, read from the API's own plan
 * table (api/internal/plans/plans.go), the same way the dewarp tests read
 * the API's vectors. The API in turn refuses to sell unless the payment
 * provider's prices equal this table, so the three copies of a price cannot
 * drift apart without something failing.
 */
function apiPlanCents(): Record<string, number> {
  const src = readFileSync(
    resolve(__dirname, '../../../api/internal/plans/plans.go'),
    'utf8',
  )
  const out: Record<string, number> = {}
  const row = /\{ID:\s*(\w+),[^}]*?MonthlyCents:\s*(\d+)[^}]*\}/g
  const ids: Record<string, string> = {}
  for (const m of src.matchAll(/^\s*(\w+)\s*=\s*"(\w+)"\s*$/gm)) {
    ids[m[1]] = m[2]
  }
  for (const m of src.matchAll(row)) {
    out[ids[m[1]] ?? m[1]] = Number(m[2])
  }
  return out
}

describe('the price of a plan', () => {
  const cents = apiPlanCents()

  it('reads all three plans from the API table', () => {
    expect(Object.keys(cents).sort()).toEqual([...START_PLANS].sort())
    for (const id of START_PLANS) expect(cents[id]).toBeGreaterThan(0)
  })

  it('is the same on the marketing pages as in list-plans', () => {
    expect(sitePlans.map((p) => p.id)).toEqual([...START_PLANS])
    for (const p of sitePlans) {
      expect(p.monthly * 100, p.id).toBe(cents[p.id])
    }
  })
})

const plan = (id: string, monthly_cents: number): Plan => ({
  id,
  name: id,
  photo_retention: '3y',
  fastest_capture_minutes: 1,
  monthly_cents,
})
const table = [
  plan('premium', 34900),
  plan('essential', 7900),
  plan('pro', 22900),
]

describe('checkout', () => {
  it('keeps the camera count between 1 and 100', () => {
    expect(clampCheckoutCameras(0)).toBe(1)
    expect(clampCheckoutCameras(-3)).toBe(1)
    expect(clampCheckoutCameras(2.9)).toBe(2)
    expect(clampCheckoutCameras(100)).toBe(100)
    expect(clampCheckoutCameras(101)).toBe(100)
    expect(clampCheckoutCameras(Number.NaN)).toBe(1)
  })

  it('sells the three plans in order, and only priced ones', () => {
    expect(sellablePlans(table).map((p) => p.id)).toEqual([
      'essential',
      'pro',
      'premium',
    ])
    expect(
      sellablePlans([...table, plan('enterprise', 99900)]).map((p) => p.id),
    ).toEqual(['essential', 'pro', 'premium'])
    // An API that sends no price (an older one) sells nothing.
    expect(sellablePlans([plan('pro', 0)])).toEqual([])
    expect(
      toPlan({
        id: 'pro',
        name: 'Pro',
        photo_retention: '3y',
        fastest_capture_minutes: 1,
      }).monthly_cents,
    ).toBe(0)
  })

  it('starts on the plan picked on the marketing page, else Pro', () => {
    expect(initialPlan(table, 'premium')).toBe('premium')
    expect(initialPlan(table, null)).toBe('pro')
    expect(initialPlan([plan('essential', 7900)], 'premium')).toBe('essential')
  })

  it('multiplies the plan by the cameras', () => {
    expect(monthlyTotalCents(table[2], 3)).toBe(68700)
    expect(monthlyTotalCents(table[1], 1)).toBe(7900)
    expect(monthlyTotalCents(table[2], 500)).toBe(2290000)
    expect(monthlyTotalCents(undefined, 3)).toBe(0)
    expect(monthlyTotalCents(plan('pro', 0), 3)).toBe(0)
  })

  it('formats cents as dollars', () => {
    expect(formatCents(22900)).toBe('$229')
    expect(formatCents(68700)).toBe('$687')
    expect(formatCents(2290000)).toBe('$22,900')
    expect(formatCents(22950)).toBe('$229.50')
  })

  it('reads only the two return markers', () => {
    expect(parseCheckoutReturn('done')).toBe('done')
    expect(parseCheckoutReturn('cancelled')).toBe('cancelled')
    expect(parseCheckoutReturn('https://evil.example')).toBeNull()
    expect(parseCheckoutReturn(undefined)).toBeNull()
  })

  it('waits until the account is active, then gives up politely', () => {
    const b = (state: AccountBilling['state']) => ({ state }) as AccountBilling
    expect(returnPhase(b('unpaid'), 0)).toBe('waiting')
    expect(returnPhase(b('unpaid'), CHECKOUT_POLL_LIMIT - 1)).toBe('waiting')
    expect(returnPhase(b('unpaid'), CHECKOUT_POLL_LIMIT)).toBe('slow')
    expect(returnPhase(b('active'), 0)).toBe('active')
    expect(returnPhase(b('active'), CHECKOUT_POLL_LIMIT)).toBe('active')
    // Exempt (not billed) is not "paid": the page keeps waiting.
    expect(returnPhase(b('exempt'), 1)).toBe('waiting')
  })
})
