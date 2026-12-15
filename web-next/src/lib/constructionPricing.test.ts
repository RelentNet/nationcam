import { describe, expect, it } from 'vitest'
import type { QuoteConfig } from '@/lib/constructionPricing'
import {
  defaultConfig,
  describeConfig,
  estimateLines,
  estimateMonthly,
  estimateUpfront,
  formatCharge,
  photoCameraNote,
  planFromSearch,
  plans,
  styles,
} from '@/lib/constructionPricing'

/**
 * Recorded video is not built yet (P8). Until it is, the page may show it as
 * "Coming soon" but must never list it as included or charge for it.
 */
describe('recorded video is not sold before it exists', () => {
  it('is not in any plan’s included features', () => {
    for (const p of plans) {
      for (const f of p.features) expect(f, p.id).not.toMatch(/video/i)
    }
  })

  it('keeps the coming-soon days per plan', () => {
    expect(plans.map((p) => p.recordedVideoDays)).toEqual([7, 30, 90])
  })

  it('has no forever-video option in the quote', () => {
    expect(defaultConfig).not.toHaveProperty('foreverVideo')
    const add = describeConfig({ ...defaultConfig, cameras: 3 }).find(
      (l) => l.label === 'Add-ons',
    )
    expect(add?.value).toBe('None')
  })

  it('does not promise recorded video in the photo-camera note', () => {
    const ultra: QuoteConfig = {
      ...defaultConfig,
      acquisition: 'buy',
      style: 'ultra',
      resolution: 'ultra-61mp',
    }
    expect(photoCameraNote(ultra)).not.toMatch(/recorded video/i)
  })
})

describe('the estimate', () => {
  it('adds plan, rented camera and internet per month', () => {
    // Pro 229 + rented 4 MP fixed 49, times 2, + NationCam internet 60.
    expect(estimateMonthly({ ...defaultConfig, cameras: 2 })).toBe(616)
    expect(estimateUpfront({ ...defaultConfig, cameras: 2 })).toBe(0)
  })

  it('charges the weather station monthly except on Premium', () => {
    const c = { ...defaultConfig, weatherStation: true }
    expect(estimateMonthly(c)).toBe(229 + 49 + 60 + 15)
    expect(estimateMonthly({ ...c, plan: 'premium' })).toBe(349 + 49 + 60)
    expect(estimateUpfront(c)).toBe(249)
  })
})

describe('the estimate’s lines', () => {
  // Every plan, way of getting a camera, style and resolution, with and
  // without internet and the weather station.
  const configs: Array<QuoteConfig> = plans.flatMap((p) =>
    (['rent', 'buy', 'own'] as const).flatMap((acquisition) =>
      styles.flatMap((s) =>
        s.resolutions.flatMap((r) =>
          [true, false].map((on) => ({
            plan: p.id,
            acquisition,
            style: s.id,
            resolution: r.id,
            internet: on ? ('nationcam' as const) : ('customer' as const),
            weatherStation: on,
            cameras: on ? 3 : 1,
          })),
        ),
      ),
    ),
  )

  it('add up to the two totals for every setup', () => {
    for (const c of configs) {
      const lines = estimateLines(c)
      const sum = (k: 'monthly' | 'upfront') =>
        lines.reduce((n, l) => n + l[k], 0)
      expect(sum('monthly'), JSON.stringify(c)).toBe(estimateMonthly(c))
      expect(sum('upfront'), JSON.stringify(c)).toBe(estimateUpfront(c))
    }
  })

  it('name the camera that was picked, and never a model number', () => {
    const labels = estimateLines({ ...defaultConfig, cameras: 2 }).map(
      (l) => l.label,
    )
    expect(labels).toEqual([
      '2 × Pro plan',
      '2 × Fixed 4 MP, rented',
      'Site internet from NationCam',
    ])
    expect(
      estimateLines({ ...defaultConfig, acquisition: 'own' })[1].label,
    ).toBe('Your own RTSP cameras')
  })

  it('never carry recorded video', () => {
    for (const c of configs) {
      for (const l of estimateLines(c)) expect(l.label).not.toMatch(/video/i)
    }
  })

  it('print a charge as monthly, once, both or nothing', () => {
    const line = (monthly: number, upfront: number) =>
      formatCharge({ label: '', monthly, upfront })
    expect(line(49, 0)).toBe('$49/mo')
    expect(line(0, 949)).toBe('$949 once')
    expect(line(15, 249)).toBe('$15/mo + $249 once')
    expect(line(0, 0)).toBe('$0')
  })
})

describe('the plan a link asks for', () => {
  it('is each of our three plans', () => {
    for (const p of plans) expect(planFromSearch(p.id)).toBe(p.id)
  })

  it('is nothing for anything else, so the page keeps its default', () => {
    for (const v of ['enterprise', 'Pro', '', undefined, null, 2, ['pro']]) {
      expect(planFromSearch(v), JSON.stringify(v)).toBeUndefined()
    }
  })
})
