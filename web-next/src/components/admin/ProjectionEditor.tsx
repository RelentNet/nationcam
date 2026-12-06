import { useState } from 'react'
import type { Projection, SensorCal } from '@/lib/dewarp/projection'
import type { Video } from '@/lib/types'
import type { FormMsg } from '@/components/dashboardUi'
import {
  FormField,
  SelectField,
  StatusBanner,
  ToggleRow,
  useAutoHide,
} from '@/components/dashboardUi'
import { PROFILES, TUNING_FIELDS } from '@/lib/dewarp/projection'
import { setVideoProjection } from '@/lib/api'
import StreamPlayer from '@/components/StreamPlayer'

/**
 * Per-camera dewarp setting (DAN-567), inside the admin Edit Camera dialog.
 * Off means the camera plays untouched. On picks the camera model's profile
 * and, optionally, tunes it for this installation; the preview plays the
 * live stream through the draft so tilt can be set by eye before saving.
 * Saved on its own (`PUT /cameras/{id}/projection`), apart from the form above.
 */

const PROFILE_OPTIONS = Object.entries(PROFILES).map(([value, p]) => ({
  value,
  label: p.label,
}))

type TuningKey = (typeof TUNING_FIELDS)[number]['key']

const CAL_KEYS = ['yaw', 'pitch', 'roll', 'cx', 'cy', 'scale'] as const

/** The stored per-sensor calibration as editable text ('' = profile's own). */
function calText(p: Projection | null | undefined): string {
  return p?.sensor_cal ? JSON.stringify(p.sensor_cal) : ''
}

/**
 * Parse the per-sensor calibration box: a JSON list with one object per
 * sensor. The API checks the ranges; this catches typos before a save.
 */
function parseCal(
  text: string,
  sensors: number,
): { cal?: Array<SensorCal>; error?: string } {
  const raw = text.trim()
  if (raw === '') return {}
  let v: unknown
  try {
    v = JSON.parse(raw)
  } catch {
    return { error: 'Per-sensor calibration is not valid JSON.' }
  }
  if (!Array.isArray(v) || v.length !== sensors) {
    return {
      error: `Per-sensor calibration needs ${sensors} entries, one per sensor.`,
    }
  }
  for (const entry of v) {
    if (typeof entry !== 'object' || entry === null || Array.isArray(entry)) {
      return { error: 'Each sensor entry must be an object like {"yaw":0.5}.' }
    }
    for (const [k, n] of Object.entries(entry)) {
      if (!(CAL_KEYS as ReadonlyArray<string>).includes(k)) {
        return { error: `Unknown per-sensor field "${k}".` }
      }
      if (typeof n !== 'number' || !Number.isFinite(n)) {
        return { error: `Per-sensor field "${k}" must be a number.` }
      }
    }
  }
  return { cal: v as Array<SensorCal> }
}

function draftFrom(
  p: Projection | null | undefined,
): Record<TuningKey, string> {
  const out = {} as Record<TuningKey, string>
  for (const f of TUNING_FIELDS) {
    const v = p?.[f.key]
    out[f.key] = typeof v === 'number' ? String(v) : ''
  }
  return out
}

export default function ProjectionEditor({
  video,
  getToken,
  onSaved,
}: {
  video: Video
  getToken: () => Promise<string | null>
  onSaved: () => void
}) {
  const saved = video.projection ?? null
  const [enabled, setEnabled] = useState(saved !== null)
  const [profile, setProfile] = useState(
    saved?.profile ?? PROFILE_OPTIONS[0].value,
  )
  const [tuning, setTuning] = useState(() => draftFrom(saved))
  const [cal, setCal] = useState(() => calText(saved))
  // Unset in the stored projection means "as the profile says".
  const [matchColor, setMatchColor] = useState<boolean | null>(
    typeof saved?.match_color === 'boolean' ? saved.match_color : null,
  )
  const [preview, setPreview] = useState(false)
  const [saving, setSaving] = useState(false)
  const [msg, setMsg] = useState<FormMsg>(null)
  useAutoHide(msg, setMsg)

  // A profile this build does not list (set through the API by a newer
  // release) is kept selectable rather than silently replaced.
  const options = PROFILE_OPTIONS.some((o) => o.value === profile)
    ? PROFILE_OPTIONS
    : [...PROFILE_OPTIONS, { value: profile, label: `${profile} (unknown)` }]

  /** The draft as it would be stored, or a message naming the bad field. */
  const build = (): { projection: Projection | null; error?: string } => {
    if (!enabled) return { projection: null }
    // The lens overrides are not editable here; keep any already stored.
    const next: Projection = { ...(saved ?? {}), profile }
    const sensors = Object.prototype.hasOwnProperty.call(PROFILES, profile)
      ? PROFILES[profile].sensors
      : 0
    const parsed = parseCal(cal, sensors)
    if (parsed.error) return { projection: null, error: parsed.error }
    if (parsed.cal) next.sensor_cal = parsed.cal
    else delete next.sensor_cal
    if (matchColor === null) delete next.match_color
    else next.match_color = matchColor
    for (const f of TUNING_FIELDS) {
      const raw = tuning[f.key].trim()
      if (raw === '') {
        delete next[f.key]
        continue
      }
      const n = Number(raw)
      if (!Number.isFinite(n) || n < f.min || n > f.max) {
        return {
          projection: null,
          error: `${f.label} must be between ${f.min} and ${f.max}.`,
        }
      }
      next[f.key] = n
    }
    return { projection: next }
  }

  const profileMatchesColor = Object.prototype.hasOwnProperty.call(
    PROFILES,
    profile,
  )
    ? PROFILES[profile].match_color
    : false

  const draft = build()

  const save = async () => {
    if (draft.error) {
      setMsg({ text: draft.error, ok: false })
      return
    }
    setSaving(true)
    setMsg(null)
    try {
      await setVideoProjection(
        video.video_id,
        draft.projection,
        await getToken(),
      )
      setMsg({
        text: draft.projection ? 'Dewarp saved.' : 'Dewarp turned off.',
        ok: true,
      })
      onSaved()
    } catch (err) {
      setMsg({
        text: err instanceof Error ? err.message : 'Failed to save dewarp.',
        ok: false,
      })
    } finally {
      setSaving(false)
    }
  }

  return (
    <section className="mt-6 space-y-4 border-t border-overlay0 pt-5">
      <ToggleRow
        label="Dewarp"
        description="For cameras that send an uncorrected multi-sensor or wide-angle picture. The player and every still are corrected with the profile below."
        checked={enabled}
        onChange={setEnabled}
      />
      {enabled && (
        <>
          <SelectField
            label="Camera profile"
            options={options}
            selectedValue={profile}
            onSelect={(v) => setProfile(String(v))}
          />
          <div className="grid grid-cols-2 gap-3 sm:grid-cols-3">
            {TUNING_FIELDS.map((f) => (
              <div key={f.key} title={f.hint}>
                <FormField
                  label={`${f.label} (°)`}
                  type="number"
                  value={tuning[f.key]}
                  onChange={(v) => setTuning((t) => ({ ...t, [f.key]: v }))}
                  placeholder="Profile default"
                />
              </div>
            ))}
          </div>
          <p className="mb-0 text-xs text-subtext0">
            Leave every field empty for the full picture, as the camera's own
            dewarp shows it. Tilt levels a bowed horizon (negative when the
            camera is aimed below it) but leaves empty corners, so narrow the
            height of view with it.
          </p>
          <ToggleRow
            label="Match colours between sensors"
            description="Evens out brightness and tint where the camera's sensors meet, measured live from the picture. Turn off to show each sensor exactly as the camera sent it."
            checked={matchColor ?? profileMatchesColor}
            onChange={setMatchColor}
          />
          <details className="text-xs text-subtext0">
            <summary className="cursor-pointer text-subtext1">
              Per-sensor calibration (advanced)
            </summary>
            <p className="mt-2 mb-2">
              Corrects each sensor of this unit on its own, left to right. Leave
              empty to use the profile's calibration. One entry per sensor;
              fields: yaw, pitch and roll in degrees, cx and cy (centre shift in
              panel widths), scale (focal offset). Example for four sensors:{' '}
              <code>{'[{"yaw":-0.4,"pitch":-0.6},{},{},{"roll":0.2}]'}</code>
            </p>
            <textarea
              value={cal}
              onChange={(e) => setCal(e.target.value)}
              rows={3}
              spellCheck={false}
              placeholder="Profile default"
              aria-label="Per-sensor calibration (JSON)"
              className="w-full rounded-lg border border-overlay0 bg-surface0 px-3 py-2 font-mono text-xs text-text"
            />
          </details>
          {preview ? (
            <StreamPlayer
              src={video.src}
              type={video.type}
              autoplay
              muted
              controls
              fluid
              getToken={getToken}
              projection={draft.error ? null : draft.projection}
            />
          ) : (
            <button
              type="button"
              onClick={() => setPreview(true)}
              className="rounded-lg border border-overlay0 bg-surface0 px-3 py-1.5 font-mono text-xs text-subtext1 transition-colors hover:border-accent/40 hover:text-accent"
            >
              Preview live with these settings
            </button>
          )}
        </>
      )}
      {msg && <StatusBanner msg={msg} />}
      <button
        type="button"
        onClick={save}
        disabled={saving}
        className="rounded-lg bg-accent px-4 py-2 text-sm font-semibold text-crust transition-opacity disabled:opacity-60"
      >
        {saving ? 'Saving…' : 'Save dewarp'}
      </button>
    </section>
  )
}
