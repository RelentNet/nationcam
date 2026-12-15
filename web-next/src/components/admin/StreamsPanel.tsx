import { useMemo, useState } from 'react'
import {
  Activity,
  ArrowDownAZ,
  ArrowUpAZ,
  Check,
  Copy,
  Radio,
  RefreshCw,
  Trash2,
} from 'lucide-react'
import type { StreamDetail } from '@/lib/types'
import type { FormMsg } from '@/components/dashboardUi'
import {
  ActionBtn,
  ConfirmDeleteDialog,
  CreatePanel,
  DataList,
  FormField,
  FormFooter,
  ListToolbar,
  PanelHeader,
  StatusBanner,
  staggerStyle,
  useAutoHide,
} from '@/components/dashboardUi'
import { createStream, deleteStream, restartStream } from '@/lib/api'
import { formatUptime, sortStreamsByHealth } from '@/lib/adminOps'

/* ════════════════════════════════════════════════
   Streams Panel — moved from routes/dashboard.tsx
   during the DAN-41 admin/owner console split.
   ════════════════════════════════════════════════ */

const STREAM_SORT_OPTIONS: Array<{
  value: string
  label: string
  icon: typeof ArrowDownAZ
}> = [
  // Problems first: the default, so a failed stream is never below the fold.
  { value: 'health', label: 'Health', icon: Activity },
  { value: 'a-z', label: 'A→Z', icon: ArrowDownAZ },
  { value: 'z-a', label: 'Z→A', icon: ArrowUpAZ },
]

export default function StreamsPanel({
  streams: allStreams,
  getToken,
  onSuccess,
  loading,
}: {
  streams: Array<StreamDetail>
  getToken: () => Promise<string | null>
  onSuccess: () => void
  loading: boolean
}) {
  const [showCreate, setShowCreate] = useState(false)
  const [name, setName] = useState('')
  const [rtspUrl, setRtspUrl] = useState('')
  const [submitting, setSubmitting] = useState(false)
  const [msg, setMsg] = useState<FormMsg>(null)

  useAutoHide(msg, setMsg)

  const [confirmDelete, setConfirmDelete] = useState<{
    id: string
    name: string
  } | null>(null)
  const [deleting, setDeleting] = useState(false)
  const [restarting, setRestarting] = useState<string | null>(null)
  const [copied, setCopied] = useState<string | null>(null)

  // Search + sort
  const [search, setSearch] = useState('')
  const [sortKey, setSortKey] = useState('health')

  const filtered = useMemo(() => {
    let result = [...allStreams]
    if (search.trim()) {
      const q = search.trim().toLowerCase()
      result = result.filter(
        (s) =>
          s.name.toLowerCase().includes(q) ||
          s.streamId.toLowerCase().includes(q),
      )
    }
    if (sortKey === 'health') return sortStreamsByHealth(result)
    result.sort((a, b) => a.name.localeCompare(b.name))
    if (sortKey === 'z-a') result.reverse()
    return result
  }, [allStreams, search, sortKey])

  const streams = filtered
  const total = filtered.length

  const handleSearch = (v: string) => {
    setSearch(v)
  }
  const handleSort = (v: string) => {
    setSortKey(v)
  }

  const handleDelete = async () => {
    if (!confirmDelete) return
    setDeleting(true)
    try {
      const token = await getToken()
      await deleteStream(confirmDelete.id, token)
      setConfirmDelete(null)
      onSuccess()
    } catch {
      setMsg({ text: 'Failed to delete stream.', ok: false })
      setConfirmDelete(null)
    } finally {
      setDeleting(false)
    }
  }

  const handleRestart = async (id: string) => {
    setRestarting(id)
    try {
      const token = await getToken()
      await restartStream(id, token)
      setMsg({ text: 'Stream restarting...', ok: true })
      onSuccess()
    } catch {
      setMsg({ text: 'Failed to restart stream.', ok: false })
    } finally {
      setRestarting(null)
    }
  }

  const handleCopy = (text: string, id: string) => {
    navigator.clipboard.writeText(text)
    setCopied(id)
    setTimeout(() => setCopied(null), 2000)
  }

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault()
    if (!name || !rtspUrl) {
      setMsg({ text: 'Name and RTSP URL are required.', ok: false })
      return
    }
    setSubmitting(true)
    setMsg(null)
    try {
      const token = await getToken()
      await createStream({ name, rtspUrl }, token)
      setMsg({ text: 'Stream created!', ok: true })
      setName('')
      setRtspUrl('')
      onSuccess()
    } catch (err) {
      const message =
        err instanceof Error && err.message.includes('400')
          ? 'Invalid RTSP URL. Must start with rtsp:// or rtsps://'
          : 'Failed to create stream.'
      setMsg({ text: message, ok: false })
    } finally {
      setSubmitting(false)
    }
  }

  return (
    <>
      <div className="space-y-4">
        <PanelHeader
          title="Streams"
          subtitle="RTSP-to-HLS stream management via Restreamer"
          showCreate={showCreate}
          onToggleCreate={() => {
            setShowCreate(!showCreate)
            setMsg(null)
          }}
          createLabel="Add Stream"
        />

        {showCreate && (
          <CreatePanel>
            <form onSubmit={handleSubmit} className="space-y-4">
              <div className="grid gap-4 sm:grid-cols-2">
                <FormField
                  label="Stream Name"
                  value={name}
                  onChange={setName}
                  placeholder="e.g. Pavilion Front Camera"
                />
                <FormField
                  label="RTSP URL"
                  value={rtspUrl}
                  onChange={setRtspUrl}
                  placeholder="rtsp://user:pass@ip:554/path"
                />
              </div>
              <p className="mb-0 text-xs text-subtext0">
                Creates an RTSP-to-HLS stream on Restreamer. Streams appear in
                the Restreamer UI for YouTube/Facebook egress setup.
              </p>
              <FormFooter
                msg={msg}
                submitting={submitting}
                label="Create Stream"
              />
            </form>
          </CreatePanel>
        )}

        <DataList
          loading={loading}
          empty={allStreams.length === 0}
          emptyIcon={Radio}
          emptyText="No streams yet"
          toolbar={
            !loading && allStreams.length > 0 ? (
              <ListToolbar
                search={search}
                onSearchChange={handleSearch}
                sortKey={sortKey}
                onSortChange={handleSort}
                resultCount={total}
                label="streams"
                sortOptions={STREAM_SORT_OPTIONS}
              />
            ) : undefined
          }
        >
          {total === 0 && search ? (
            <div className="py-8 text-center">
              <p className="mb-0 text-sm text-subtext0">
                No streams matching &ldquo;{search}&rdquo;
              </p>
            </div>
          ) : (
            <>
              {streams.map((s, i) => (
                <StreamRow
                  key={s.streamId}
                  stream={s}
                  index={i}
                  restarting={restarting === s.streamId}
                  copied={copied === s.streamId}
                  onRestart={() => handleRestart(s.streamId)}
                  onCopy={() => handleCopy(s.hlsUrl, s.streamId)}
                  onDelete={() =>
                    setConfirmDelete({ id: s.streamId, name: s.name })
                  }
                />
              ))}
            </>
          )}
        </DataList>

        {/* Stream-level status banner (for restart/delete feedback) */}
        {msg && !showCreate && <StatusBanner msg={msg} />}
      </div>

      {confirmDelete && (
        <ConfirmDeleteDialog
          name={confirmDelete.name}
          deleting={deleting}
          onConfirm={handleDelete}
          onCancel={() => setConfirmDelete(null)}
        />
      )}
    </>
  )
}

/* ──── Stream Row ──── */

function StreamRow({
  stream,
  index,
  restarting,
  copied,
  onRestart,
  onCopy,
  onDelete,
}: {
  stream: StreamDetail
  index: number
  restarting: boolean
  copied: boolean
  onRestart: () => void
  onCopy: () => void
  onDelete: () => void
}) {
  const isRunning = stream.status === 'running'
  const isFailed = stream.status === 'failed'
  const dotColor = isRunning ? 'bg-teal' : isFailed ? 'bg-live' : 'bg-overlay2'
  const runtime = formatUptime(stream.runtimeSeconds)

  return (
    <div
      // A stream that is not running wears a red edge, so it cannot be missed.
      className={`flex items-center gap-4 border-l-2 px-4 py-4 transition-colors duration-150 sm:px-5 ${
        isRunning
          ? 'border-l-transparent hover:bg-surface1/40'
          : 'border-l-live bg-live/[0.03]'
      }`}
      style={staggerStyle(index)}
    >
      <Radio
        size={18}
        className={`shrink-0 ${isRunning ? 'text-subtext1' : 'text-live'}`}
      />

      <div className="min-w-0 flex-1">
        <p className="mb-0 truncate font-display text-sm font-semibold text-text sm:text-body">
          {stream.name}
        </p>
        <p className="mb-0 mt-0.5 truncate font-mono text-xs text-subtext1">
          {runtime}
          {stream.fps ? ` · ${stream.fps.toFixed(1)} fps` : ''}
          {stream.bitrateKbit
            ? ` · ${(stream.bitrateKbit / 1000).toFixed(1)} Mbps`
            : ''}
        </p>
      </div>

      {/* Status */}
      <span
        className={`inline-flex shrink-0 items-center gap-1.5 rounded-md px-2 py-1 text-xs font-medium ${
          isRunning
            ? 'bg-teal/10 text-teal'
            : isFailed
              ? 'border border-live/30 text-live'
              : 'bg-surface1 text-subtext1'
        }`}
      >
        <span
          className={`h-2 w-2 rounded-full ${dotColor}`}
          style={
            isRunning
              ? { animation: 'pulse-live 2s ease-in-out infinite' }
              : undefined
          }
        />
        {stream.status}
      </span>

      {/* Actions */}
      <div className="flex shrink-0 items-center gap-1">
        <button
          type="button"
          onClick={onCopy}
          className="flex h-8 w-8 items-center justify-center rounded-lg text-subtext0 transition-colors duration-150 hover:bg-accent/10 hover:text-accent"
          title={copied ? 'Copied!' : 'Copy HLS URL'}
          aria-label="Copy HLS URL"
        >
          {copied ? (
            <Check size={15} className="text-teal" />
          ) : (
            <Copy size={15} />
          )}
        </button>
        <button
          type="button"
          onClick={onRestart}
          disabled={restarting}
          className="flex h-8 w-8 items-center justify-center rounded-lg text-subtext0 transition-colors duration-150 hover:bg-accent/10 hover:text-accent disabled:pointer-events-none disabled:opacity-40"
          title="Restart stream"
          aria-label="Restart stream"
        >
          <RefreshCw size={15} className={restarting ? 'animate-spin' : ''} />
        </button>
        <ActionBtn
          icon={Trash2}
          onClick={onDelete}
          label="Delete"
          variant="danger"
        />
      </div>
    </div>
  )
}
