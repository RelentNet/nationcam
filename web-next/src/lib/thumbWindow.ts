/* ════════════════════════════════════════════════
   Which thumbnails `SnapshotStrip` renders (DAN-208).
   A camera photographed every minute has 1,440 stills
   a day; one button and one image each is too much for
   the row. Past `THUMB_WINDOW_WHOLE` stills only the
   ones near an anchor (the selected still, or where the
   row was scrolled to) are rendered, and two spacers
   stand in for the rest so the row keeps its full
   scroll width. Pure arithmetic, unit-tested.
   ════════════════════════════════════════════════ */

/** Thumbnails rendered on each side of the anchor once the row is windowed. */
export const THUMB_WINDOW_RADIUS = 40

/** A row with at most this many stills is rendered whole, as it always was
 *  (a day at one still every 15 minutes is 96; "last 24 hours" is under 200). */
export const THUMB_WINDOW_WHOLE = 200

/** Keep a selection inside the current non-empty list of stills. */
export function clampFrameIndex(index: number, count: number): number {
  return Math.min(count - 1, Math.max(0, index))
}

export interface ThumbWindow {
  /** First index rendered. */
  start: number
  /** One past the last index rendered. */
  end: number
  /** Stills left out before `start` and after `end`. */
  before: number
  after: number
  /** False when the whole row is rendered. */
  windowed: boolean
}

/**
 * The slice of `count` thumbnails to render around `anchor`. Rows of up to
 * `wholeUpTo` are returned whole; longer ones get `radius` either side of the
 * anchor, cut off at the ends of the day.
 */
export function thumbWindow(
  count: number,
  anchor: number,
  radius: number = THUMB_WINDOW_RADIUS,
  wholeUpTo: number = THUMB_WINDOW_WHOLE,
): ThumbWindow {
  const n = Math.max(0, Math.floor(count))
  if (n <= wholeUpTo) {
    return { start: 0, end: n, before: 0, after: 0, windowed: false }
  }
  const at = Math.min(
    n - 1,
    Math.max(0, Number.isFinite(anchor) ? Math.round(anchor) : 0),
  )
  const start = Math.max(0, at - radius)
  const end = Math.min(n, at + radius + 1)
  return { start, end, before: start, after: n - end, windowed: true }
}

/** How the row is laid out, in px: one thumbnail's width, the gap between
 *  two, and the padding before the first. */
export interface ThumbLayout {
  width: number
  gap: number
  pad: number
}

/**
 * Width of the spacer standing in for `hidden` thumbnails. The spacer is a
 * flex item itself, so the row's gap follows it: `hidden` slots less one gap
 * leaves every rendered thumbnail exactly where it would be in a full row.
 */
export function spacerWidth(hidden: number, layout: ThumbLayout): number {
  if (hidden <= 0) return 0
  return hidden * (layout.width + layout.gap) - layout.gap
}

/**
 * The thumbnail under the middle of the visible part of the row, from the
 * row's `scrollLeft` and `clientWidth`. This is the anchor while a person
 * scrolls the row by hand.
 */
export function indexAtScroll(
  scrollLeft: number,
  clientWidth: number,
  count: number,
  layout: ThumbLayout,
): number {
  if (count <= 0) return 0
  const middle = scrollLeft + clientWidth / 2
  const slot = layout.width + layout.gap
  const i = Math.round((middle - layout.pad - layout.width / 2) / slot)
  return Math.min(count - 1, Math.max(0, i))
}

/** The `scrollLeft` that puts thumbnail `index` in the middle of the row
 *  (the browser clamps it at the ends). */
export function scrollForIndex(
  index: number,
  clientWidth: number,
  layout: ThumbLayout,
): number {
  const slot = layout.width + layout.gap
  return layout.pad + index * slot + layout.width / 2 - clientWidth / 2
}
