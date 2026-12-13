import type { AccountStorage, AdminAccount, Plan } from '@/lib/types'
import { planName } from '@/lib/plans'

/* ════════════════════════════════════════════════
   Capture interval (DAN-208), the words only. How
   often a camera may be photographed is decided by the
   API (`api/internal/plans`, the 403 of
   `PUT /cameras/{id}/capture-interval`); this file says
   it in plain words for the admin dialog, the
   customer's dashboard and the "Capture health" table.
   No rule is decided here.
   ════════════════════════════════════════════════ */

/** The intervals a camera can be set to, slowest (the standard) first. */
export const CAPTURE_INTERVALS = [15, 5, 1] as const

/** The interval every camera has unless staff set another. */
export const STANDARD_CAPTURE_MINUTES = 15

/** 1 → "minute", 5 → "5 minutes". */
function everyWords(minutes: number): string {
  return minutes === 1 ? 'minute' : `${minutes} minutes`
}

/** An option label: "Every 15 minutes", "Every minute". */
export function captureIntervalLabel(minutes: number): string {
  return `Every ${everyWords(minutes)}`
}

/** The customer's read-only line: "Photo every 15 min". */
export function photoEvery(minutes: number | null | undefined): string {
  return `Photo every ${minutes || STANDARD_CAPTURE_MINUTES} min`
}

export interface CaptureOption {
  minutes: number
  label: string
  disabled: boolean
  /** Why it is disabled, in plain words; '' when it is not. */
  reason: string
}

/**
 * The three choices for one camera, with the ones its account's plan does
 * not allow disabled and the reason. `account` is the camera's account
 * (`GET /staff/accounts` row): null when the camera has none, undefined
 * while it is not known (nothing is disabled then; the API still refuses).
 * The standard interval is always allowed.
 */
export function captureOptions(
  account:
    Pick<AdminAccount, 'plan' | 'fastest_capture_minutes'> | null | undefined,
  plans: Array<Plan>,
): Array<CaptureOption> {
  return CAPTURE_INTERVALS.map((minutes) => {
    let reason = ''
    if (minutes < STANDARD_CAPTURE_MINUTES && account !== undefined) {
      if (account === null) {
        reason = 'This camera has no account'
      } else if (!account.plan) {
        reason = 'This account has no plan'
      } else {
        const fastest =
          account.fastest_capture_minutes || STANDARD_CAPTURE_MINUTES
        if (minutes < fastest) {
          reason = `The ${planName(account.plan, plans)} plan captures every ${everyWords(fastest)}`
        }
      }
    }
    return {
      minutes,
      label: captureIntervalLabel(minutes),
      disabled: reason !== '',
      reason,
    }
  })
}

/** A size in bytes as "812 KB" or "1.4 MB" ("0 KB" for nothing). */
export function formatBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return '0 KB'
  const kb = bytes / 1024
  if (kb < 1000) return `${Math.max(1, Math.round(kb))} KB`
  const mb = kb / 1024
  if (mb < 1000) return `${mb.toFixed(mb < 10 ? 1 : 0)} MB`
  return `${(mb / 1024).toFixed(1)} GB`
}

/** A duration in milliseconds as "840 ms" or "2.3 s". */
export function formatMs(ms: number): string {
  if (!Number.isFinite(ms) || ms <= 0) return '0 ms'
  if (ms < 1000) return `${Math.round(ms)} ms`
  return `${(ms / 1000).toFixed(1)} s`
}

/** A count of photos: "1 photo", "12,400 photos". */
export function photoCount(frames: number): string {
  const n = Number.isFinite(frames) && frames > 0 ? Math.round(frames) : 0
  return `${n.toLocaleString('en-US')} photo${n === 1 ? '' : 's'}`
}

/**
 * An account's storage in a few words for the admin Accounts list (DAN-585):
 * "3.2 GB · 12,400 photos". `null` is an archive that has not been measured
 * yet; `undefined` is still loading. The size counts the photos and the
 * smaller copies made of them.
 */
export function storageSummary(
  storage: AccountStorage | null | undefined,
): string {
  if (storage === undefined) return 'Loading...'
  if (storage === null) return 'Not measured yet'
  if (storage.frames <= 0 && storage.total_bytes <= 0) return 'No photos'
  return `${formatBytes(storage.total_bytes)} · ${photoCount(storage.frames)}`
}
