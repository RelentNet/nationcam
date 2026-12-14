import { useMemo, useState } from 'react'
import { Ban, Check, Code, Copy, Film, Pencil, Trash2 } from 'lucide-react'
import type { State, Sublocation, Video, Visibility } from '@/lib/types'
import type { FormMsg } from '@/components/dashboardUi'
import { isPrivateCamera } from '@/lib/types'
import {
  AboutField,
  ActionBtn,
  ConfirmDeleteDialog,
  ConfirmUnreviewedDialog,
  CreatePanel,
  DataList,
  ENTITY_SORT_OPTIONS,
  FormField,
  FormFooter,
  ListToolbar,
  ModalShell,
  PER_PAGE,
  PaginationBar,
  PanelHeader,
  RejectUnreviewedDialog,
  SelectField,
  StatusBanner,
  StatusDot,
  UnreviewedTag,
  VisibilitySwitch,
  staggerStyle,
  useAutoHide,
} from '@/components/dashboardUi'
import {
  createVideo,
  deleteVideo,
  rejectVideo,
  setVideoVisibility,
  updateVideo,
} from '@/lib/api'
import { SITE_URL, streamPoster } from '@/lib/seo'
import { photoEvery } from '@/lib/capture'
import { canRejectUnreviewed } from '@/lib/review'
import EmbedSnippet from '@/components/EmbedSnippet'
import ProjectionEditor from '@/components/admin/ProjectionEditor'
import CaptureIntervalEditor from '@/components/admin/CaptureIntervalEditor'

/* ════════════════════════════════════════════════
   Cameras Panel — moved from routes/dashboard.tsx
   during the DAN-41 admin/owner console split.
   ════════════════════════════════════════════════ */

const VIDEO_TYPE_OPTIONS = [
  { value: 'application/x-mpegURL', label: 'HLS (recommended)' },
  { value: 'video/mp4', label: 'MP4' },
  { value: 'video/webm', label: 'WebM' },
  { value: 'video/ogg', label: 'Ogg' },
  { value: 'application/dash+xml', label: 'DASH' },
]

const VIDEO_TYPE_LABELS: Record<string, string> = {
  'video/mp4': 'MP4',
  'video/webm': 'WebM',
  'video/ogg': 'Ogg',
  'application/x-mpegURL': 'HLS',
  'application/dash+xml': 'DASH',
}

const STATUS_OPTIONS = [
  { value: 'active', label: 'Active' },
  { value: 'inactive', label: 'Inactive' },
]

export default function CamerasPanel({
  videos: allVideos,
  states,
  sublocations,
  getToken,
  onSuccess,
  loading,
}: {
  videos: Array<Video>
  states: Array<State>
  sublocations: Array<Sublocation>
  getToken: () => Promise<string | null>
  onSuccess: () => void
  loading: boolean
}) {
  const [showCreate, setShowCreate] = useState(false)
  const [title, setTitle] = useState('')
  const [src, setSrc] = useState('')
  const [type, setType] = useState('')
  const [stateId, setStateId] = useState<number | ''>('')
  const [sublocationId, setSublocationId] = useState<number | ''>('')
  const [status, setStatus] = useState('active')
  const [about, setAbout] = useState('')
  const [stillSrc, setStillSrc] = useState('')
  const [submitting, setSubmitting] = useState(false)
  const [msg, setMsg] = useState<FormMsg>(null)

  useAutoHide(msg, setMsg)

  const [confirmDelete, setConfirmDelete] = useState<{
    id: number
    name: string
  } | null>(null)
  const [deleting, setDeleting] = useState(false)
  const [editing, setEditing] = useState<Video | null>(null)

  // Public/private switch (DAN-205/DAN-383): one request at a time per row.
  const [visBusy, setVisBusy] = useState<number | null>(null)
  const [listMsg, setListMsg] = useState<FormMsg>(null)
  useAutoHide(listMsg, setListMsg)

  // A row that was never reviewed (DAN-627) is made public only from the
  // confirm dialog, which is what sends `confirm_unreviewed`.
  const [confirmPublic, setConfirmPublic] = useState<Video | null>(null)

  const handleVisibility = async (
    v: Video,
    next: Visibility,
    confirmed = false,
  ) => {
    if (next === 'public' && v.unreviewed && !confirmed) {
      setConfirmPublic(v)
      return
    }
    setVisBusy(v.video_id)
    setListMsg(null)
    try {
      const token = await getToken()
      await setVideoVisibility(v.video_id, next, token, confirmed)
      setConfirmPublic(null)
      setListMsg({
        text: `${v.title} is now ${next}.`,
        ok: true,
      })
      onSuccess()
    } catch (err) {
      setListMsg({
        text:
          err instanceof Error ? err.message : 'Failed to change visibility.',
        ok: false,
      })
    } finally {
      setVisBusy(null)
    }
  }

  // Rejecting a camera that went live with no review (DAN-627): its stream
  // stops and the account's same address waits for a review next time.
  const [rejecting, setRejecting] = useState<Video | null>(null)
  const [rejectBusy, setRejectBusy] = useState(false)
  const handleReject = async (v: Video, note: string) => {
    setRejectBusy(true)
    setListMsg(null)
    try {
      await rejectVideo(v.video_id, note, await getToken())
      setRejecting(null)
      setListMsg({ text: `${v.title} was rejected.`, ok: true })
      onSuccess()
    } catch (err) {
      setRejecting(null)
      setListMsg({
        text: err instanceof Error ? err.message : 'Failed to reject.',
        ok: false,
      })
    } finally {
      setRejectBusy(false)
    }
  }

  // Search + sort + client-side pagination
  const [search, setSearch] = useState('')
  const [sortKey, setSortKey] = useState('a-z')
  const [page, setPage] = useState(1)

  // "New private cameras" (DAN-627): the ones that went live on a paying
  // account with no review, so staff can look at what nobody has seen. The
  // list here already holds every camera; `GET /staff/cameras?unreviewed=true`
  // is the same filter for API callers.
  const [onlyUnreviewed, setOnlyUnreviewed] = useState(false)
  const unreviewedCount = useMemo(
    () => allVideos.filter((v) => v.unreviewed).length,
    [allVideos],
  )

  const filtered = useMemo(() => {
    let result = [...allVideos]
    if (onlyUnreviewed) result = result.filter((v) => v.unreviewed)
    if (search.trim()) {
      const q = search.trim().toLowerCase()
      result = result.filter(
        (v) =>
          v.title.toLowerCase().includes(q) ||
          (v.state_name && v.state_name.toLowerCase().includes(q)) ||
          (v.sublocation_name && v.sublocation_name.toLowerCase().includes(q)),
      )
    }
    switch (sortKey) {
      case 'a-z':
        result.sort((a, b) => a.title.localeCompare(b.title))
        break
      case 'z-a':
        result.sort((a, b) => b.title.localeCompare(a.title))
        break
      case 'newest':
        result.sort(
          (a, b) =>
            new Date(b.created_at).getTime() - new Date(a.created_at).getTime(),
        )
        break
      case 'oldest':
        result.sort(
          (a, b) =>
            new Date(a.created_at).getTime() - new Date(b.created_at).getTime(),
        )
        break
    }
    return result
  }, [allVideos, search, sortKey, onlyUnreviewed])

  const total = filtered.length
  const totalPages = Math.ceil(total / PER_PAGE)
  const safePage = Math.min(page, Math.max(1, totalPages || 1))
  const videos = filtered.slice((safePage - 1) * PER_PAGE, safePage * PER_PAGE)

  const handleSearch = (v: string) => {
    setSearch(v)
    setPage(1)
  }
  const handleSort = (v: string) => {
    setSortKey(v)
    setPage(1)
  }

  const filteredSubs = sublocations.filter((s) => s.state_id === stateId)

  const handleDelete = async () => {
    if (!confirmDelete) return
    setDeleting(true)
    try {
      const token = await getToken()
      await deleteVideo(confirmDelete.id, token)
      setConfirmDelete(null)
      onSuccess()
    } catch {
      setMsg({ text: 'Failed to delete camera.', ok: false })
      setConfirmDelete(null)
    } finally {
      setDeleting(false)
    }
  }

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault()
    if (!title || !src || !type || !stateId) {
      setMsg({ text: 'Please fill in all required fields.', ok: false })
      return
    }
    setSubmitting(true)
    setMsg(null)
    try {
      const token = await getToken()
      await createVideo(
        {
          title,
          src,
          type,
          state_id: Number(stateId),
          sublocation_id: sublocationId ? Number(sublocationId) : null,
          status,
          about,
          still_src: stillSrc.trim() || undefined,
        },
        token,
      )
      setMsg({ text: 'Camera added successfully!', ok: true })
      setTitle('')
      setSrc('')
      setStillSrc('')
      setType('')
      setStateId('')
      setSublocationId('')
      setStatus('active')
      setAbout('')
      onSuccess()
    } catch (err) {
      // The API says what is wrong (a still image URL that is not https).
      setMsg({
        text:
          err instanceof Error && err.message
            ? err.message
            : 'Failed to add camera.',
        ok: false,
      })
    } finally {
      setSubmitting(false)
    }
  }

  return (
    <>
      <div className="space-y-4">
        {/* Panel header */}
        <PanelHeader
          title="Cameras"
          subtitle="Manage camera feeds and streams"
          showCreate={showCreate}
          onToggleCreate={() => {
            setShowCreate(!showCreate)
            setMsg(null)
          }}
          createLabel="Add Camera"
        />

        {/* Collapsible create form */}
        {showCreate && (
          <CreatePanel>
            <form onSubmit={handleSubmit} className="space-y-4">
              <div className="grid gap-4 sm:grid-cols-2">
                <FormField
                  label="Title"
                  value={title}
                  onChange={setTitle}
                  placeholder="e.g. Miami Beach South Cam"
                />
                <FormField
                  label="Source URL"
                  value={src}
                  onChange={setSrc}
                  placeholder="https://stream.example.com/live.m3u8"
                />
              </div>
              <FormField
                label="Still image URL (optional, for outside streams)"
                value={stillSrc}
                onChange={setStillSrc}
                placeholder="https://example.com/camera.jpg"
              />
              <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-4">
                <SelectField
                  label="Video Type"
                  options={VIDEO_TYPE_OPTIONS}
                  selectedValue={type}
                  onSelect={(v) => setType(String(v))}
                />
                <SelectField
                  label="State"
                  options={states.map((s) => ({
                    value: s.state_id,
                    label: s.name,
                  }))}
                  selectedValue={stateId}
                  onSelect={(v) => {
                    setStateId(Number(v))
                    setSublocationId('')
                  }}
                />
                {filteredSubs.length > 0 ? (
                  <SelectField
                    label="Sublocation"
                    options={filteredSubs.map((s) => ({
                      value: s.sublocation_id,
                      label: s.name,
                    }))}
                    selectedValue={sublocationId}
                    onSelect={(v) => setSublocationId(Number(v))}
                  />
                ) : (
                  <div />
                )}
                <SelectField
                  label="Status"
                  options={STATUS_OPTIONS}
                  selectedValue={status}
                  onSelect={(v) => setStatus(String(v))}
                />
              </div>
              <AboutField value={about} onChange={setAbout} />
              <FormFooter
                msg={msg}
                submitting={submitting}
                label="Add Camera"
              />
            </form>
          </CreatePanel>
        )}

        <StatusBanner msg={listMsg} />

        {(unreviewedCount > 0 || onlyUnreviewed) && (
          <button
            type="button"
            aria-pressed={onlyUnreviewed}
            data-testid="filter-unreviewed"
            onClick={() => {
              setOnlyUnreviewed((v) => !v)
              setPage(1)
            }}
            className={`inline-flex items-center gap-2 rounded-md border px-3 py-1.5 text-sm font-medium transition-colors duration-150 ${
              onlyUnreviewed
                ? 'border-accent bg-accent/10 text-accent-ink'
                : 'border-border text-subtext1 hover:text-text'
            }`}
          >
            New private cameras
            <span className="font-mono text-xs">{unreviewedCount}</span>
          </button>
        )}

        {/* List */}
        <DataList
          loading={loading}
          empty={allVideos.length === 0}
          emptyIcon={Film}
          emptyText="No cameras yet"
          toolbar={
            !loading && allVideos.length > 0 ? (
              <ListToolbar
                search={search}
                onSearchChange={handleSearch}
                sortKey={sortKey}
                onSortChange={handleSort}
                resultCount={total}
                label="cameras"
                sortOptions={ENTITY_SORT_OPTIONS}
              />
            ) : undefined
          }
        >
          {total === 0 && search ? (
            <div className="py-8 text-center">
              <p className="mb-0 text-sm text-subtext0">
                No cameras matching &ldquo;{search}&rdquo;
              </p>
            </div>
          ) : (
            <>
              {videos.map((v, i) => (
                <VideoRow
                  key={v.video_id}
                  video={v}
                  index={i}
                  states={states}
                  sublocations={sublocations}
                  visibilityBusy={visBusy === v.video_id}
                  onVisibility={(next) => handleVisibility(v, next)}
                  onReject={() => setRejecting(v)}
                  onEdit={() => setEditing(v)}
                  onDelete={() =>
                    setConfirmDelete({ id: v.video_id, name: v.title })
                  }
                />
              ))}
              <PaginationBar
                page={safePage}
                perPage={PER_PAGE}
                total={total}
                onPageChange={setPage}
              />
            </>
          )}
        </DataList>
      </div>

      {confirmPublic && (
        <ConfirmUnreviewedDialog
          name={confirmPublic.title}
          kind="camera"
          busy={visBusy === confirmPublic.video_id}
          onConfirm={() => handleVisibility(confirmPublic, 'public', true)}
          onCancel={() => setConfirmPublic(null)}
        />
      )}
      {rejecting && (
        <RejectUnreviewedDialog
          name={rejecting.title}
          kind="camera"
          busy={rejectBusy}
          onConfirm={(note) => void handleReject(rejecting, note)}
          onCancel={() => setRejecting(null)}
        />
      )}
      {confirmDelete && (
        <ConfirmDeleteDialog
          name={confirmDelete.name}
          deleting={deleting}
          onConfirm={handleDelete}
          onCancel={() => setConfirmDelete(null)}
        />
      )}
      {editing && (
        <EditVideoModal
          video={editing}
          states={states}
          sublocations={sublocations}
          getToken={getToken}
          onSuccess={() => {
            setEditing(null)
            onSuccess()
          }}
          onProjectionSaved={onSuccess}
          onClose={() => setEditing(null)}
        />
      )}
    </>
  )
}

/* ──── Camera Row ──── */

function VideoRow({
  video,
  index,
  states,
  sublocations,
  visibilityBusy,
  onVisibility,
  onReject,
  onEdit,
  onDelete,
}: {
  video: Video
  index: number
  states: Array<State>
  sublocations: Array<Sublocation>
  visibilityBusy: boolean
  onVisibility: (next: Visibility) => void
  onReject: () => void
  onEdit: () => void
  onDelete: () => void
}) {
  const typeLabel = VIDEO_TYPE_LABELS[video.type] ?? video.type
  const isActive = video.status === 'active'
  const [showEmbed, setShowEmbed] = useState(false)

  const stateSlug = states.find((s) => s.state_id === video.state_id)?.slug
  const subSlug = sublocations.find(
    (s) => s.sublocation_id === video.sublocation_id,
  )?.slug
  // A private camera has no public page, embed or directory links.
  const canEmbed = Boolean(stateSlug && subSlug) && !isPrivateCamera(video)
  const viaLocation =
    video.visibility !== 'private' && video.sublocation_visibility === 'private'

  return (
    <div style={staggerStyle(index)}>
      <div className="group flex items-center gap-4 px-4 py-4 transition-colors duration-150 hover:bg-surface1/40 sm:px-5">
        {/* Icon */}
        <Film size={18} className="text-accent" />

        {/* Info */}
        <div className="min-w-0 flex-1">
          <p className="mb-0 truncate font-display text-sm font-semibold text-text sm:text-body">
            {video.title}
          </p>
          <div className="mt-0.5 flex items-center gap-2">
            <span className="truncate text-xs text-subtext0">
              {video.state_name}
              {video.sublocation_name ? ` · ${video.sublocation_name}` : ''}
            </span>
            <span className="shrink-0 rounded bg-surface2 px-1.5 py-px font-mono text-[11px] text-subtext0">
              {typeLabel}
            </span>
            {(video.capture_interval_minutes ?? 15) < 15 && (
              <span
                className="shrink-0 rounded bg-surface2 px-1.5 py-px font-mono text-[11px] text-subtext0"
                title="How often this camera is photographed for its archive"
              >
                {photoEvery(video.capture_interval_minutes)}
              </span>
            )}
            {video.unreviewed && <UnreviewedTag />}
            {video.projection && (
              <span
                className="shrink-0 rounded bg-accent/10 px-1.5 py-px font-mono text-[11px] text-accent"
                title={`Dewarp profile: ${video.projection.profile}`}
              >
                Dewarp
              </span>
            )}
          </div>
        </div>

        {/* Visibility — always visible, unlike the hover-only actions */}
        <div className="flex shrink-0 flex-col items-end gap-1">
          <VisibilitySwitch
            value={video.visibility ?? 'public'}
            onChange={onVisibility}
            busy={visibilityBusy}
            label={video.title}
          />
          {viaLocation && (
            <span className="font-mono text-[10px] text-subtext0 uppercase">
              Private via location
            </span>
          )}
        </div>

        {/* Status */}
        <StatusDot active={isActive} label={isActive ? 'Live' : 'Off'} />

        {/* Actions */}
        {/* min-w keeps the columns aligned when a private camera has no
            Embed button */}
        <div className="flex min-w-[136px] shrink-0 items-center justify-end gap-1 opacity-0 transition-opacity duration-150 group-hover:opacity-100">
          {canEmbed && (
            <ActionBtn
              icon={Code}
              onClick={() => setShowEmbed((v) => !v)}
              label="Embed code"
            />
          )}
          {canRejectUnreviewed(video) && (
            <ActionBtn
              icon={Ban}
              onClick={onReject}
              label="Reject"
              variant="danger"
            />
          )}
          <ActionBtn icon={Pencil} onClick={onEdit} label="Edit" />
          <ActionBtn
            icon={Trash2}
            onClick={onDelete}
            label="Delete"
            variant="danger"
          />
        </div>
      </div>
      {showEmbed && stateSlug && subSlug && (
        <div className="px-4 pb-4 sm:px-5">
          <EmbedSnippet
            stateSlug={stateSlug}
            sublocationSlug={subSlug}
            cameraSlug={video.slug}
            title={video.title}
          />
        </div>
      )}
    </div>
  )
}

/* ──── Edit Camera Modal ──── */

function EditVideoModal({
  video,
  states,
  sublocations,
  getToken,
  onSuccess,
  onProjectionSaved,
  onClose,
}: {
  video: Video
  states: Array<State>
  sublocations: Array<Sublocation>
  getToken: () => Promise<string | null>
  onSuccess: () => void
  /** The dewarp setting or the photo interval saved; the list reloads but
   *  the dialog stays open. */
  onProjectionSaved: () => void
  onClose: () => void
}) {
  const [title, setTitle] = useState(video.title)
  const [src, setSrc] = useState(video.src)
  const [type, setType] = useState(video.type)
  const [stateId, setStateId] = useState<number>(video.state_id)
  const [sublocationId, setSublocationId] = useState<number | ''>(
    video.sublocation_id ?? '',
  )
  const [status, setStatus] = useState(video.status)
  const [about, setAbout] = useState(video.about)
  const [stillSrc, setStillSrc] = useState(video.still_src ?? '')
  const [submitting, setSubmitting] = useState(false)
  const [msg, setMsg] = useState<FormMsg>(null)
  useAutoHide(msg, setMsg)

  const filteredSubs = sublocations.filter((s) => s.state_id === stateId)

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault()
    if (!title || !src || !type || !stateId) {
      setMsg({ text: 'Please fill in all required fields.', ok: false })
      return
    }
    setSubmitting(true)
    setMsg(null)
    try {
      const token = await getToken()
      await updateVideo(
        video.video_id,
        {
          title,
          src,
          type,
          state_id: stateId,
          sublocation_id: sublocationId ? Number(sublocationId) : null,
          status,
          about,
          still_src: stillSrc.trim(),
        },
        token,
      )
      onSuccess()
    } catch (err) {
      // The API says what is wrong (a still image URL that is not https).
      setMsg({
        text:
          err instanceof Error && err.message
            ? err.message
            : 'Failed to update camera.',
        ok: false,
      })
    } finally {
      setSubmitting(false)
    }
  }

  return (
    <ModalShell title="Edit Camera" onClose={onClose}>
      <DirectoryLinks
        video={video}
        states={states}
        sublocations={sublocations}
      />
      <form onSubmit={handleSubmit} className="space-y-4">
        <FormField
          label="Title"
          value={title}
          onChange={setTitle}
          placeholder="Camera title"
        />
        <FormField
          label="Source URL"
          value={src}
          onChange={setSrc}
          placeholder="Stream URL"
        />
        <FormField
          label="Still image URL (optional, for outside streams)"
          value={stillSrc}
          onChange={setStillSrc}
          placeholder="https://example.com/camera.jpg"
        />
        <SelectField
          label="Video Type"
          options={VIDEO_TYPE_OPTIONS}
          selectedValue={type}
          onSelect={(v) => setType(String(v))}
        />
        <SelectField
          label="State"
          options={states.map((s) => ({ value: s.state_id, label: s.name }))}
          selectedValue={stateId}
          onSelect={(v) => {
            setStateId(Number(v))
            setSublocationId('')
          }}
        />
        {filteredSubs.length > 0 && (
          <SelectField
            label="Sublocation"
            options={filteredSubs.map((s) => ({
              value: s.sublocation_id,
              label: s.name,
            }))}
            selectedValue={sublocationId}
            onSelect={(v) => setSublocationId(Number(v))}
          />
        )}
        <SelectField
          label="Status"
          options={STATUS_OPTIONS}
          selectedValue={status}
          onSelect={(v) => setStatus(String(v) as Video['status'])}
        />
        <AboutField value={about} onChange={setAbout} />
        <FormFooter msg={msg} submitting={submitting} label="Save Changes" />
      </form>
      <CaptureIntervalEditor
        video={video}
        getToken={getToken}
        onSaved={onProjectionSaved}
      />
      <ProjectionEditor
        video={video}
        getToken={getToken}
        onSaved={onProjectionSaved}
      />
    </ModalShell>
  )
}

/**
 * The saved camera's public URLs, as webcam directories (Windy, Ventusky) ask
 * for them, with a preview of the watermarked still they will poll. Hidden for
 * cameras those endpoints can't serve: inactive, no sublocation, or not a
 * Restreamer stream.
 */
function DirectoryLinks({
  video,
  states,
  sublocations,
}: {
  video: Video
  states: Array<State>
  sublocations: Array<Sublocation>
}) {
  const [copied, setCopied] = useState<string | null>(null)
  const stateSlug = states.find((s) => s.state_id === video.state_id)?.slug
  const subSlug = sublocations.find(
    (s) => s.sublocation_id === video.sublocation_id,
  )?.slug
  // The public still, page and stream.m3u8 all 404 for a private camera.
  if (
    !stateSlug ||
    !subSlug ||
    isPrivateCamera(video) ||
    !streamPoster(video.src, video.status === 'active', video.poster_url)
  )
    return null

  const path = `${stateSlug}/${subSlug}/${video.slug}`
  const snapshot = `/api/videos/${path}/snapshot.jpg`
  const links = [
    { label: 'Website', url: `${SITE_URL}/locations/${path}` },
    { label: 'Image', url: `${SITE_URL}${snapshot}` },
    { label: 'Video', url: `${SITE_URL}/api/videos/${path}/stream.m3u8` },
  ]

  const copy = (url: string) => {
    navigator.clipboard.writeText(url)
    setCopied(url)
    setTimeout(() => setCopied(null), 2000)
  }

  return (
    <div className="mb-5 rounded-xl border border-border bg-base p-3.5">
      <p className="mb-2.5 text-xs font-medium text-subtext0">
        Webcam directory links (Windy, Ventusky)
      </p>
      <img
        src={snapshot}
        alt={`${video.title} snapshot`}
        className="mb-3 aspect-video w-full rounded-lg bg-crust object-cover"
      />
      <div className="space-y-1.5">
        {links.map(({ label, url }) => (
          <div key={label} className="flex items-center gap-2">
            <span className="w-14 shrink-0 text-xs text-subtext0">{label}</span>
            <code className="min-w-0 flex-1 font-mono text-xs break-all text-text">
              {url}
            </code>
            <button
              type="button"
              onClick={() => copy(url)}
              className="flex h-7 w-7 shrink-0 items-center justify-center rounded-lg text-subtext0 transition-colors duration-150 hover:bg-accent/10 hover:text-accent"
              title={copied === url ? 'Copied!' : `Copy ${label} URL`}
              aria-label={`Copy ${label} URL`}
            >
              {copied === url ? (
                <Check size={14} className="text-teal" />
              ) : (
                <Copy size={14} />
              )}
            </button>
          </div>
        ))}
      </div>
    </div>
  )
}
