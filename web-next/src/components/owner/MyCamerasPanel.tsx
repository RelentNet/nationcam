import { useEffect, useMemo, useState } from 'react'
import { Link } from '@tanstack/react-router'
import {
  Eye,
  Film,
  Loader2,
  PauseCircle,
  Pencil,
  PlayCircle,
  Trash2,
} from 'lucide-react'
import type { OwnerSublocation, OwnerVideo } from '@/lib/types'
import type { FormMsg } from '@/components/dashboardUi'
import { isPrivateCamera } from '@/lib/types'
import { photoEvery } from '@/lib/capture'
import {
  AboutField,
  ActionBtn,
  ConfirmDeleteDialog,
  CreatePanel,
  DataList,
  FormField,
  FormFooter,
  ModalShell,
  PanelHeader,
  PanelHeaderStatic,
  SelectField,
  staggerStyle,
  useAutoHide,
} from '@/components/dashboardUi'
import {
  OwnerCameraThumb,
  ReviewNote,
  StatusPill,
  VisibilityPill,
} from '@/components/owner/ownerUi'
import {
  createMyVideo,
  deleteMyVideo,
  pauseMyVideo,
  resumeMyVideo,
  updateMyVideo,
} from '@/lib/api'
import { useAuth } from '@/hooks/useAuth'
import EmbedSnippet from '@/components/EmbedSnippet'

/* ════════════════════════════════════════════════
   My Cameras Panel (DAN-41) — the owner's own
   cameras, any status. Add form: title, RTSP URL, a
   location picker limited to the owner's own approved
   or pending locations, and about. Pause/Resume, edit
   title/about, delete with confirm.
   ════════════════════════════════════════════════ */

export default function MyCamerasPanel({
  videos,
  locations,
  canEdit,
  loading,
  loadError,
  onChanged,
  openCreate = 0,
}: {
  /** Bumped by the dashboard's "Add camera" shortcut: opens the add form. */
  openCreate?: number
  /** This account's cameras only (the dashboard fetches and filters). */
  videos: Array<OwnerVideo>
  /** This account's locations, for the add form's picker. */
  locations: Array<OwnerSublocation>
  /** False for a viewer: no add, edit, pause, resume, delete or embed. */
  canEdit: boolean
  loading: boolean
  loadError: string | null
  /** Re-fetch the dashboard's owner data (cameras, locations, limits line)
   *  after a write. */
  onChanged: () => Promise<void>
}) {
  const { getToken } = useAuth()

  const refresh = onChanged

  const [showCreate, setShowCreate] = useState(openCreate > 0 && canEdit)
  useEffect(() => {
    if (openCreate > 0 && canEdit) setShowCreate(true)
  }, [openCreate, canEdit])
  const [title, setTitle] = useState('')
  const [rtspUrl, setRtspUrl] = useState('')
  const [sublocationId, setSublocationId] = useState<number | ''>('')
  const [about, setAbout] = useState('')
  const [submitting, setSubmitting] = useState(false)
  const [msg, setMsg] = useState<FormMsg>(null)
  useAutoHide(msg, setMsg)

  const [confirmDelete, setConfirmDelete] = useState<{
    id: number
    name: string
  } | null>(null)
  const [deleting, setDeleting] = useState(false)
  const [rowMsg, setRowMsg] = useState<FormMsg>(null)
  useAutoHide(rowMsg, setRowMsg)
  const [editing, setEditing] = useState<OwnerVideo | null>(null)
  const [busyId, setBusyId] = useState<number | null>(null)

  const sortedVideos = useMemo(
    () => [...videos].sort((a, b) => a.title.localeCompare(b.title)),
    [videos],
  )

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault()
    if (!title || !rtspUrl || !sublocationId) {
      setMsg({ text: 'Title, RTSP URL and location are required.', ok: false })
      return
    }
    setSubmitting(true)
    setMsg(null)
    try {
      const token = await getToken()
      // The camera is filed under its location's account.
      const location = locations.find(
        (l) => l.sublocation_id === Number(sublocationId),
      )
      if (!location?.account_id) {
        setMsg({ text: "Pick one of this account's locations.", ok: false })
        return
      }
      const made = await createMyVideo(
        location.account_id,
        {
          title,
          rtsp_url: rtspUrl,
          sublocation_id: Number(sublocationId),
          about: about || undefined,
        },
        token,
      )
      setMsg({
        text:
          made.status === 'active'
            ? 'Camera added. It is live now, and only people in this account can watch it.'
            : 'Camera submitted for review!',
        ok: true,
      })
      setTitle('')
      setRtspUrl('')
      setSublocationId('')
      setAbout('')
      setShowCreate(false)
      await refresh()
    } catch (err) {
      setMsg({
        text: err instanceof Error ? err.message : 'Failed to add camera.',
        ok: false,
      })
    } finally {
      setSubmitting(false)
    }
  }

  const handleDelete = async () => {
    if (!confirmDelete) return
    setDeleting(true)
    try {
      const token = await getToken()
      await deleteMyVideo(confirmDelete.id, token)
      setConfirmDelete(null)
      await refresh()
    } catch (err) {
      setRowMsg({
        text: err instanceof Error ? err.message : 'Failed to delete camera.',
        ok: false,
      })
      setConfirmDelete(null)
    } finally {
      setDeleting(false)
    }
  }

  const handleToggle = async (video: OwnerVideo) => {
    setBusyId(video.video_id)
    try {
      const token = await getToken()
      if (video.status === 'active') await pauseMyVideo(video.video_id, token)
      else await resumeMyVideo(video.video_id, token)
      await refresh()
    } catch (err) {
      setRowMsg({
        text:
          err instanceof Error ? err.message : 'Failed to update the camera.',
        ok: false,
      })
    } finally {
      setBusyId(null)
    }
  }

  return (
    <>
      <div className="space-y-4">
        {canEdit ? (
          <PanelHeader
            title="Cameras"
            subtitle="Cameras in this account — new ones enter review before going live"
            showCreate={showCreate}
            onToggleCreate={() => {
              setShowCreate(!showCreate)
              setMsg(null)
            }}
            createLabel="Add Camera"
          />
        ) : (
          <PanelHeaderStatic
            title="Cameras"
            subtitle="Cameras you can watch in this account"
          />
        )}

        {canEdit && showCreate && (
          <CreatePanel>
            {locations.length === 0 ? (
              <p className="mb-0 text-sm text-subtext0">
                Add a location first — a camera has to belong to one of your
                locations.
              </p>
            ) : (
              <form onSubmit={handleSubmit} className="space-y-4">
                <FormField
                  label="Title"
                  value={title}
                  onChange={setTitle}
                  placeholder="e.g. Marina Front Cam"
                />
                <FormField
                  label="RTSP URL"
                  value={rtspUrl}
                  onChange={setRtspUrl}
                  placeholder="rtsp://user:pass@ip:554/path"
                />
                <SelectField
                  label="Location"
                  options={locations.map((l) => ({
                    value: l.sublocation_id,
                    label: l.name,
                  }))}
                  selectedValue={sublocationId}
                  onSelect={(v) => setSublocationId(Number(v))}
                />
                <AboutField value={about} onChange={setAbout} />
                <FormFooter
                  msg={msg}
                  submitting={submitting}
                  label="Submit for review"
                />
              </form>
            )}
          </CreatePanel>
        )}

        {loadError && (
          <p className="mb-0 rounded-lg bg-live/10 px-3.5 py-2.5 text-sm text-live">
            {loadError}
          </p>
        )}
        {rowMsg && (
          <p
            className={`mb-0 rounded-lg px-3.5 py-2.5 text-sm ${
              rowMsg.ok ? 'bg-teal/10 text-teal' : 'bg-live/10 text-live'
            }`}
          >
            {rowMsg.text}
          </p>
        )}

        <DataList
          loading={loading}
          empty={!loadError && sortedVideos.length === 0}
          emptyIcon={Film}
          emptyText={
            canEdit
              ? 'No cameras yet — add one to get started'
              : 'No cameras to show'
          }
        >
          {sortedVideos.map((v, i) => (
            <CameraRow
              key={v.video_id}
              video={v}
              index={i}
              canEdit={canEdit}
              getToken={getToken}
              busy={busyId === v.video_id}
              onToggle={() => handleToggle(v)}
              onEdit={() => setEditing(v)}
              onDelete={() =>
                setConfirmDelete({ id: v.video_id, name: v.title })
              }
            />
          ))}
        </DataList>
      </div>

      {confirmDelete && (
        <ConfirmDeleteDialog
          name={confirmDelete.name}
          deleting={deleting}
          onConfirm={handleDelete}
          onCancel={() => setConfirmDelete(null)}
        />
      )}
      {editing && (
        <EditCameraModal
          video={editing}
          getToken={getToken}
          onSuccess={() => {
            setEditing(null)
            refresh()
          }}
          onClose={() => setEditing(null)}
        />
      )}
    </>
  )
}

/* ──── Camera Row ──── */

function CameraRow({
  video,
  index,
  canEdit,
  getToken,
  busy,
  onToggle,
  onEdit,
  onDelete,
}: {
  video: OwnerVideo
  index: number
  canEdit: boolean
  getToken: () => Promise<string | null>
  busy: boolean
  onToggle: () => void
  onEdit: () => void
  onDelete: () => void
}) {
  const [showEmbed, setShowEmbed] = useState(false)
  const canToggle = video.status === 'active' || video.status === 'paused'
  const isPrivate = isPrivateCamera(video)
  // A private camera is never embeddable (the embed route 404s for it).
  const canEmbed =
    canEdit &&
    !isPrivate &&
    video.status !== 'pending' &&
    video.status !== 'rejected' &&
    Boolean(video.sublocation_slug)
  // Watch needs a live camera in an approved place: its public page, or the
  // member-only page for a private one (DAN-383).
  const canWatch =
    (video.status === 'active' || video.status === 'paused') &&
    (video.sublocation_id === null || video.sublocation_status === 'approved')
  const watchClass =
    'inline-flex items-center gap-1 text-xs font-medium text-accent-ink hover:underline'

  return (
    <div style={staggerStyle(index)}>
      <div className="flex items-start gap-3 px-4 py-4 transition-colors duration-150 hover:bg-surface1/40 sm:gap-4 sm:px-5">
        <OwnerCameraThumb video={video} getToken={getToken} />
        <div className="min-w-0 flex-1">
          <div className="flex flex-wrap items-center gap-2">
            <p className="mb-0 min-w-0 truncate font-display text-sm font-semibold text-text sm:text-body">
              {video.title}
            </p>
            <StatusPill status={video.status} />
            <VisibilityPill isPrivate={isPrivate} />
          </div>
          <p className="mb-0 mt-0.5 truncate text-xs text-subtext0">
            {video.state_name}
            {video.sublocation_name ? ` · ${video.sublocation_name}` : ''}
            {' · '}
            {photoEvery(video.capture_interval_minutes)}
          </p>
          <ReviewNote note={video.review_note} />
          <div className="mt-1.5 flex flex-wrap items-center gap-x-4 gap-y-1">
            {canWatch &&
              (isPrivate ? (
                <Link
                  to="/dashboard/cameras/$videoId"
                  params={{ videoId: String(video.video_id) }}
                  className={watchClass}
                >
                  <Eye size={13} />
                  Watch
                </Link>
              ) : (
                video.sublocation_slug && (
                  <Link
                    to="/locations/$slug/$sublocationSlug/$cameraSlug"
                    params={{
                      slug: video.state_slug,
                      sublocationSlug: video.sublocation_slug,
                      cameraSlug: video.slug,
                    }}
                    className={watchClass}
                  >
                    <Eye size={13} />
                    Watch
                  </Link>
                )
              ))}
            {canEmbed && (
              <button
                type="button"
                onClick={() => setShowEmbed((s) => !s)}
                className="text-xs font-medium text-accent-ink hover:underline"
              >
                {showEmbed ? 'Hide embed code' : 'Embed code'}
              </button>
            )}
          </div>
        </div>
        {canEdit && (
          <div className="flex shrink-0 flex-col items-center gap-1 sm:flex-row">
            {canToggle && (
              <ActionBtn
                icon={video.status === 'active' ? PauseCircle : PlayCircle}
                onClick={onToggle}
                label={video.status === 'active' ? 'Pause' : 'Resume'}
              />
            )}
            {busy && (
              <Loader2 size={14} className="animate-spin text-subtext0" />
            )}
            <ActionBtn icon={Pencil} onClick={onEdit} label="Edit" />
            <ActionBtn
              icon={Trash2}
              onClick={onDelete}
              label="Delete"
              variant="danger"
            />
          </div>
        )}
      </div>
      {showEmbed && video.sublocation_slug && (
        <div className="px-4 pb-4 sm:px-5">
          <EmbedSnippet
            stateSlug={video.state_slug}
            sublocationSlug={video.sublocation_slug}
            cameraSlug={video.slug}
            title={video.title}
          />
        </div>
      )}
    </div>
  )
}

/* ──── Edit Camera Modal (title + about only — an owner never edits the
   source, sublocation or status directly) ──── */

function EditCameraModal({
  video,
  getToken,
  onSuccess,
  onClose,
}: {
  video: OwnerVideo
  getToken: () => Promise<string | null>
  onSuccess: () => void
  onClose: () => void
}) {
  const [title, setTitle] = useState(video.title)
  const [about, setAbout] = useState(video.about)
  const [submitting, setSubmitting] = useState(false)
  const [msg, setMsg] = useState<FormMsg>(null)
  useAutoHide(msg, setMsg)

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault()
    if (!title) {
      setMsg({ text: 'Title is required.', ok: false })
      return
    }
    setSubmitting(true)
    setMsg(null)
    try {
      const token = await getToken()
      await updateMyVideo(video.video_id, { title, about }, token)
      onSuccess()
    } catch (err) {
      setMsg({
        text: err instanceof Error ? err.message : 'Failed to update camera.',
        ok: false,
      })
    } finally {
      setSubmitting(false)
    }
  }

  return (
    <ModalShell title="Edit Camera" onClose={onClose}>
      <form onSubmit={handleSubmit} className="space-y-4">
        <FormField
          label="Title"
          value={title}
          onChange={setTitle}
          placeholder="Camera title"
        />
        <AboutField value={about} onChange={setAbout} />
        <FormFooter msg={msg} submitting={submitting} label="Save Changes" />
      </form>
    </ModalShell>
  )
}
