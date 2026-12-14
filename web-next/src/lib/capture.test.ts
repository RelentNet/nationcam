import { describe, expect, it } from 'vitest'
import type { Plan } from '@/lib/types'
import {
  captureIntervalLabel,
  captureOptions,
  formatBytes,
  formatMs,
  photoCount,
  photoEvery,
  storageSummary,
} from '@/lib/capture'

const PLANS: Array<Plan> = [
  {
    id: 'essential',
    name: 'Essential',
    photo_retention: 'project_plus_1y',
    fastest_capture_minutes: 15,
    monthly_cents: 0,
  },
  {
    id: 'professional',
    name: 'Professional',
    photo_retention: '3y',
    fastest_capture_minutes: 5,
    monthly_cents: 0,
  },
  {
    id: 'enterprise',
    name: 'Enterprise',
    photo_retention: 'permanent',
    fastest_capture_minutes: 1,
    monthly_cents: 0,
  },
]

function reasons(
  account: Parameters<typeof captureOptions>[0],
): Record<number, string> {
  return Object.fromEntries(
    captureOptions(account, PLANS).map((o) => [o.minutes, o.reason]),
  )
}

describe('captureOptions', () => {
  it('lists 15, 5 and 1 minute, the standard first', () => {
    expect(captureOptions(undefined, PLANS).map((o) => o.label)).toEqual([
      'Every 15 minutes',
      'Every 5 minutes',
      'Every minute',
    ])
  })

  it('disables nothing while the account is not known', () => {
    expect(captureOptions(undefined, PLANS).some((o) => o.disabled)).toBe(false)
  })

  it('allows only the standard for a camera with no account', () => {
    expect(reasons(null)).toEqual({
      15: '',
      5: 'This camera has no account',
      1: 'This camera has no account',
    })
  })

  it('allows only the standard for an account with no plan', () => {
    expect(reasons({ plan: null, fastest_capture_minutes: 15 })).toEqual({
      15: '',
      5: 'This account has no plan',
      1: 'This account has no plan',
    })
  })

  it('names the plan and what it captures', () => {
    expect(reasons({ plan: 'essential', fastest_capture_minutes: 15 })).toEqual(
      {
        15: '',
        5: 'The Essential plan captures every 15 minutes',
        1: 'The Essential plan captures every 15 minutes',
      },
    )
    expect(
      reasons({ plan: 'professional', fastest_capture_minutes: 5 }),
    ).toEqual({
      15: '',
      5: '',
      1: 'The Professional plan captures every 5 minutes',
    })
  })

  it('allows everything on a plan that goes to one minute', () => {
    const opts = captureOptions(
      { plan: 'enterprise', fastest_capture_minutes: 1 },
      PLANS,
    )
    expect(opts.every((o) => !o.disabled)).toBe(true)
  })

  it('names a plan the list does not have by its id', () => {
    expect(reasons({ plan: 'legacy', fastest_capture_minutes: 15 })[1]).toBe(
      'The Legacy plan captures every 15 minutes',
    )
  })
})

describe('words', () => {
  it('says the interval', () => {
    expect(captureIntervalLabel(1)).toBe('Every minute')
    expect(photoEvery(5)).toBe('Photo every 5 min')
    expect(photoEvery(1)).toBe('Photo every 1 min')
    expect(photoEvery(undefined)).toBe('Photo every 15 min')
  })

  it('formats sizes in KB and MB', () => {
    expect(formatBytes(0)).toBe('0 KB')
    expect(formatBytes(300)).toBe('1 KB')
    expect(formatBytes(190 * 1024)).toBe('190 KB')
    expect(formatBytes(1.44 * 1024 * 1024)).toBe('1.4 MB')
    expect(formatBytes(25 * 1024 * 1024)).toBe('25 MB')
    expect(formatBytes(3.2 * 1024 * 1024 * 1024)).toBe('3.2 GB')
  })

  it("counts photos and sums up an account's storage", () => {
    expect(photoCount(0)).toBe('0 photos')
    expect(photoCount(1)).toBe('1 photo')
    expect(photoCount(12400)).toBe('12,400 photos')
    expect(photoCount(Number.NaN)).toBe('0 photos')

    const measured = {
      measured_at: '2026-12-13T09:00:00Z',
      total_bytes: 3.2 * 1024 * 1024 * 1024,
      bytes: 3 * 1024 * 1024 * 1024,
      thumb_bytes: 0.2 * 1024 * 1024 * 1024,
      frames: 12400,
      cameras: [],
    }
    expect(storageSummary(measured)).toBe('3.2 GB · 12,400 photos')
    expect(
      storageSummary({ ...measured, total_bytes: 0, bytes: 0, frames: 0 }),
    ).toBe('No photos')
    expect(storageSummary(null)).toBe('Not measured yet')
    expect(storageSummary(undefined)).toBe('Loading...')
  })

  it('formats capture times', () => {
    expect(formatMs(0)).toBe('0 ms')
    expect(formatMs(840)).toBe('840 ms')
    expect(formatMs(2300)).toBe('2.3 s')
  })
})
