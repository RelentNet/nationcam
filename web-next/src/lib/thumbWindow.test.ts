import { describe, expect, it } from 'vitest'
import type { ThumbLayout } from '@/lib/thumbWindow'
import {
  THUMB_WINDOW_RADIUS,
  clampFrameIndex,
  indexAtScroll,
  scrollForIndex,
  spacerWidth,
  thumbWindow,
} from '@/lib/thumbWindow'

const LAYOUT: ThumbLayout = { width: 98, gap: 8, pad: 20 }
const R = THUMB_WINDOW_RADIUS

describe('clampFrameIndex', () => {
  it('selects the last remaining still when a shorter list replaces the old one', () => {
    const frames = [{ url: 'a.jpg' }, { url: 'b.jpg' }, { url: 'c.jpg' }]
    const index = clampFrameIndex(7, frames.length)
    expect(frames[index].url).toBe('c.jpg')
    expect(clampFrameIndex(index, 1)).toBe(0)
  })

  it('keeps a valid selection and stops backward steps at the first still', () => {
    expect(clampFrameIndex(1, 3)).toBe(1)
    expect(clampFrameIndex(-1, 3)).toBe(0)
  })
})

describe('thumbWindow', () => {
  it('renders a 96-photo day whole, wherever the selection is', () => {
    for (const anchor of [0, 47, 95]) {
      expect(thumbWindow(96, anchor)).toEqual({
        start: 0,
        end: 96,
        before: 0,
        after: 0,
        windowed: false,
      })
    }
  })

  it('renders the last 24 hours at 15 minutes (up to 192) whole', () => {
    expect(thumbWindow(192, 191).windowed).toBe(false)
    expect(thumbWindow(200, 0).end).toBe(200)
  })

  it('renders nothing for an empty day', () => {
    expect(thumbWindow(0, 0)).toEqual({
      start: 0,
      end: 0,
      before: 0,
      after: 0,
      windowed: false,
    })
  })

  it('windows a 288-photo day around the selection', () => {
    expect(thumbWindow(288, 144)).toEqual({
      start: 144 - R,
      end: 144 + R + 1,
      before: 144 - R,
      after: 288 - (144 + R + 1),
      windowed: true,
    })
  })

  it('windows a 1,440-photo day to at most 81 thumbnails', () => {
    for (let anchor = 0; anchor < 1440; anchor += 7) {
      const w = thumbWindow(1440, anchor)
      expect(w.windowed).toBe(true)
      expect(w.end - w.start).toBeLessThanOrEqual(2 * R + 1)
      expect(w.start).toBeLessThanOrEqual(anchor)
      expect(w.end).toBeGreaterThan(anchor)
      // Every photo is either rendered or counted in a spacer.
      expect(w.before + (w.end - w.start) + w.after).toBe(1440)
    }
  })

  it('cuts the window off at the start of the day', () => {
    expect(thumbWindow(1440, 0)).toEqual({
      start: 0,
      end: R + 1,
      before: 0,
      after: 1440 - (R + 1),
      windowed: true,
    })
    expect(thumbWindow(1440, 10).start).toBe(0)
    expect(thumbWindow(1440, 10).end).toBe(10 + R + 1)
  })

  it('cuts the window off at the end of the day', () => {
    // A strip opens on the newest photo.
    expect(thumbWindow(1440, 1439)).toEqual({
      start: 1439 - R,
      end: 1440,
      before: 1439 - R,
      after: 0,
      windowed: true,
    })
    expect(thumbWindow(288, 287).after).toBe(0)
  })

  it('follows a jump of the selection with no overlap needed', () => {
    const a = thumbWindow(1440, 100)
    const b = thumbWindow(1440, 1200)
    expect(a.end).toBeLessThan(b.start)
    expect(b.start).toBe(1200 - R)
    expect(b.end).toBe(1200 + R + 1)
    // And back to the first photo (playback restarting from the end).
    expect(thumbWindow(1440, 0).start).toBe(0)
  })

  it('clamps an anchor outside the day', () => {
    expect(thumbWindow(1440, -5)).toEqual(thumbWindow(1440, 0))
    expect(thumbWindow(1440, 5000)).toEqual(thumbWindow(1440, 1439))
    expect(thumbWindow(1440, Number.NaN)).toEqual(thumbWindow(1440, 0))
  })

  it('takes a radius and a whole-row limit', () => {
    expect(thumbWindow(96, 50, 5, 20)).toEqual({
      start: 45,
      end: 56,
      before: 45,
      after: 40,
      windowed: true,
    })
  })
})

describe('spacerWidth', () => {
  it('is nothing for no hidden thumbnails', () => {
    expect(spacerWidth(0, LAYOUT)).toBe(0)
  })

  it('keeps every rendered thumbnail where a full row would put it', () => {
    // Left edge of thumbnail i in a full row: pad + i * (width + gap).
    const full = (i: number) => LAYOUT.pad + i * (LAYOUT.width + LAYOUT.gap)
    for (const anchor of [0, 300, 1439]) {
      const w = thumbWindow(1440, anchor)
      const before = spacerWidth(w.before, LAYOUT)
      // A spacer is a flex item, so one gap follows it.
      const firstLeft = LAYOUT.pad + (w.before > 0 ? before + LAYOUT.gap : 0)
      expect(firstLeft).toBe(full(w.start))
      // The row ends where the full row ends.
      const rendered = w.end - w.start
      const after = spacerWidth(w.after, LAYOUT)
      const end =
        firstLeft +
        rendered * LAYOUT.width +
        (rendered - 1) * LAYOUT.gap +
        (w.after > 0 ? LAYOUT.gap + after : 0)
      expect(end).toBe(full(1439) + LAYOUT.width)
    }
  })
})

describe('indexAtScroll and scrollForIndex', () => {
  it('round-trip for every thumbnail of a dense day', () => {
    for (let i = 0; i < 1440; i += 13) {
      const left = scrollForIndex(i, 800, LAYOUT)
      expect(indexAtScroll(left, 800, 1440, LAYOUT)).toBe(i)
    }
  })

  it('clamps to the day', () => {
    expect(indexAtScroll(0, 800, 1440, LAYOUT)).toBe(3)
    expect(indexAtScroll(-500, 800, 1440, LAYOUT)).toBe(0)
    expect(indexAtScroll(1e9, 800, 1440, LAYOUT)).toBe(1439)
    expect(indexAtScroll(0, 800, 0, LAYOUT)).toBe(0)
  })
})
