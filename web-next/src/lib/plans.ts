import type { AdminAccount, PhotoRetention, Plan } from '@/lib/types'
import { ApiV1Error } from '@/lib/v1/http'

/* ════════════════════════════════════════════════
   Plans and photo retention (DAN-586), the words only.
   What a plan gives is decided by the API
   (`api/internal/plans`, served by `GET /plans`); this
   file says it in plain sentences for the admin dialog
   and the customer's dashboard, and works out which
   fields a dialog changed. No rule is decided here.
   ════════════════════════════════════════════════ */

/** The rules an account can be given, in the order the dialog lists them. */
export const RETENTION_RULES: Array<
  Exclude<PhotoRetention, 'unknown' | 'hold'>
> = ['standard', 'project_plus_1y', '3y', 'permanent']

/** A rule as a short option label. */
export function retentionLabel(rule: string): string {
  switch (rule) {
    case 'standard':
      return '14 days, then one a day for a year'
    case 'project_plus_1y':
      return 'Until 1 year after the project ends'
    case '3y':
      return '3 years'
    case 'permanent':
      return 'Permanently'
    case 'hold':
      return 'Everything, while frozen'
    default:
      return 'Unknown rule'
  }
}

/** `YYYY-MM-DD` as "Mar 31, 2027", the same day in every time zone. '' when
 *  it is not a date. */
export function formatDay(day: string | null | undefined): string {
  const m = /^(\d{4})-(\d{2})-(\d{2})$/.exec(day ?? '')
  if (!m) return ''
  const t = Date.UTC(Number(m[1]), Number(m[2]) - 1, Number(m[3]))
  return new Date(t).toLocaleDateString('en-US', {
    timeZone: 'UTC',
    year: 'numeric',
    month: 'short',
    day: 'numeric',
  })
}

/** `day` one year on, as `YYYY-MM-DD` ('' when it is not a date). */
function oneYearAfter(day: string): string {
  const m = /^(\d{4})-(\d{2})-(\d{2})$/.exec(day)
  if (!m) return ''
  const t = new Date(Date.UTC(Number(m[1]) + 1, Number(m[2]) - 1, Number(m[3])))
  return t.toISOString().slice(0, 10)
}

/**
 * One plain sentence saying what a retention rule does to an account's
 * photos, given its project end date (`YYYY-MM-DD`, or none).
 */
export function retentionSentence(
  rule: string,
  projectEndDate?: string | null,
): string {
  switch (rule) {
    case 'standard':
      return 'Every photo is kept for 14 days, then one photo a day (the one nearest noon) for a year.'
    case 'project_plus_1y': {
      const end = formatDay(projectEndDate)
      if (!end || !projectEndDate) {
        return 'Photos are kept until 1 year after the project ends; no end date is set, so everything is kept.'
      }
      return `Photos are kept until 1 year after the project ends: it ends on ${end}, so they are kept until ${formatDay(oneYearAfter(projectEndDate))}.`
    }
    case '3y':
      return 'Photos are kept 3 years.'
    case 'permanent':
      return 'Photos are kept permanently.'
    case 'hold':
      return 'The account is frozen: every photo is kept until it is paid or the hold ends.'
    default:
      return 'This rule is not one this page knows, so nothing is deleted.'
  }
}

/** The customer's short form: "Photos kept 3 years". */
export function retentionShort(rule: string): string {
  switch (rule) {
    case 'standard':
      return 'Photos kept 14 days, then one a day for a year'
    case 'project_plus_1y':
      return 'Photos kept until 1 year after the project ends'
    case '3y':
      return 'Photos kept 3 years'
    case 'permanent':
      return 'Photos kept permanently'
    case 'hold':
      return 'Every photo kept while the account is frozen'
    default:
      return ''
  }
}

/** A plan's display name: from `GET /plans`, else the id with a capital. */
export function planName(id: string | null, plans: Array<Plan>): string {
  if (!id) return 'No plan'
  const hit = plans.find((p) => p.id === id)
  return hit ? hit.name : id.charAt(0).toUpperCase() + id.slice(1)
}

/**
 * The rule that applies: the override if set, else the plan's, else
 * standard. The same order as the API; used only to describe a draft before
 * it is saved. 'unknown' for a plan that is not in the list.
 */
export function effectiveRetention(
  planId: string | null,
  override: string | null,
  plans: Array<Plan>,
): string {
  if (override) return override
  if (!planId) return 'standard'
  return plans.find((p) => p.id === planId)?.photo_retention ?? 'unknown'
}

/** What the "Plan and photos" dialog holds. '' and null both mean "none". */
export interface PlanDraft {
  plan: string | null
  photo_retention_override: string | null
  project_end_date: string | null
}

/** The body fields of `PATCH /staff/accounts/{id}` that plans use. */
export interface AccountPlanChange {
  plan?: string | null
  photo_retention?: string | null
  project_end_date?: string | null
}

/**
 * Only the fields the draft changes: the API leaves alone what is left out,
 * and `null` clears. An empty object means nothing to save.
 */
export function planChanges(
  account: Pick<
    AdminAccount,
    'plan' | 'photo_retention_override' | 'project_end_date'
  >,
  draft: PlanDraft,
): AccountPlanChange {
  const out: AccountPlanChange = {}
  const plan = draft.plan || null
  const override = draft.photo_retention_override || null
  const end = draft.project_end_date || null
  if (plan !== account.plan) out.plan = plan
  if (override !== account.photo_retention_override) {
    out.photo_retention = override
  }
  if (end !== account.project_end_date) out.project_end_date = end
  return out
}

/**
 * Whether the API refused a change because it would keep photos for less
 * time and the body did not carry `confirm_shorter_retention`.
 */
export function needsRetentionConfirm(err: unknown): boolean {
  return (
    err instanceof ApiV1Error &&
    err.status === 422 &&
    err.field === 'body.confirm_shorter_retention'
  )
}
