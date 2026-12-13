import { useEffect, useState } from 'react'
import { RefreshCw } from 'lucide-react'
import type { CaptureHealth, Video } from '@/lib/types'
import { timeAgo } from '@/components/dashboardUi'
import DataTable from '@/components/ui/DataTable'
import Panel from '@/components/ui/Panel'
import SectionHead from '@/components/ui/SectionHead'
import { fetchCaptureHealth } from '@/lib/api'
import { formatBytes, formatMs } from '@/lib/capture'

/* ════════════════════════════════════════════════
   Capture health (DAN-208) — admin-only, under the
   Streams tab. What the capture job measured for each
   camera since the API last started
   (`GET /staff/archive/stats`): the numbers to look at
   before more cameras are set to every 1 or 5 minutes.
   "Not available" when the server has no capture job
   to ask (503).
   ════════════════════════════════════════════════ */

type LoadState = 'loading' | 'unavailable' | 'error' | 'ready'

export default function CaptureHealthPanel({
  videos,
  getToken,
}: {
  /** The console's camera list, to name each camera. */
  videos: Array<Video>
  getToken: () => Promise<string | null>
}) {
  const [state, setState] = useState<LoadState>('loading')
  const [error, setError] = useState<string | null>(null)
  const [health, setHealth] = useState<CaptureHealth | null>(null)
  const [refreshing, setRefreshing] = useState(false)

  const load = async () => {
    setRefreshing(true)
    try {
      const res = await fetchCaptureHealth(await getToken())
      if (res === null) {
        setState('unavailable')
        return
      }
      setHealth(res)
      setState('ready')
    } catch (err) {
      setError(
        err instanceof Error ? err.message : 'Failed to load capture health.',
      )
      setState('error')
    } finally {
      setRefreshing(false)
    }
  }

  // Fetch once on mount — same empty-deps pattern as UsersPanel.
  useEffect(() => {
    load()
  }, [])

  const names = new Map(videos.map((v) => [v.video_id, v.title]))
  const cameras = health?.cameras ?? []

  return (
    <div className="space-y-4">
      <SectionHead
        title="Capture health"
        body={
          <span className="flex flex-wrap items-center gap-3">
            <span>
              What photographing each camera for its archive costs.
              {state === 'ready' && health && (
                <>
                  {' '}
                  Counted since the API last restarted, {timeAgo(
                    health.since,
                  )}{' '}
                  ({new Date(health.since).toLocaleString()}); a restart starts
                  the count again.
                </>
              )}
            </span>
            <button
              type="button"
              onClick={load}
              disabled={refreshing}
              className="inline-flex items-center gap-1.5 rounded-md border border-border px-2.5 py-1 font-mono text-xs text-subtext1 transition-colors hover:text-text disabled:opacity-50"
            >
              <RefreshCw
                size={12}
                className={refreshing ? 'animate-spin' : ''}
              />
              Refresh
            </button>
          </span>
        }
        className="mb-0! min-[900px]:items-start!"
      />

      {state === 'loading' && (
        <div className="flex justify-center py-8">
          <div
            className="h-6 w-6 rounded-full border-2 border-accent border-t-transparent"
            style={{ animation: 'spin 800ms linear infinite' }}
          />
        </div>
      )}

      {state === 'unavailable' && (
        <Panel className="py-10 text-center">
          <p className="mb-0 text-sm text-subtext1">
            Not available: this server has no capture job to ask.
          </p>
        </Panel>
      )}

      {state === 'error' && (
        <p
          role="alert"
          className="mb-0 rounded-r-md border-l-2 border-live bg-live-glow px-3 py-2 text-sm font-medium text-text"
        >
          {error}
        </p>
      )}

      {state === 'ready' &&
        (cameras.length === 0 ? (
          <Panel className="py-10 text-center">
            <p className="mono-label mb-0">
              No camera has been photographed since the restart
            </p>
          </Panel>
        ) : (
          <>
            <DataTable
              caption="Capture health per camera, since the API last restarted"
              minWidth={980}
              columns={[
                { key: 'camera', header: 'Camera' },
                { key: 'interval', header: 'Every' },
                { key: 'photos', header: 'Photos' },
                { key: 'avg-size', header: 'Avg size' },
                { key: 'max-size', header: 'Largest' },
                { key: 'avg-ms', header: 'Avg time' },
                { key: 'max-ms', header: 'Slowest' },
                { key: 'failed', header: 'Failed' },
                { key: 'late', header: 'Dropped' },
                { key: 'unchanged', header: 'Unchanged' },
                { key: 'last', header: 'Last capture' },
              ]}
              rows={cameras.map((c) => ({
                key: String(c.video_id),
                cells: [
                  <span className="block max-w-56 truncate">
                    {names.get(c.video_id) ?? `Camera ${c.video_id}`}
                  </span>,
                  `${c.interval_minutes} min`,
                  c.frames.toLocaleString(),
                  formatBytes(c.avg_bytes),
                  formatBytes(c.max_bytes),
                  formatMs(c.avg_ms),
                  formatMs(c.max_ms),
                  <Count n={c.failed} />,
                  <Count n={c.late} />,
                  c.unchanged.toLocaleString(),
                  c.last_capture_at ? timeAgo(c.last_capture_at) : '—',
                ],
              }))}
            />
            <p className="mb-0 text-xs text-subtext0">
              Dropped: a photo the job could not start within 30 seconds of its
              minute (only cameras on 1 or 5 minutes). Unchanged: a stored photo
              identical to the one before, so the streaming server had no new
              picture yet.
            </p>
          </>
        ))}
    </div>
  )
}

/** A count that should be zero: plain at 0, marked above. */
function Count({ n }: { n: number }) {
  if (n <= 0) return <>0</>
  return <span className="font-semibold text-live">{n.toLocaleString()}</span>
}
