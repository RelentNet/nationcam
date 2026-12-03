import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { Aperture, Copy, Download, Pencil, Trash2, Upload } from 'lucide-react'
import type { DewarpProfile, Projection } from '@/lib/dewarp/projection'
import type { ListedProfile } from '@/lib/dewarp/profiles'
import type { Video } from '@/lib/types'
import type { FormMsg } from '@/components/dashboardUi'
import {
  ActionBtn,
  ConfirmDeleteDialog,
  DataList,
  FormField,
  ModalShell,
  PanelHeader,
  SelectField,
  StatusBanner,
  staggerStyle,
  useAutoHide,
} from '@/components/dashboardUi'
import Button from '@/components/Button'
import StreamPlayer from '@/components/StreamPlayer'
import {
  LIMITS,
  PROFILE_FIELDS,
  PROFILE_NUMBER_KEYS,
  exportProfile,
  parseProfile,
} from '@/lib/dewarp/projection'
import { loadDewarpProfiles, useDewarpProfiles } from '@/lib/dewarp/profiles'
import {
  createDewarpProfile,
  deleteDewarpProfile,
  fetchDewarpProfileUsage,
  updateDewarpProfile,
} from '@/lib/api'

/* ════════════════════════════════════════════════
   Dewarp profiles — the camera models a camera's
   dewarp setting can name. A profile is a model's
   sensor layout, lens calibration and default
   window; it is a row the API stores, so one can
   be made, tuned against a live camera, exported
   as a JSON file and imported elsewhere.
   ════════════════════════════════════════════════ */

type Draft = Record<
  'slug' | 'label' | (typeof PROFILE_NUMBER_KEYS)[number],
  string
>

function draftFrom(p: DewarpProfile): Draft {
  const out = { slug: p.slug, label: p.label } as Draft
  // Shortest form that reads back as the same number (16/9 shows in full).
  for (const key of PROFILE_NUMBER_KEYS) out[key] = String(p[key])
  return out
}

/** A starting point for a new profile: a plain four-sensor layout. */
const NEW_PROFILE: DewarpProfile = {
  slug: '',
  label: '',
  sensors: 4,
  panel_aspect: 16 / 9,
  spacing: 45,
  focal: 1,
  k1: 0,
  k2: 0,
  sensor_pitch: 0,
  center_y: 0.5,
  blend: 2,
  hfov: 180,
  vfov: 90,
  vshift: 0,
}

/** The draft as the API would take it, or the first problem with it. */
function build(draft: Draft): { profile?: DewarpProfile; error?: string } {
  const obj: Record<string, unknown> = {
    slug: draft.slug.trim(),
    label: draft.label.trim(),
  }
  for (const key of PROFILE_NUMBER_KEYS) {
    const raw = draft[key].trim()
    const field = PROFILE_FIELDS.find((f) => f.key === key)
    if (raw === '' || !Number.isFinite(Number(raw))) {
      return { error: `${field?.label ?? key} needs a number.` }
    }
    obj[key] = Number(raw)
  }
  return parseProfile(obj)
}

function download(p: DewarpProfile) {
  const url = URL.createObjectURL(
    new Blob([exportProfile(p)], { type: 'application/json' }),
  )
  const a = document.createElement('a')
  a.href = url
  a.download = `${p.slug}.dewarp-profile.json`
  document.body.appendChild(a)
  a.click()
  a.remove()
  URL.revokeObjectURL(url)
}

/** What the editor was opened for. */
type Editing = {
  mode: 'create' | 'update'
  profile: DewarpProfile
  /** Where the numbers came from, shown above the form. */
  note?: string
}

export default function DewarpProfilesPanel({
  videos,
  getToken,
  onSuccess,
}: {
  /** Every camera, for the preview picker. */
  videos: Array<Video>
  getToken: () => Promise<string | null>
  /** A profile changed: cameras that use it may look different. */
  onSuccess: () => void
}) {
  const { list, settled, fromApi } = useDewarpProfiles(true)
  const [usage, setUsage] = useState<Record<string, number>>({})
  const [editing, setEditing] = useState<Editing | null>(null)
  const [confirmDelete, setConfirmDelete] = useState<ListedProfile | null>(null)
  const [deleting, setDeleting] = useState(false)
  const [msg, setMsg] = useState<FormMsg>(null)
  useAutoHide(msg, setMsg)
  const fileRef = useRef<HTMLInputElement>(null)

  const loadUsage = useCallback(async () => {
    try {
      setUsage(await fetchDewarpProfileUsage(await getToken()))
    } catch {
      // The counts are a convenience; the API still refuses a bad delete.
    }
  }, [getToken])

  useEffect(() => {
    // Another admin may have changed the list since this page loaded it.
    void loadDewarpProfiles(true)
    void loadUsage()
  }, [loadUsage])

  const changed = async () => {
    await Promise.all([loadDewarpProfiles(true), loadUsage()])
    onSuccess()
  }

  const handleDelete = async () => {
    if (!confirmDelete) return
    setDeleting(true)
    try {
      await deleteDewarpProfile(confirmDelete.slug, await getToken())
      setMsg({
        text: confirmDelete.builtin
          ? `${confirmDelete.label} is back to its built-in numbers.`
          : `${confirmDelete.label} deleted.`,
        ok: true,
      })
      await changed()
    } catch (err) {
      setMsg({
        text: err instanceof Error ? err.message : 'Failed to delete profile.',
        ok: false,
      })
    } finally {
      setConfirmDelete(null)
      setDeleting(false)
    }
  }

  const handleImport = async (file: File) => {
    let parsed: unknown
    try {
      if (file.size > 16 * 1024) throw new Error('too large')
      parsed = JSON.parse(await file.text())
    } catch {
      setMsg({ text: `${file.name} is not a profile file.`, ok: false })
      return
    }
    const res = parseProfile(parsed)
    if (res.error !== undefined) {
      setMsg({ text: `${file.name}: ${res.error}`, ok: false })
      return
    }
    const existing = list.find((p) => p.slug === res.profile.slug)
    const cameras = usage[res.profile.slug] ?? 0
    setEditing({
      mode: existing ? 'update' : 'create',
      profile: res.profile,
      note: existing
        ? `From ${file.name}. Saving replaces "${existing.label}"${
            cameras > 0
              ? `, which ${cameras === 1 ? '1 camera uses' : `${cameras} cameras use`}`
              : ''
          }.`
        : `From ${file.name}. Nothing is stored until you save.`,
    })
  }

  return (
    <>
      <div className="space-y-4">
        <PanelHeader
          title="Dewarp profiles"
          subtitle="Camera models for multi-sensor and wide-angle cameras: sensor layout, lens calibration and default view. A camera picks one in its Dewarp settings."
          showCreate={false}
          onToggleCreate={() =>
            setEditing({ mode: 'create', profile: NEW_PROFILE })
          }
          createLabel="New Profile"
        />
        <div className="-mt-2 flex flex-wrap items-center gap-3">
          <Button
            variant="secondary"
            size="sm"
            onClick={() => fileRef.current?.click()}
          >
            <Upload size={15} />
            Import profile
          </Button>
          <input
            ref={fileRef}
            type="file"
            accept="application/json,.json"
            className="hidden"
            onChange={(e) => {
              const file = e.target.files?.[0]
              e.target.value = '' // the same file can be picked again
              if (file) void handleImport(file)
            }}
          />
          {settled && !fromApi && (
            <span className="text-xs text-subtext1">
              The profile list could not be loaded; showing the built-in
              profiles only.
            </span>
          )}
        </div>

        {msg && <StatusBanner msg={msg} />}

        <DataList
          loading={!settled}
          empty={list.length === 0}
          emptyIcon={Aperture}
          emptyText="No profiles yet"
        >
          {list.map((p, i) => {
            const cameras = usage[p.slug] ?? 0
            return (
              <div
                key={p.slug}
                className="group flex items-center gap-4 px-4 py-4 transition-colors duration-150 hover:bg-surface1/40 sm:px-5"
                style={staggerStyle(i)}
              >
                <Aperture size={18} className="shrink-0 text-accent" />
                <div className="min-w-0 flex-1">
                  <p className="mb-0 truncate font-display text-sm font-semibold text-text sm:text-body">
                    {p.label}
                  </p>
                  <div className="mt-0.5 flex flex-wrap items-center gap-x-2 gap-y-1 font-mono text-[11px] text-overlay2">
                    <span className="rounded bg-accent/10 px-1.5 py-px text-accent">
                      {p.slug}
                    </span>
                    <span>
                      {p.sensors} {p.sensors === 1 ? 'sensor' : 'sensors'}
                    </span>
                    <span>
                      {cameras === 1 ? '1 camera' : `${cameras} cameras`}
                    </span>
                    {!p.stored && (
                      <span title="There is no stored row for this profile; the numbers compiled into the API are in use. Saving it stores a row.">
                        built-in numbers
                      </span>
                    )}
                  </div>
                </div>
                <div className="flex shrink-0 items-center gap-1 opacity-0 transition-opacity duration-150 group-focus-within:opacity-100 group-hover:opacity-100">
                  <ActionBtn
                    icon={Pencil}
                    onClick={() => setEditing({ mode: 'update', profile: p })}
                    label="Edit"
                  />
                  <ActionBtn
                    icon={Copy}
                    onClick={() =>
                      setEditing({
                        mode: 'create',
                        profile: {
                          ...p,
                          slug: '',
                          label: `${p.label} (copy)`.slice(0, 120),
                        },
                        note: `A copy of "${p.label}". Give it its own slug.`,
                      })
                    }
                    label="Duplicate"
                  />
                  <ActionBtn
                    icon={Download}
                    onClick={() => download(p)}
                    label="Export"
                  />
                  {p.stored && (
                    <ActionBtn
                      icon={Trash2}
                      onClick={() => setConfirmDelete(p)}
                      label={p.builtin ? 'Reset to built-in' : 'Delete'}
                      variant="danger"
                    />
                  )}
                </div>
              </div>
            )
          })}
        </DataList>
      </div>

      {confirmDelete && (
        <ConfirmDeleteDialog
          name={confirmDelete.label}
          deleting={deleting}
          onConfirm={handleDelete}
          onCancel={() => setConfirmDelete(null)}
        />
      )}
      {editing && (
        <ProfileEditor
          key={`${editing.mode}:${editing.profile.slug}:${editing.note ?? ''}`}
          editing={editing}
          cameras={usage[editing.profile.slug] ?? 0}
          videos={videos}
          getToken={getToken}
          onSaved={async (label) => {
            setEditing(null)
            setMsg({ text: `${label} saved.`, ok: true })
            await changed()
          }}
          onClose={() => setEditing(null)}
        />
      )}
    </>
  )
}

/* ──── Editor: the numbers, and a live preview against a camera ──── */

const GROUPS: Array<{
  id: (typeof PROFILE_FIELDS)[number]['group']
  title: string
  body: string
}> = [
  {
    id: 'layout',
    title: 'Sensor layout',
    body: 'How the frame the camera sends is divided.',
  },
  {
    id: 'calibration',
    title: 'Lens calibration',
    body: 'Tune these against the preview until straight lines are straight and objects meet across each seam.',
  },
  {
    id: 'window',
    title: 'Default view',
    body: 'What a camera shows before it is tuned. Each camera can set its own.',
  },
]

function ProfileEditor({
  editing,
  cameras,
  videos,
  getToken,
  onSaved,
  onClose,
}: {
  editing: Editing
  /** Cameras that use the profile being edited. */
  cameras: number
  videos: Array<Video>
  getToken: () => Promise<string | null>
  onSaved: (label: string) => void
  onClose: () => void
}) {
  const isNew = editing.mode === 'create'
  const [draft, setDraft] = useState(() => draftFrom(editing.profile))
  const [saving, setSaving] = useState(false)
  const [msg, setMsg] = useState<FormMsg>(null)
  const set = (key: keyof Draft, v: string) =>
    setDraft((d) => ({ ...d, [key]: v }))

  const built = useMemo(() => build(draft), [draft])

  // The preview keeps showing the last valid numbers while a field is
  // half-typed, and needs no slug or label to work.
  const lastGood = useRef<DewarpProfile | null>(null)
  const previewProfile = useMemo(() => {
    const res = build({
      ...draft,
      slug: draft.slug.trim() || 'draft',
      label: draft.label.trim() || 'Draft',
    })
    if (res.profile) lastGood.current = res.profile
    return lastGood.current
  }, [draft])

  // Cameras already on this profile come first: they are what it is for.
  const cameraOptions = useMemo(() => {
    const own = (v: Video) => v.projection?.profile === editing.profile.slug
    return [...videos]
      .sort(
        (a, b) =>
          Number(own(b)) - Number(own(a)) || a.title.localeCompare(b.title),
      )
      .map((v) => ({
        value: v.video_id,
        label: own(v) ? `${v.title} (uses this profile)` : v.title,
      }))
  }, [videos, editing.profile.slug])
  const [cameraId, setCameraId] = useState<number | null>(null)
  const camera = videos.find((v) => v.video_id === cameraId) ?? null

  // The camera's own mount tuning (tilt, roll, window) is kept when it is
  // already on this profile, so the preview is what its viewers will get.
  // Its lens overrides are left out: they would hide the numbers being edited.
  const previewProjection = useMemo((): Projection | null => {
    if (!previewProfile) return null
    const out: Projection = { profile: previewProfile.slug }
    const own = camera?.projection
    if (own && own.profile === editing.profile.slug) {
      for (const key of ['tilt', 'roll', 'hfov', 'vfov', 'vshift'] as const) {
        if (typeof own[key] === 'number') out[key] = own[key]
      }
    }
    return out
  }, [previewProfile, camera, editing.profile.slug])

  const save = async () => {
    if (!built.profile) {
      setMsg({ text: built.error ?? 'Check the fields.', ok: false })
      return
    }
    setSaving(true)
    setMsg(null)
    try {
      const token = await getToken()
      if (isNew) await createDewarpProfile(built.profile, token)
      else await updateDewarpProfile(built.profile, token)
      onSaved(built.profile.label)
    } catch (err) {
      setMsg({
        text: err instanceof Error ? err.message : 'Failed to save profile.',
        ok: false,
      })
      setSaving(false)
    }
  }

  return (
    <ModalShell
      title={isNew ? 'New dewarp profile' : `Edit ${editing.profile.label}`}
      onClose={onClose}
      wide
    >
      <div className="space-y-5">
        {editing.note && (
          <p className="mb-0 rounded-md border border-border bg-surface0 px-3 py-2 text-sm text-subtext1">
            {editing.note}
          </p>
        )}
        {!isNew && cameras > 0 && (
          <p className="mb-0 text-sm text-subtext1">
            {cameras === 1 ? '1 camera uses' : `${cameras} cameras use`} this
            profile. Saving changes their live picture and every new still.
          </p>
        )}

        <div className="grid gap-4 sm:grid-cols-2">
          <FormField
            label="Name"
            value={draft.label}
            onChange={(v) => set('label', v)}
            placeholder="e.g. AXIS P3807-PVE (client dewarp, 4 sensors)"
          />
          {isNew ? (
            <FormField
              label="Slug (what cameras store; cannot be changed later)"
              value={draft.slug}
              onChange={(v) => set('slug', v.toLowerCase())}
              placeholder="e.g. axis-p3807-pve"
            />
          ) : (
            <div>
              <p className="mb-1.5 text-sm font-medium text-text">Slug</p>
              <p className="mb-0 font-mono text-sm text-subtext1">
                {draft.slug}
              </p>
            </div>
          )}
        </div>

        {GROUPS.map((g) => (
          <fieldset key={g.id} className="space-y-3">
            <legend className="text-sm font-semibold text-text">
              {g.title}
            </legend>
            <p className="mb-0 text-xs text-subtext1">{g.body}</p>
            <div className="grid grid-cols-2 gap-3 sm:grid-cols-4">
              {PROFILE_FIELDS.filter((f) => f.group === g.id).map((f) => (
                <div
                  key={f.key}
                  title={`${f.hint} ${LIMITS[f.key].min} to ${LIMITS[f.key].max}.`}
                >
                  <FormField
                    label={f.label}
                    type="number"
                    value={draft[f.key]}
                    onChange={(v) => set(f.key, v)}
                    placeholder={`${LIMITS[f.key].min} to ${LIMITS[f.key].max}`}
                  />
                </div>
              ))}
            </div>
          </fieldset>
        ))}

        <fieldset className="space-y-3">
          <legend className="text-sm font-semibold text-text">
            Live preview
          </legend>
          <p className="mb-0 text-xs text-subtext1">
            Plays a camera through the numbers above, before anything is saved.
            Pick a camera of this model.
          </p>
          {cameraOptions.length === 0 ? (
            <p className="mb-0 text-sm text-subtext1">
              There are no cameras to preview with.
            </p>
          ) : (
            <SelectField
              label="Preview camera"
              options={[{ value: 0, label: 'None' }, ...cameraOptions]}
              selectedValue={cameraId ?? 0}
              onSelect={(v) => setCameraId(Number(v) || null)}
            />
          )}
          {camera && previewProjection && previewProfile && (
            <StreamPlayer
              key={camera.video_id}
              src={camera.src}
              type={camera.type}
              autoplay
              muted
              controls
              fluid
              getToken={getToken}
              projection={previewProjection}
              dewarpProfile={previewProfile}
            />
          )}
          {camera && built.error && (
            <p className="mb-0 text-xs text-subtext1">
              {previewProfile
                ? 'Showing the last valid numbers: '
                : 'No preview yet: '}
              {built.error}
            </p>
          )}
        </fieldset>

        {msg && <StatusBanner msg={msg} />}
        <div className="flex flex-wrap items-center gap-3">
          <Button variant="primary" size="sm" onClick={save} disabled={saving}>
            {saving ? 'Saving…' : isNew ? 'Create profile' : 'Save profile'}
          </Button>
          <Button
            variant="secondary"
            size="sm"
            disabled={!built.profile}
            onClick={() => built.profile && download(built.profile)}
          >
            <Download size={15} />
            Export these numbers
          </Button>
        </div>
      </div>
    </ModalShell>
  )
}
