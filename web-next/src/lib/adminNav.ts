// The admin console's sections: their ids (the `?tab=` values), labels and
// sidebar grouping. Pure, so vitest covers the URL parsing.

export const ADMIN_NAV = [
  {
    title: 'Overview',
    items: [
      { id: 'ops', label: 'Ops' },
      { id: 'analytics', label: 'Analytics' },
    ],
  },
  {
    title: 'Network',
    items: [
      { id: 'cameras', label: 'Cameras' },
      { id: 'streams', label: 'Streams' },
      { id: 'sublocations', label: 'Locations' },
      { id: 'states', label: 'States' },
    ],
  },
  {
    title: 'Revenue & Leads',
    items: [
      { id: 'ads', label: 'Ads' },
      { id: 'accounts', label: 'Accounts' },
      { id: 'submissions', label: 'Inbox' },
      { id: 'review', label: 'Review' },
    ],
  },
  {
    title: 'Content & Access',
    items: [
      { id: 'notes', label: 'Notes' },
      { id: 'events', label: 'Events' },
      { id: 'audio', label: 'Audio' },
      { id: 'users', label: 'Users' },
    ],
  },
] as const

export type AdminTab = (typeof ADMIN_NAV)[number]['items'][number]['id']

export const DEFAULT_ADMIN_TAB: AdminTab = 'ops'

const LABELS = new Map<string, string>(
  ADMIN_NAV.flatMap((g) => g.items.map((i) => [i.id, i.label])),
)

/** The section a `?tab=` value names; anything unknown lands on Ops. */
export function tabFromSearch(raw: unknown): AdminTab {
  return typeof raw === 'string' && LABELS.has(raw)
    ? (raw as AdminTab)
    : DEFAULT_ADMIN_TAB
}

/** The search params for a section: Ops is the bare `/admin`. */
export function searchForTab(tab: AdminTab): { tab?: AdminTab } {
  return tab === DEFAULT_ADMIN_TAB ? {} : { tab }
}

export function adminTabLabel(tab: AdminTab): string {
  return LABELS.get(tab) ?? tab
}
