import { describe, expect, it } from 'vitest'
import type { BillingState, MyAccount } from '@/lib/types'
import {
  accountFromSearch,
  accountName,
  dashboardNav,
  dashboardPhase,
  identityKey,
  leaveTargetFor,
  meterNow,
  overviewFigures,
  ownerThumbSource,
  pickAccount,
  searchForView,
  sortAccounts,
  viewFor,
  viewFromSearch,
  viewsFor,
} from '@/lib/dashboardNav'

function account(
  over: Partial<MyAccount> = {},
  state: BillingState = 'exempt',
): MyAccount {
  return {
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
}

const ids = (groups: ReturnType<typeof dashboardNav>) =>
  groups.map((g) => [g.title, g.items.map((i) => i.id)])

describe('search params', () => {
  it('reads a known view and falls back to overview', () => {
    expect(viewFromSearch('cameras')).toBe('cameras')
    expect(viewFromSearch('billing')).toBe('overview')
    expect(viewFromSearch(undefined)).toBe('overview')
    expect(viewFromSearch(3)).toBe('overview')
  })

  it('reads an account id from a number or a string', () => {
    expect(accountFromSearch(12)).toBe(12)
    expect(accountFromSearch('12')).toBe(12)
    expect(accountFromSearch('x')).toBeUndefined()
    expect(accountFromSearch(0)).toBeUndefined()
    expect(accountFromSearch(1.5)).toBeUndefined()
  })

  it('keeps overview out of the address', () => {
    expect(searchForView('overview')).toEqual({})
    expect(searchForView('team', 4)).toEqual({ view: 'team', account: 4 })
  })
})

describe('accounts', () => {
  const personal = account({ account_id: 1, personal: true, name: 'zz' })
  const beta = account({ account_id: 2, name: 'Beta' })
  const alpha = account({ account_id: 3, name: 'Alpha' })

  it('puts the personal account first, then by name', () => {
    expect(
      sortAccounts([beta, alpha, personal]).map((a) => a.account_id),
    ).toEqual([1, 3, 2])
  })

  it('picks the wanted account, else the first, else none', () => {
    const sorted = sortAccounts([beta, alpha, personal])
    expect(pickAccount(sorted, 2)?.account_id).toBe(2)
    expect(pickAccount(sorted, 99)?.account_id).toBe(1)
    expect(pickAccount([], 2)).toBeNull()
  })

  it('names a personal account Personal', () => {
    expect(accountName(personal)).toBe('Personal')
    expect(accountName(null)).toBe('Personal')
    expect(accountName(beta)).toBe('Beta')
  })
})

describe('views', () => {
  it('gives an admin every view', () => {
    expect(viewsFor(account())).toEqual([
      'overview',
      'locations',
      'cameras',
      'team',
      'tokens',
    ])
  })

  it('gives a viewer no team or tokens', () => {
    const viewer = account({ role: 'viewer' })
    expect(viewsFor(viewer)).toEqual(['overview', 'locations', 'cameras'])
    expect(viewFor(viewer, 'team')).toBe('overview')
    expect(viewFor(viewer, 'cameras')).toBe('cameras')
  })

  it('gives an unpaid shell no locations or cameras', () => {
    expect(viewsFor(account({}, 'unpaid'))).toEqual([
      'overview',
      'team',
      'tokens',
    ])
  })

  it('lets a brand-new user add, but has no team yet', () => {
    expect(viewsFor(null)).toEqual(['overview', 'locations', 'cameras'])
  })
})

describe('sidebar', () => {
  it('shows billing only for a billed account, and staff only to staff', () => {
    expect(ids(dashboardNav({ account: account(), isStaff: false }))).toEqual([
      ['Workspace', ['overview', 'overwatch', 'locations', 'cameras']],
      ['Account', ['team', 'tokens']],
      ['Shortcuts', ['add-camera', 'new-company']],
    ])
    expect(
      ids(dashboardNav({ account: account({}, 'active'), isStaff: true })),
    ).toEqual([
      ['Workspace', ['overview', 'overwatch', 'locations', 'cameras']],
      ['Account', ['team', 'tokens', 'billing']],
      ['Shortcuts', ['add-camera', 'new-company', 'staff']],
    ])
  })

  it('drops the empty Account group and Add camera for a viewer', () => {
    expect(
      ids(
        dashboardNav({ account: account({ role: 'viewer' }), isStaff: false }),
      ),
    ).toEqual([
      ['Workspace', ['overview', 'overwatch', 'locations', 'cameras']],
      ['Shortcuts', ['new-company']],
    ])
  })

  it('shows an unpaid shell its team and billing, nothing to add', () => {
    expect(
      ids(dashboardNav({ account: account({}, 'unpaid'), isStaff: false })),
    ).toEqual([
      ['Workspace', ['overview', 'overwatch']],
      ['Account', ['team', 'tokens', 'billing']],
      ['Shortcuts', ['new-company']],
    ])
  })
})

describe('ownerThumbSource', () => {
  const cam = {
    video_id: 42,
    status: 'active',
    sublocation_status: 'approved',
    state_slug: 'tx',
    sublocation_slug: 'marina',
    slug: 'dock',
  }

  it('uses the public still for a public camera in an approved place', () => {
    expect(ownerThumbSource(cam)).toEqual({
      kind: 'public',
      url: '/api/videos/tx/marina/dock/snapshot.jpg?w=320',
    })
  })

  it('uses the bearer route for a private camera or an unapproved place', () => {
    const priv = {
      kind: 'private',
      path: '/api/private/videos/42/snapshot.jpg?w=320',
    }
    expect(ownerThumbSource({ ...cam, visibility: 'private' })).toEqual(priv)
    expect(
      ownerThumbSource({ ...cam, sublocation_visibility: 'private' }),
    ).toEqual(priv)
    expect(ownerThumbSource({ ...cam, sublocation_status: 'pending' })).toEqual(
      priv,
    )
  })

  it('has nothing for a camera with no still or a frozen one', () => {
    expect(ownerThumbSource({ ...cam, status: 'pending' })).toBeNull()
    expect(ownerThumbSource({ ...cam, status: 'rejected' })).toBeNull()
    expect(ownerThumbSource({ ...cam, service: 'frozen' })).toBeNull()
  })
})

describe('page guards', () => {
  it('never reads a failed first load as a brand-new account', () => {
    expect(dashboardPhase({ loaded: false, loadError: null })).toBe('loading')
    expect(dashboardPhase({ loaded: false, loadError: '503' })).toBe('error')
    // A reload after a write that fails keeps what was shown.
    expect(dashboardPhase({ loaded: true, loadError: '503' })).toBe('ready')
  })

  it('drops a leave confirm once another account is in view', () => {
    const a = account({ account_id: 4 })
    expect(leaveTargetFor(a, a)?.account_id).toBe(4)
    expect(leaveTargetFor(a, account({ account_id: 5 }))).toBeNull()
    expect(leaveTargetFor(a, null)).toBeNull()
    expect(leaveTargetFor(null, a)).toBeNull()
  })

  it('clamps a meter to its range', () => {
    expect(meterNow(12, 10)).toBe(10)
    expect(meterNow(3, 10)).toBe(3)
    expect(meterNow(-1, 10)).toBe(0)
  })
})

describe('overviewFigures', () => {
  it('counts a frozen camera as not live and says so', () => {
    const f = overviewFigures(
      [
        { status: 'active' },
        { status: 'active', service: 'frozen' },
        { status: 'rejected' },
      ],
      [{ status: 'approved' }, { status: 'rejected' }],
    )
    expect(f.live).toBe(1)
    expect(f.total).toBe(3)
    expect(f.cameraNote).toBe('1 frozen · 1 rejected')
    expect(f.siteNote).toBe('1 rejected')
  })

  it('says all in service only when every camera is live', () => {
    expect(overviewFigures([{ status: 'active' }], []).cameraNote).toBe(
      'All in service',
    )
    expect(overviewFigures([], []).cameraNote).toBe('No cameras yet')
    expect(overviewFigures([], []).siteNote).toBe('No sites yet')
    expect(overviewFigures([], [{ status: 'approved' }]).siteNote).toBe(
      'All approved',
    )
  })
})

describe('identityKey', () => {
  it('keys by sub, else username, else nothing', () => {
    expect(identityKey({ sub: 'a', username: 'b' })).toBe('a')
    expect(identityKey({ sub: null, username: 'b' })).toBe('b')
    expect(identityKey(null)).toBe('')
  })
})
