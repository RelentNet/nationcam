import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { startPoll } from './poll'
import type { PollPage } from './poll'

/** A stand-in for `document`: a visibility state and its listeners. */
function fakePage() {
  const listeners = new Set<() => void>()
  const page: PollPage & { show: () => void; hide: () => void } = {
    visibilityState: 'visible',
    addEventListener: (_type, fn) => void listeners.add(fn),
    removeEventListener: (_type, fn) => void listeners.delete(fn),
    show() {
      page.visibilityState = 'visible'
      listeners.forEach((fn) => fn())
    },
    hide() {
      page.visibilityState = 'hidden'
      listeners.forEach((fn) => fn())
    },
  }
  return { page, listeners }
}

describe('startPoll', () => {
  beforeEach(() => vi.useFakeTimers())
  afterEach(() => vi.useRealTimers())

  it('skips every tick while the tab is hidden and refreshes once when it is shown', () => {
    const { page, listeners } = fakePage()
    const load = vi.fn()
    const stop = startPoll(load, 60_000, true, page)

    vi.advanceTimersByTime(120_000)
    expect(load).toHaveBeenCalledTimes(2)

    page.hide()
    vi.advanceTimersByTime(10 * 60_000)
    expect(load).toHaveBeenCalledTimes(2)

    page.show()
    expect(load).toHaveBeenCalledTimes(3)
    // And the timer carries on from there.
    vi.advanceTimersByTime(60_000)
    expect(load).toHaveBeenCalledTimes(4)

    stop()
    expect(listeners.size).toBe(0)
    page.hide()
    page.show()
    vi.advanceTimersByTime(10 * 60_000)
    expect(load).toHaveBeenCalledTimes(4)
  })

  it('is a plain interval without pauseWhenHidden: hidden ticks run, nothing listens', () => {
    const { page, listeners } = fakePage()
    const load = vi.fn()
    const stop = startPoll(load, 60_000, false, page)
    expect(listeners.size).toBe(0)

    page.hide()
    vi.advanceTimersByTime(180_000)
    expect(load).toHaveBeenCalledTimes(3)
    page.show()
    expect(load).toHaveBeenCalledTimes(3)

    stop()
    vi.advanceTimersByTime(180_000)
    expect(load).toHaveBeenCalledTimes(3)
  })

  it('is a plain interval where there is no document', () => {
    const load = vi.fn()
    const stop = startPoll(load, 1000, true, undefined)
    vi.advanceTimersByTime(3000)
    expect(load).toHaveBeenCalledTimes(3)
    stop()
  })
})

// The components cannot be mounted here (no DOM in these tests), so their
// wiring is pinned by reading the source.
function source(path: string): string {
  return readFileSync(
    fileURLToPath(new URL(`../${path}`, import.meta.url)),
    'utf8',
  )
}

describe('the conditions panel polls', () => {
  const panel = source('components/NowPanel.tsx')

  it('through startPoll, pausing only on a member page', () => {
    // Alerts and lightning: one poll each, hidden-aware exactly when the
    // page handed in its own refetch (member mode).
    const polls = panel.match(/startPoll\([\s\S]*?\n {4}\)/g) ?? []
    expect(polls).toHaveLength(2)
    expect(polls.join('\n')).toContain('ALERTS_POLL_MS')
    expect(polls.join('\n')).toContain('LIGHTNING_POLL_MS')
    for (const p of polls) expect(p).toContain('refetch !== undefined')
    // No bare interval is left around a fetch.
    expect(panel).not.toMatch(
      /setInterval\(\(\) => \{\s*(const load|void load)/,
    )
  })

  it('for the location on screen: the member panel is remounted per location', () => {
    const route = source('routes/dashboard_.cameras.$videoId.tsx')
    expect(route).toMatch(
      /<SiteConditions\s+key=\{camera\.sublocation_id\}\s+locationId=\{camera\.sublocation_id\}/,
    )
  })
})
