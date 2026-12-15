import { describe, expect, it } from 'vitest'
import {
  ADMIN_NAV,
  adminTabLabel,
  searchForTab,
  tabFromSearch,
} from './adminNav'

describe('tabFromSearch', () => {
  it('opens the section a link names', () => {
    expect(tabFromSearch('analytics')).toBe('analytics')
    expect(tabFromSearch('submissions')).toBe('submissions')
  })

  it('lands on Ops for a missing, unknown or non-string value', () => {
    expect(tabFromSearch(undefined)).toBe('ops')
    expect(tabFromSearch('')).toBe('ops')
    expect(tabFromSearch('Analytics')).toBe('ops')
    expect(tabFromSearch('__proto__')).toBe('ops')
    expect(tabFromSearch(3)).toBe('ops')
    expect(tabFromSearch(['cameras'])).toBe('ops')
  })

  it('round-trips every section through the URL', () => {
    const ids = ADMIN_NAV.flatMap((g) => g.items.map((i) => i.id))
    expect(new Set(ids).size).toBe(14)
    for (const id of ids) expect(tabFromSearch(searchForTab(id).tab)).toBe(id)
  })
})

describe('searchForTab', () => {
  it('keeps Ops as the bare /admin address', () => {
    expect(searchForTab('ops')).toEqual({})
    expect(searchForTab('ads')).toEqual({ tab: 'ads' })
  })
})

describe('adminTabLabel', () => {
  it('names sections as the sidebar does', () => {
    expect(adminTabLabel('sublocations')).toBe('Locations')
    expect(adminTabLabel('submissions')).toBe('Inbox')
  })
})
