import { useEffect, useMemo, useState } from 'react'
import {
  ArrowUpRight,
  Check,
  Code,
  Copy,
  Film,
  Globe,
  Landmark,
  MapPin,
  Megaphone,
  Pencil,
  ShieldAlert,
  Trash2,
  Video as VideoIcon,
} from 'lucide-react'
import type {
  Ad,
  AdInput,
  AdPlacement,
  AdType,
  State,
  Sublocation,
  Video,
} from '@/lib/types'
import type { FormMsg, ScopeKind } from '@/components/dashboardUi'
import type { AdFilter, AdState } from '@/lib/adminOps'
import Field, { Input, Textarea } from '@/components/ui/Field'
import {
  ActionBtn,
  ConfirmDeleteDialog,
  CreatePanel,
  DataList,
  ENTITY_SORT_OPTIONS,
  FilterPills,
  FormField,
  FormFooter,
  ListToolbar,
  ModalShell,
  PER_PAGE,
  PaginationBar,
  PanelHeader,
  SelectField,
  StatusBanner,
  ToggleRow,
  staggerStyle,
  toISO,
  toLocalInput,
  useAutoHide,
} from '@/components/dashboardUi'
import { createAd, deleteAd, updateAd } from '@/lib/api'
import {
  AD_FILTERS,
  adDisplayDomain,
  adFilterCounts,
  adState,
  matchesAdFilter,
} from '@/lib/adminOps'
import { formatCtr, formatSponsorReport } from '@/lib/analytics'

/* ════════════════════════════════════════════════
   Ads Panel — moved from routes/dashboard.tsx during
   the DAN-41 admin/owner console split.
   ════════════════════════════════════════════════ */

const AD_TYPE_OPTIONS = [
  { value: 'preroll_video', label: 'Pre-roll video' },
  { value: 'banner_html', label: 'Banner (HTML)' },
]

const SCOPE_OPTIONS = [
  { value: 'sublocation', label: 'Sublocation' },
  { value: 'state', label: 'State' },
  { value: 'camera', label: 'Camera' },
  { value: 'house', label: 'House (global)' },
]

const PLACEMENT_OPTIONS = [
  { value: 'left', label: 'Left rail' },
  { value: 'right', label: 'Right rail' },
  { value: 'mobile', label: 'Mobile' },
]

// One flat form model for both the create form and the edit modal. Weight is
// kept as a string so the number input can be temporarily empty; scope is a
// single `scopeKind` choice, which is what structurally enforces the backend's
// "at most one of state/sublocation/video" rule — buildAdInput only fills the
// column matching the chosen kind.
type AdFormState = {
  name: string
  type: AdType
  videoUrl: string
  htmlCode: string
  clickUrl: string
  placement: AdPlacement
  weight: string
  startsAt: string
  endsAt: string
  enabled: boolean
  isOverride: boolean
  scopeKind: ScopeKind
  stateId: number | ''
  sublocationId: number | ''
  videoId: number | ''
}

// Default the scope to Sublocation — the common workflow (cameras inherit).
function emptyAdForm(): AdFormState {
  return {
    name: '',
    type: 'preroll_video',
    videoUrl: '',
    htmlCode: '',
    clickUrl: '',
    placement: 'left',
    weight: '1',
    startsAt: '',
    endsAt: '',
    enabled: true,
    isOverride: false,
    scopeKind: 'sublocation',
    stateId: '',
    sublocationId: '',
    videoId: '',
  }
}

function adToForm(
  ad: Ad,
  sublocations: Array<Sublocation>,
  videos: Array<Video>,
): AdFormState {
  let scopeKind: ScopeKind = 'house'
  let stateId: number | '' = ''
  let sublocationId: number | '' = ''
  let videoId: number | '' = ''
  if (ad.video_id) {
    scopeKind = 'camera'
    videoId = ad.video_id
    // Back-fill the state filter so the camera dropdown is populated on open.
    stateId = videos.find((v) => v.video_id === ad.video_id)?.state_id ?? ''
  } else if (ad.sublocation_id) {
    scopeKind = 'sublocation'
    sublocationId = ad.sublocation_id
    stateId =
      sublocations.find((s) => s.sublocation_id === ad.sublocation_id)
        ?.state_id ?? ''
  } else if (ad.state_id) {
    scopeKind = 'state'
    stateId = ad.state_id
  }
  return {
    name: ad.name,
    type: ad.type,
    videoUrl: ad.video_url,
    htmlCode: ad.html_code,
    clickUrl: ad.click_url,
    placement: ad.placement || 'left',
    weight: String(ad.weight),
    startsAt: toLocalInput(ad.starts_at),
    endsAt: toLocalInput(ad.ends_at),
    enabled: ad.enabled,
    isOverride: ad.is_override,
    scopeKind,
    stateId,
    sublocationId,
    videoId,
  }
}

function validateAd(form: AdFormState): string | null {
  if (!form.name.trim()) return 'Name is required.'
  if (form.type === 'preroll_video' && !form.videoUrl.trim())
    return 'Video URL is required for a pre-roll ad.'
  if (form.type === 'banner_html' && !form.htmlCode.trim())
    return 'Banner HTML is required.'
  if (form.scopeKind === 'state' && form.stateId === '')
    return 'Select a state.'
  if (form.scopeKind === 'sublocation' && form.sublocationId === '')
    return 'Select a sublocation.'
  if (form.scopeKind === 'camera' && form.videoId === '')
    return 'Select a camera.'
  return null
}

function buildAdInput(form: AdFormState): AdInput {
  return {
    name: form.name.trim(),
    type: form.type,
    video_url: form.type === 'preroll_video' ? form.videoUrl.trim() : '',
    html_code: form.type === 'banner_html' ? form.htmlCode : '',
    click_url: form.clickUrl.trim(),
    placement: form.type === 'banner_html' ? form.placement : '',
    weight: Math.max(1, parseInt(form.weight, 10) || 1),
    starts_at: toISO(form.startsAt),
    ends_at: toISO(form.endsAt),
    enabled: form.enabled,
    is_override: form.isOverride,
    state_id: form.scopeKind === 'state' ? Number(form.stateId) : null,
    sublocation_id:
      form.scopeKind === 'sublocation' ? Number(form.sublocationId) : null,
    video_id: form.scopeKind === 'camera' ? Number(form.videoId) : null,
  }
}

export default function AdsPanel({
  ads: allAds,
  states,
  sublocations,
  videos,
  getToken,
  onSuccess,
  loading,
}: {
  ads: Array<Ad>
  states: Array<State>
  sublocations: Array<Sublocation>
  videos: Array<Video>
  getToken: () => Promise<string | null>
  onSuccess: () => void
  loading: boolean
}) {
  const [showCreate, setShowCreate] = useState(false)
  const [form, setForm] = useState<AdFormState>(emptyAdForm)
  const update = (patch: Partial<AdFormState>) =>
    setForm((f) => ({ ...f, ...patch }))
  const [submitting, setSubmitting] = useState(false)
  const [msg, setMsg] = useState<FormMsg>(null)
  useAutoHide(msg, setMsg)

  const [confirmDelete, setConfirmDelete] = useState<{
    id: number
    name: string
  } | null>(null)
  const [deleting, setDeleting] = useState(false)
  const [editing, setEditing] = useState<Ad | null>(null)

  const [search, setSearch] = useState('')
  const [sortKey, setSortKey] = useState('a-z')
  const [page, setPage] = useState(1)
  const [filter, setFilter] = useState<AdFilter>('all')
  const [copiedId, setCopiedId] = useState<number | null>(null)

  // One clock reading per list, so a pill's count and its rows agree.
  // Ticks once a minute, so a campaign that starts or ends while the list is
  // open changes its state and its filter without a reload.
  const [now, setNow] = useState(() => Date.now())
  useEffect(() => {
    const t = window.setInterval(() => setNow(Date.now()), 60_000)
    return () => window.clearInterval(t)
  }, [])
  const filterCounts = useMemo(() => adFilterCounts(allAds, now), [allAds, now])

  // The row's numbers are the campaign's lifetime totals; the windowed
  // report is on the Analytics tab.
  const copyReport = async (ad: Ad) => {
    const text = formatSponsorReport(
      {
        name: ad.name,
        scope: adPlacementLabel(ad),
        impressions: ad.impressions,
        clicks: ad.clicks,
      },
      null,
      new Date().toISOString(),
    )
    try {
      await navigator.clipboard.writeText(text)
      setCopiedId(ad.ad_id)
      window.setTimeout(() => {
        setCopiedId((cur) => (cur === ad.ad_id ? null : cur))
      }, 2000)
    } catch {
      setMsg({ text: 'Could not copy: the clipboard is blocked.', ok: false })
    }
  }

  const filtered = useMemo(() => {
    let result = allAds.filter((a) => matchesAdFilter(a, filter, now))
    if (search.trim()) {
      const q = search.trim().toLowerCase()
      result = result.filter(
        (a) =>
          a.name.toLowerCase().includes(q) ||
          (a.state_name && a.state_name.toLowerCase().includes(q)) ||
          (a.sublocation_name &&
            a.sublocation_name.toLowerCase().includes(q)) ||
          (a.video_title && a.video_title.toLowerCase().includes(q)),
      )
    }
    switch (sortKey) {
      case 'a-z':
        result.sort((a, b) => a.name.localeCompare(b.name))
        break
      case 'z-a':
        result.sort((a, b) => b.name.localeCompare(a.name))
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
  }, [allAds, search, sortKey, filter, now])

  const total = filtered.length
  const totalPages = Math.ceil(total / PER_PAGE)
  const safePage = Math.min(page, Math.max(1, totalPages || 1))
  const ads = filtered.slice((safePage - 1) * PER_PAGE, safePage * PER_PAGE)

  const handleSearch = (v: string) => {
    setSearch(v)
    setPage(1)
  }
  const handleSort = (v: string) => {
    setSortKey(v)
    setPage(1)
  }

  const handleDelete = async () => {
    if (!confirmDelete) return
    setDeleting(true)
    try {
      const token = await getToken()
      await deleteAd(confirmDelete.id, token)
      setConfirmDelete(null)
      onSuccess()
    } catch {
      setMsg({ text: 'Failed to delete ad.', ok: false })
      setConfirmDelete(null)
    } finally {
      setDeleting(false)
    }
  }

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault()
    const err = validateAd(form)
    if (err) {
      setMsg({ text: err, ok: false })
      return
    }
    setSubmitting(true)
    setMsg(null)
    try {
      const token = await getToken()
      await createAd(buildAdInput(form), token)
      setMsg({ text: 'Ad created successfully!', ok: true })
      setForm(emptyAdForm())
      onSuccess()
    } catch {
      setMsg({ text: 'Failed to create ad.', ok: false })
    } finally {
      setSubmitting(false)
    }
  }

  return (
    <>
      <div className="space-y-4">
        <PanelHeader
          title="Ads"
          subtitle="Pre-roll videos and banner ads, targeted by scope"
          showCreate={showCreate}
          onToggleCreate={() => {
            setShowCreate(!showCreate)
            setMsg(null)
          }}
          createLabel="Add Ad"
        />

        {showCreate && (
          <CreatePanel>
            <form onSubmit={handleSubmit} className="space-y-4">
              <AdFields
                form={form}
                update={update}
                states={states}
                sublocations={sublocations}
                videos={videos}
              />
              <FormFooter msg={msg} submitting={submitting} label="Add Ad" />
            </form>
          </CreatePanel>
        )}

        {!showCreate && msg && <StatusBanner msg={msg} />}

        {!loading && allAds.length > 0 && (
          <FilterPills
            label="Filter ads"
            options={AD_FILTERS}
            counts={filterCounts}
            value={filter}
            onChange={(next) => {
              setFilter(next)
              setPage(1)
            }}
          />
        )}

        <DataList
          loading={loading}
          empty={allAds.length === 0}
          emptyIcon={Megaphone}
          emptyText="No ads yet"
          toolbar={
            !loading && allAds.length > 0 ? (
              <ListToolbar
                search={search}
                onSearchChange={handleSearch}
                sortKey={sortKey}
                onSortChange={handleSort}
                resultCount={total}
                label="ads"
                sortOptions={ENTITY_SORT_OPTIONS}
              />
            ) : undefined
          }
        >
          {total === 0 ? (
            <div className="py-8 text-center">
              <p className="mb-0 text-sm text-subtext0">
                {search
                  ? `No ads matching “${search}”`
                  : 'No ads in this filter'}
              </p>
            </div>
          ) : (
            <>
              {ads.map((a, i) => (
                <AdRow
                  key={a.ad_id}
                  ad={a}
                  index={i}
                  state={adState(a, now)}
                  copied={copiedId === a.ad_id}
                  onCopyReport={() => void copyReport(a)}
                  onEdit={() => setEditing(a)}
                  onDelete={() =>
                    setConfirmDelete({ id: a.ad_id, name: a.name })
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

      {confirmDelete && (
        <ConfirmDeleteDialog
          name={confirmDelete.name}
          deleting={deleting}
          onConfirm={handleDelete}
          onCancel={() => setConfirmDelete(null)}
        />
      )}
      {editing && (
        <EditAdModal
          ad={editing}
          states={states}
          sublocations={sublocations}
          videos={videos}
          getToken={getToken}
          onSuccess={() => {
            setEditing(null)
            onSuccess()
          }}
          onClose={() => setEditing(null)}
        />
      )}
    </>
  )
}

/* ──── Ad Form Fields (shared by create + edit) ──── */

function AdFields({
  form,
  update,
  states,
  sublocations,
  videos,
}: {
  form: AdFormState
  update: (patch: Partial<AdFormState>) => void
  states: Array<State>
  sublocations: Array<Sublocation>
  videos: Array<Video>
}) {
  const filteredSubs = sublocations.filter((s) => s.state_id === form.stateId)
  const filteredVideos = videos.filter((v) => v.state_id === form.stateId)

  return (
    <div className="space-y-4">
      <div className="grid gap-4 sm:grid-cols-2">
        <FormField
          label="Name"
          value={form.name}
          onChange={(v) => update({ name: v })}
          placeholder="e.g. Summer promo"
        />
        <SelectField
          label="Ad Type"
          options={AD_TYPE_OPTIONS}
          selectedValue={form.type}
          onSelect={(v) => update({ type: v as AdType })}
        />
      </div>

      {/* Type-specific fields */}
      {form.type === 'preroll_video' ? (
        <FormField
          label="Video URL (MP4)"
          value={form.videoUrl}
          onChange={(v) => update({ videoUrl: v })}
          placeholder="https://cdn.example.com/ad.mp4"
        />
      ) : (
        <div className="grid gap-4 sm:grid-cols-[1fr_11rem]">
          <Field label="Banner HTML / AdSense code">
            <Textarea
              value={form.htmlCode}
              onChange={(e) => update({ htmlCode: e.target.value })}
              rows={5}
              spellCheck={false}
              placeholder="<script async src=...></script>"
              className="font-mono text-xs"
            />
          </Field>
          <SelectField
            label="Placement"
            options={PLACEMENT_OPTIONS}
            selectedValue={form.placement}
            onSelect={(v) => update({ placement: v as AdPlacement })}
          />
        </div>
      )}

      <div className="grid gap-4 sm:grid-cols-2">
        <FormField
          label="Click-through URL"
          value={form.clickUrl}
          onChange={(v) => update({ clickUrl: v })}
          placeholder="https://advertiser.example.com"
        />
        <Field label="Weight">
          <Input
            type="number"
            min={1}
            value={form.weight}
            onChange={(e) => update({ weight: e.target.value })}
          />
        </Field>
      </div>

      {/* Scope picker — at most one of state/sublocation/camera, or House */}
      <div className="grid gap-4 sm:grid-cols-3">
        <SelectField
          label="Scope"
          options={SCOPE_OPTIONS}
          selectedValue={form.scopeKind}
          onSelect={(v) =>
            update({
              scopeKind: v as ScopeKind,
              stateId: '',
              sublocationId: '',
              videoId: '',
            })
          }
        />
        {form.scopeKind !== 'house' && (
          <SelectField
            label={form.scopeKind === 'state' ? 'State' : 'State (filter)'}
            options={states.map((s) => ({ value: s.state_id, label: s.name }))}
            selectedValue={form.stateId}
            onSelect={(v) =>
              update({ stateId: Number(v), sublocationId: '', videoId: '' })
            }
          />
        )}
        {form.scopeKind === 'sublocation' && form.stateId !== '' && (
          <SelectField
            label="Sublocation"
            options={filteredSubs.map((s) => ({
              value: s.sublocation_id,
              label: s.name,
            }))}
            selectedValue={form.sublocationId}
            onSelect={(v) => update({ sublocationId: Number(v) })}
          />
        )}
        {form.scopeKind === 'camera' && form.stateId !== '' && (
          <SelectField
            label="Camera"
            options={filteredVideos.map((v) => ({
              value: v.video_id,
              label: v.title,
            }))}
            selectedValue={form.videoId}
            onSelect={(v) => update({ videoId: Number(v) })}
          />
        )}
      </div>
      {form.scopeKind === 'house' && (
        <p className="mb-0 -mt-2 text-xs text-subtext0">
          House ad — eligible everywhere, beaten by any more specific ad.
        </p>
      )}

      <div className="grid gap-4 sm:grid-cols-2">
        <Field label="Starts at (optional)">
          <Input
            type="datetime-local"
            value={form.startsAt}
            onChange={(e) => update({ startsAt: e.target.value })}
          />
        </Field>
        <Field label="Ends at (optional)">
          <Input
            type="datetime-local"
            value={form.endsAt}
            onChange={(e) => update({ endsAt: e.target.value })}
          />
        </Field>
      </div>

      <div className="grid gap-3 sm:grid-cols-2">
        <ToggleRow
          label="Enabled"
          description="Serve this ad"
          checked={form.enabled}
          onChange={(v) => update({ enabled: v })}
        />
        <ToggleRow
          label="Global override"
          description="Beats all targeting for this ad type"
          checked={form.isOverride}
          onChange={(v) => update({ isOverride: v })}
          warning
        />
      </div>
    </div>
  )
}

/* ──── Ad Row ──── */

function adScopeLabel(ad: Ad): { label: string; icon: typeof Film } {
  if (ad.video_id)
    return { label: ad.video_title || `Camera #${ad.video_id}`, icon: Film }
  if (ad.sublocation_id)
    return {
      label: ad.sublocation_name || `Sublocation #${ad.sublocation_id}`,
      icon: Landmark,
    }
  if (ad.state_id)
    return { label: ad.state_name || `State #${ad.state_id}`, icon: MapPin }
  return { label: 'House', icon: Globe }
}

function adWindowLabel(ad: Ad): string {
  const fmt = (s: string) =>
    new Date(s).toLocaleDateString('en-US', {
      month: 'short',
      day: 'numeric',
      year: 'numeric',
    })
  if (ad.starts_at && ad.ends_at)
    return `${fmt(ad.starts_at)} – ${fmt(ad.ends_at)}`
  if (ad.starts_at) return `from ${fmt(ad.starts_at)}`
  if (ad.ends_at) return `until ${fmt(ad.ends_at)}`
  return 'Always'
}

const PLACEMENT_LABELS: Record<string, string> = {
  left: 'Left rail',
  right: 'Right rail',
  mobile: 'Mobile',
}

/** Where the ad runs, in a sponsor's words: "House · Right rail". */
function adPlacementLabel(ad: Ad): string {
  const scope = adScopeLabel(ad).label
  return ad.type === 'banner_html' && ad.placement
    ? `${scope} · ${PLACEMENT_LABELS[ad.placement] ?? ad.placement}`
    : `${scope} · Pre-roll`
}

const AD_STATE: Record<AdState, { label: string; live: boolean }> = {
  running: { label: 'Live', live: true },
  scheduled: { label: 'Scheduled', live: false },
  ended: { label: 'Ended', live: false },
  paused: { label: 'Paused', live: false },
}

function AdStat({ label, value }: { label: string; value: string }) {
  return (
    <div className="flex min-w-[4.5rem] flex-col-reverse gap-1 text-right">
      <dt className="mono-label">{label}</dt>
      <dd className="num m-0 text-body leading-5 font-semibold text-text">
        {value}
      </dd>
    </div>
  )
}

function AdRow({
  ad,
  index,
  state,
  copied,
  onCopyReport,
  onEdit,
  onDelete,
}: {
  ad: Ad
  index: number
  state: AdState
  copied: boolean
  onCopyReport: () => void
  onEdit: () => void
  onDelete: () => void
}) {
  const isBanner = ad.type === 'banner_html'
  const scope = adScopeLabel(ad)
  const ScopeIcon = scope.icon
  const domain = adDisplayDomain(ad.click_url)
  const status = AD_STATE[state]

  return (
    <div
      className="flex flex-col gap-3 px-4 py-3 transition-colors duration-150 hover:bg-surface1/40 sm:px-5 lg:flex-row lg:items-center lg:gap-4"
      style={staggerStyle(index)}
    >
      <div className="flex min-w-0 flex-1 items-center gap-3">
        <div className="flex h-10 w-10 shrink-0 items-center justify-center rounded-md bg-surface1">
          {isBanner ? (
            <Code size={18} className="text-subtext1" />
          ) : (
            <VideoIcon size={18} className="text-subtext1" />
          )}
        </div>

        <div className="min-w-0 flex-1">
          <p className="mb-0 truncate font-display text-body font-semibold text-text">
            {ad.name}
          </p>
          <div className="mt-1 flex flex-wrap items-center gap-x-2 gap-y-1">
            <span className="inline-flex shrink-0 items-center rounded bg-surface2 px-1.5 py-px font-mono text-[11px] text-subtext1">
              {isBanner ? 'Banner' : 'Pre-roll'}
            </span>
            <span className="inline-flex shrink-0 items-center gap-1 rounded bg-surface2 px-1.5 py-px font-mono text-[11px] text-subtext1">
              <ScopeIcon size={11} />
              {scope.label}
            </span>
            {isBanner && ad.placement && (
              <span className="inline-flex shrink-0 items-center rounded bg-surface2 px-1.5 py-px font-mono text-[11px] text-subtext1">
                {PLACEMENT_LABELS[ad.placement] ?? ad.placement}
              </span>
            )}
            {domain && (
              <a
                href={ad.click_url}
                target="_blank"
                rel="noopener noreferrer"
                title="Where a click goes"
                className="inline-flex min-h-6 min-w-0 items-center gap-0.5 text-xs text-subtext1 no-underline transition-colors duration-150 hover:text-accent-ink"
              >
                <span className="truncate">{domain}</span>
                <ArrowUpRight size={12} className="shrink-0" />
              </a>
            )}
            <span className="text-xs text-subtext1">{adWindowLabel(ad)}</span>
            {ad.weight !== 1 && (
              <span
                className="font-mono text-[11px] text-subtext1"
                title="Weight: how often it is picked against the other ads in its scope"
              >
                weight {ad.weight}
              </span>
            )}
            {ad.is_override && (
              <span className="inline-flex shrink-0 items-center gap-1 rounded border border-live/30 px-1.5 py-px font-mono text-[11px] text-live">
                <ShieldAlert size={11} />
                Override
              </span>
            )}
          </div>
        </div>
      </div>

      <div className="flex shrink-0 flex-wrap items-center justify-between gap-x-5 gap-y-2 lg:justify-end">
        {/* Lifetime delivery: what a sponsor is billed on */}
        <dl
          className="m-0 flex items-center gap-5"
          aria-label="Lifetime delivery"
        >
          <AdStat
            label="Plays"
            value={ad.impressions.toLocaleString('en-US')}
          />
          <AdStat label="Clicks" value={ad.clicks.toLocaleString('en-US')} />
          <AdStat
            label="CTR"
            value={
              ad.impressions > 0 ? formatCtr(ad.impressions, ad.clicks) : '—'
            }
          />
        </dl>

        <div className="flex items-center gap-3">
          <span
            className={`inline-flex w-24 shrink-0 items-center gap-1.5 rounded-md px-2 py-1 font-mono text-[11px] font-medium tracking-[0.02em] uppercase ${
              status.live ? 'bg-teal/10 text-teal' : 'bg-surface1 text-subtext1'
            }`}
          >
            <span
              aria-hidden="true"
              className={`h-2 w-2 rounded-full ${status.live ? 'bg-teal' : 'bg-overlay2'}`}
              style={
                status.live
                  ? { animation: 'pulse-live 2s ease-in-out infinite' }
                  : undefined
              }
            />
            {status.label}
          </span>

          <div className="flex shrink-0 items-center gap-1">
            <button
              type="button"
              onClick={onCopyReport}
              title="Copy a sponsor report of the lifetime plays, clicks and CTR"
              className="inline-flex h-8 w-[7.25rem] items-center justify-center gap-1.5 rounded-md border border-border-input bg-surface0 text-xs font-semibold text-text transition-colors duration-150 hover:border-accent hover:text-accent-ink"
            >
              {copied ? <Check size={13} /> : <Copy size={13} />}
              {copied ? 'Copied' : 'Copy report'}
            </button>
            <ActionBtn icon={Pencil} onClick={onEdit} label="Edit" />
            <ActionBtn
              icon={Trash2}
              onClick={onDelete}
              label="Delete"
              variant="danger"
            />
          </div>
        </div>
      </div>
    </div>
  )
}

/* ──── Edit Ad Modal ──── */

function EditAdModal({
  ad,
  states,
  sublocations,
  videos,
  getToken,
  onSuccess,
  onClose,
}: {
  ad: Ad
  states: Array<State>
  sublocations: Array<Sublocation>
  videos: Array<Video>
  getToken: () => Promise<string | null>
  onSuccess: () => void
  onClose: () => void
}) {
  const [form, setForm] = useState<AdFormState>(() =>
    adToForm(ad, sublocations, videos),
  )
  const update = (patch: Partial<AdFormState>) =>
    setForm((f) => ({ ...f, ...patch }))
  const [submitting, setSubmitting] = useState(false)
  const [msg, setMsg] = useState<FormMsg>(null)
  useAutoHide(msg, setMsg)

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault()
    const err = validateAd(form)
    if (err) {
      setMsg({ text: err, ok: false })
      return
    }
    setSubmitting(true)
    setMsg(null)
    try {
      const token = await getToken()
      await updateAd(ad.ad_id, buildAdInput(form), token)
      onSuccess()
    } catch {
      setMsg({ text: 'Failed to update ad.', ok: false })
    } finally {
      setSubmitting(false)
    }
  }

  return (
    <ModalShell title="Edit Ad" onClose={onClose} wide>
      <form onSubmit={handleSubmit} className="space-y-4">
        <AdFields
          form={form}
          update={update}
          states={states}
          sublocations={sublocations}
          videos={videos}
        />
        <FormFooter msg={msg} submitting={submitting} label="Save Changes" />
      </form>
    </ModalShell>
  )
}
