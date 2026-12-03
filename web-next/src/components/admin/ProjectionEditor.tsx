import { useState } from 'react'
import type { Projection } from '@/lib/dewarp/projection'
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
 * Saved on its own (`PUT /videos/{id}/projection`), apart from the form above.
 */

const PROFILE_OPTIONS = Object.entries(PROFILES).map(([value, p]) => ({
  value,
  label: p.label,
}))

type TuningKey = (typeof TUNING_FIELDS)[number]['key']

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
    // Calibration overrides are not editable here; keep any already stored.
    const next: Projection = { ...(saved ?? {}), profile }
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
