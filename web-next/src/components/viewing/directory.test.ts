import { describe, expect, it } from 'vitest'
import type { Video } from '@/lib/types'
import {
  countByState,
  filterCameras,
  matchesCamera,
  plural,
} from '@/components/viewing/directory'

const cam = (id: number, stateId: number, title: string, place: string) =>
  ({
    video_id: id,
    state_id: stateId,
    title,
    sublocation_name: place,
    state_name: stateId === 1 ? 'Louisiana' : 'Michigan',
  }) as Video

const cams = [
  cam(1, 1, 'Fuel Dock', 'Venice Marina'),
  cam(2, 2, 'Court 4', 'All In Pickleball'),
  cam(3, 1, 'I-10 at Causeway', 'New Orleans'),
]

describe('directory filter', () => {
  it('matches title, location and state, ignoring case and padding', () => {
    expect(matchesCamera(cams[0], '  fuel ')).toBe(true)
    expect(matchesCamera(cams[0], 'venice')).toBe(true)
    expect(matchesCamera(cams[0], 'LOUISIANA')).toBe(true)
    expect(matchesCamera(cams[0], 'pickleball')).toBe(false)
    expect(matchesCamera(cams[0], '')).toBe(true)
  })

  it('keeps the list order and applies the state and the query together', () => {
    expect(filterCameras(cams, '', 'all').map((v) => v.video_id)).toEqual([
      1, 2, 3,
    ])
    expect(filterCameras(cams, '', 1).map((v) => v.video_id)).toEqual([1, 3])
    expect(filterCameras(cams, 'causeway', 1).map((v) => v.video_id)).toEqual([
      3,
    ])
    expect(filterCameras(cams, 'causeway', 2)).toEqual([])
  })

  it('survives a row with no location name', () => {
    const bare = { video_id: 9, state_id: 1, title: 'Pier' } as Video
    expect(matchesCamera(bare, 'pier')).toBe(true)
    expect(matchesCamera(bare, 'marina')).toBe(false)
  })

  it('counts cameras per state', () => {
    const counts = countByState(cams)
    expect(counts.get(1)).toBe(2)
    expect(counts.get(2)).toBe(1)
    expect(counts.get(3)).toBeUndefined()
  })

  it('pluralises', () => {
    expect(plural(1, 'camera')).toBe('1 camera')
    expect(plural(1200, 'camera')).toBe('1,200 cameras')
    expect(plural(0, 'still')).toBe('0 stills')
  })
})
