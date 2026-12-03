import { useEffect, useSyncExternalStore } from 'react'
import { BUILTIN_PROFILES, BUILTIN_TABLE, profileTable } from './projection'
import type { DewarpProfile, ProfileTable } from './projection'
import { fetchDewarpProfiles } from '@/lib/api'

/**
 * The dewarp profiles the API serves (`GET /dewarp-profiles`), fetched once
 * per page and shared by every player on it: a wall of tiles makes one
 * request, and a page with no dewarped camera makes none.
 *
 * Until the list arrives, and if it cannot be fetched, the table is the
 * built-in profiles, so a camera on a built-in model dewarps at once and
 * never loses its dewarp to a failed request.
 */

/** A profile as the API lists it, with where it comes from. */
export interface ListedProfile extends DewarpProfile {
  /** The API has a compiled-in copy of this slug. */
  builtin: boolean
  /** There is a `dewarp_profiles` row (false = the built-in fallback). */
  stored: boolean
}

export interface ProfilesState {
  table: ProfileTable
  /** As listed by the API; the built-ins until then. */
  list: Array<ListedProfile>
  /** The request has finished, whether it worked or not. */
  settled: boolean
  /** The list came from the API (false = built-ins only). */
  fromApi: boolean
}

const INITIAL: ProfilesState = {
  table: BUILTIN_TABLE,
  list: BUILTIN_PROFILES.map((p) => ({ ...p, builtin: true, stored: false })),
  settled: false,
  fromApi: false,
}

let state: ProfilesState = INITIAL
let inflight: Promise<void> | null = null
const listeners = new Set<() => void>()

function set(next: ProfilesState) {
  state = next
  for (const l of listeners) l()
}

/**
 * Fetch the list (once; `force` fetches again, after an admin's change).
 * Never rejects: on failure the table stays as it was.
 */
export function loadDewarpProfiles(force = false): Promise<void> {
  if (inflight) return inflight
  if (state.fromApi && !force) return Promise.resolve()
  inflight = fetchDewarpProfiles()
    .then((list) => {
      // A built-in the API did not list is still usable, as in the API.
      const table = new Map(BUILTIN_TABLE)
      for (const p of list) table.set(p.slug, p)
      set({ table, list, settled: true, fromApi: true })
    })
    .catch(() => {
      set({ ...state, settled: true })
    })
    .finally(() => {
      inflight = null
    })
  return inflight
}

function subscribe(l: () => void) {
  listeners.add(l)
  return () => {
    listeners.delete(l)
  }
}

/**
 * The profile table for a component. The list is only requested while
 * `enabled` (a player with a projection, an admin form), so pages without a
 * dewarped camera behave exactly as before.
 */
export function useDewarpProfiles(enabled: boolean): ProfilesState {
  const s = useSyncExternalStore(
    subscribe,
    () => state,
    () => INITIAL,
  )
  useEffect(() => {
    if (enabled) void loadDewarpProfiles()
  }, [enabled])
  return s
}

/** A one-profile table: resolve against exactly this profile (a draft). */
export function singleProfile(p: DewarpProfile): ProfileTable {
  return profileTable([p])
}
