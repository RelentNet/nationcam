import { describe, expect, it } from 'vitest'
import type { Plan } from '@/lib/types'
import {
  effectiveRetention,
  formatDay,
  needsRetentionConfirm,
  planChanges,
  planName,
  retentionLabel,
  retentionSentence,
  retentionShort,
} from '@/lib/plans'
import { ApiV1Error } from '@/lib/v1/http'

const plans: Array<Plan> = [
  {
    id: 'essential',
    name: 'Essential',
    photo_retention: 'project_plus_1y',
    fastest_capture_minutes: 15,
    monthly_cents: 0,
  },
  {
    id: 'pro',
    name: 'Pro',
    photo_retention: '3y',
    fastest_capture_minutes: 1,
    monthly_cents: 0,
  },
  {
    id: 'premium',
    name: 'Premium',
    photo_retention: 'permanent',
    fastest_capture_minutes: 1,
    monthly_cents: 0,
  },
]

describe('retentionSentence', () => {
  it('says what each rule keeps', () => {
    expect(retentionSentence('3y')).toBe('Photos are kept 3 years.')
    expect(retentionSentence('permanent')).toBe('Photos are kept permanently.')
    expect(retentionSentence('standard')).toBe(
      'Every photo is kept for 14 days, then one photo a day (the one nearest noon) for a year.',
    )
  })

  it('says everything is kept while the project has no end date', () => {
    const want =
      'Photos are kept until 1 year after the project ends; no end date is set, so everything is kept.'
    expect(retentionSentence('project_plus_1y')).toBe(want)
    expect(retentionSentence('project_plus_1y', null)).toBe(want)
    expect(retentionSentence('project_plus_1y', '')).toBe(want)
    expect(retentionSentence('project_plus_1y', 'soon')).toBe(want)
  })

  it('names the end date and the day one year after it', () => {
    expect(retentionSentence('project_plus_1y', '2027-03-31')).toBe(
      'Photos are kept until 1 year after the project ends: it ends on Mar 31, 2027, so they are kept until Mar 31, 2028.',
    )
  })

  it('ignores the end date for a rule that does not count from it', () => {
    expect(retentionSentence('3y', '2027-03-31')).toBe(
      'Photos are kept 3 years.',
    )
  })

  it('never claims a deletion for a rule it does not know', () => {
    expect(retentionSentence('unknown')).toBe(
      'This rule is not one this page knows, so nothing is deleted.',
    )
    expect(retentionSentence('10y')).toContain('nothing is deleted')
  })
})

describe('labels', () => {
  it('writes the short customer form', () => {
    expect(retentionShort('3y')).toBe('Photos kept 3 years')
    expect(retentionShort('permanent')).toBe('Photos kept permanently')
    expect(retentionShort('project_plus_1y')).toBe(
      'Photos kept until 1 year after the project ends',
    )
    expect(retentionShort('standard')).toBe(
      'Photos kept 14 days, then one a day for a year',
    )
    expect(retentionShort('unknown')).toBe('')
  })

  it('labels the rules and the plans', () => {
    expect(retentionLabel('3y')).toBe('3 years')
    expect(retentionLabel('nope')).toBe('Unknown rule')
    expect(planName('pro', plans)).toBe('Pro')
    expect(planName(null, plans)).toBe('No plan')
    // The list did not load: the id still reads as a name.
    expect(planName('premium', [])).toBe('Premium')
  })

  it('formats a day the same in every time zone', () => {
    expect(formatDay('2027-01-01')).toBe('Jan 1, 2027')
    expect(formatDay('2027-12-31')).toBe('Dec 31, 2027')
    expect(formatDay(null)).toBe('')
    expect(formatDay('2027-3-1')).toBe('')
  })
})

describe('effectiveRetention', () => {
  it('is the override, else the plan rule, else standard', () => {
    expect(effectiveRetention(null, null, plans)).toBe('standard')
    expect(effectiveRetention('pro', null, plans)).toBe('3y')
    expect(effectiveRetention('pro', 'permanent', plans)).toBe('permanent')
    expect(effectiveRetention(null, '3y', plans)).toBe('3y')
    expect(effectiveRetention('gold', null, plans)).toBe('unknown')
  })
})

describe('planChanges', () => {
  const account = {
    plan: 'pro',
    photo_retention_override: null,
    project_end_date: '2027-03-31',
  }

  it('is empty when the draft changes nothing', () => {
    expect(planChanges(account, { ...account })).toEqual({})
    expect(
      planChanges(
        { plan: null, photo_retention_override: null, project_end_date: null },
        { plan: '', photo_retention_override: '', project_end_date: '' },
      ),
    ).toEqual({})
  })

  it('sends only what changed, null to clear', () => {
    expect(planChanges(account, { ...account, plan: null })).toEqual({
      plan: null,
    })
    expect(
      planChanges(account, {
        plan: 'essential',
        photo_retention_override: '3y',
        project_end_date: null,
      }),
    ).toEqual({
      plan: 'essential',
      photo_retention: '3y',
      project_end_date: null,
    })
  })
})

describe('needsRetentionConfirm', () => {
  it('is true only for the unconfirmed shorter-retention refusal', () => {
    const refusal = new ApiV1Error(
      422,
      'validation_failed',
      'confirm_shorter_retention: going from 3y to standard would keep photos for less time than now',
      null,
      null,
      'body.confirm_shorter_retention',
    )
    expect(needsRetentionConfirm(refusal)).toBe(true)
    expect(
      needsRetentionConfirm(
        new ApiV1Error(422, 'validation_failed', 'x', null, null, 'body.plan'),
      ),
    ).toBe(false)
    expect(
      needsRetentionConfirm(
        new ApiV1Error(
          409,
          'conflict',
          'x',
          null,
          null,
          'body.confirm_shorter_retention',
        ),
      ),
    ).toBe(false)
    expect(needsRetentionConfirm(new Error('x'))).toBe(false)
  })
})
