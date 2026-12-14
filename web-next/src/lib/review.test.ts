import { describe, expect, it } from 'vitest'
import { canRejectUnreviewed } from '@/lib/review'

describe('canRejectUnreviewed', () => {
  it('offers Reject on a row that went live with no review', () => {
    expect(canRejectUnreviewed({ unreviewed: true, status: 'active' })).toBe(
      true,
    )
    expect(canRejectUnreviewed({ unreviewed: true, status: 'paused' })).toBe(
      true,
    )
    expect(canRejectUnreviewed({ unreviewed: true, status: 'approved' })).toBe(
      true,
    )
  })

  it('offers nothing on a reviewed row, whatever its status', () => {
    for (const status of ['active', 'paused', 'approved', 'pending']) {
      expect(canRejectUnreviewed({ unreviewed: false, status })).toBe(false)
      expect(canRejectUnreviewed({ status })).toBe(false)
    }
  })

  it('offers nothing once the row is out of service', () => {
    for (const status of ['rejected', 'inactive', 'pending', '', undefined]) {
      expect(canRejectUnreviewed({ unreviewed: true, status })).toBe(false)
    }
  })
})
