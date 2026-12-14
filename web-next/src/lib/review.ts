/* ════════════════════════════════════════════════
   Rows that went live with no review (DAN-627).
   A paying account's private cameras and locations
   skip the review queue; staff can still turn one
   down from the Cameras and Locations lists. The API
   decides (reject-camera, reject-location); this only
   says which rows get the button.
   ════════════════════════════════════════════════ */

/** What the two admin lists know about a row. */
interface Reviewable {
  /** Went live, or was approved, with no review. */
  unreviewed?: boolean
  /** A camera: active, paused, inactive, pending, rejected. A location:
   *  pending, approved, rejected. */
  status?: string
}

/**
 * Whether the row gets a Reject action outside the review queue: it was never
 * reviewed and is still in service. The API takes the same view: a camera can
 * be rejected while active or paused, a location while approved with no
 * review. A pending row is rejected from the review queue, and a rejected or
 * switched-off one has nothing left to stop.
 */
export function canRejectUnreviewed(row: Reviewable): boolean {
  if (row.unreviewed !== true) return false
  return (
    row.status === 'active' ||
    row.status === 'paused' ||
    row.status === 'approved'
  )
}
