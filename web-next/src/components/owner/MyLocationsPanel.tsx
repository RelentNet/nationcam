import { useEffect, useMemo, useState } from 'react'
import { Link } from '@tanstack/react-router'
import { CloudSun, Landmark, Pencil, Trash2 } from 'lucide-react'
import type { OwnerSublocation, State, Visibility } from '@/lib/types'
import type { FormMsg } from '@/components/dashboardUi'
import {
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
  ReviewNote,
  StatusPill,
  VisibilityPill,
} from '@/components/owner/ownerUi'
import {
  createMySublocation,
  deleteMySublocation,
  fetchStates,
  updateMySublocation,
} from '@/lib/api'
import { useAuth } from '@/hooks/useAuth'

/* ════════════════════════════════════════════════
   My Locations Panel (DAN-41, per account since DAN-382) —
   one account's sublocations, any status; the dashboard
   fetches and filters them. Viewers get a read-only
   list. Add form: name, state,
   description, address, optional coordinates, host
   name/url. Delete only while it has no cameras (the
   API 409s otherwise; the message surfaces inline).
   On a paying account (`paying`, DAN-627) the add form
   also asks who can see the place: private (the default
   there, live at once) or public (reviewed first). The
   API decides; an account that is not paying never
   sends the field and gets a public, reviewed place.
   ════════════════════════════════════════════════ */

type LocationForm = {
  name: string
  description: string
  stateId: number | ''
  address: string
  lat: string
  lng: string
  hostName: string
  hostUrl: string
  visibility: Visibility
}

function emptyLocationForm(): LocationForm {
  return {
    visibility: 'private',
    name: '',
    description: '',
    stateId: '',
    address: '',
    lat: '',
    lng: '',
    hostName: '',
    hostUrl: '',
  }
}

function locationToForm(s: OwnerSublocation): LocationForm {
  return {
    name: s.name,
    description: s.description,
    stateId: s.state_id,
    address: s.address,
    lat: s.lat?.toString() ?? '',
    lng: s.lng?.toString() ?? '',
    hostName: s.host_name,
    hostUrl: s.host_url,
    // The edit form never sends it: only NationCam changes visibility.
    visibility: s.visibility ?? 'public',
  }
}

export default function MyLocationsPanel({
  locations,
  accountId,
  canEdit,
  paying = false,
  loading,
  loadError,
  onChanged,
}: {
  /** True when the account is on a plan and in service: its locations may
   *  be private, and those skip review. */
  paying?: boolean
  /** This account's locations only (the dashboard fetches and filters). */
  locations: Array<OwnerSublocation>
  /** The account new locations are filed under; null = the caller's
   *  personal account, which the API creates on first use. */
  accountId: number | null
  /** False for a viewer: the list is read-only, no create/edit/delete. */
  canEdit: boolean
  loading: boolean
  loadError: string | null
  /** Re-fetch the dashboard's owner data after a write. */
  onChanged: () => Promise<void>
}) {
  const { getToken } = useAuth()

  const [states, setStates] = useState<Array<State>>([])

  // Only the add/edit forms need the state list.
  useEffect(() => {
    if (!canEdit) return
    fetchStates()
      .then(setStates)
      .catch(() => {})
  }, [canEdit])

  const refresh = onChanged

  const [showCreate, setShowCreate] = useState(false)
  const [form, setForm] = useState<LocationForm>(emptyLocationForm)
  const update = (patch: Partial<LocationForm>) =>
    setForm((f) => ({ ...f, ...patch }))
  const [submitting, setSubmitting] = useState(false)
  const [msg, setMsg] = useState<FormMsg>(null)
  useAutoHide(msg, setMsg)

  const [confirmDelete, setConfirmDelete] = useState<{
    id: number
    name: string
  } | null>(null)
  const [deleting, setDeleting] = useState(false)
  const [deleteMsg, setDeleteMsg] = useState<FormMsg>(null)
  useAutoHide(deleteMsg, setDeleteMsg)
  const [editing, setEditing] = useState<OwnerSublocation | null>(null)

  const sortedLocations = useMemo(
    () => [...locations].sort((a, b) => a.name.localeCompare(b.name)),
    [locations],
  )

  const buildInput = (f: LocationForm) => ({
    account_id: accountId ?? undefined,
    name: f.name,
    description: f.description || undefined,
    state_id: Number(f.stateId),
    address: f.address || undefined,
    lat: f.lat.trim() === '' ? null : Number(f.lat),
    lng: f.lng.trim() === '' ? null : Number(f.lng),
    host_name: f.hostName || undefined,
    host_url: f.hostUrl || undefined,
    // Only a paying account chooses; anywhere else the API's default
    // (public, reviewed) applies and `private` would be refused.
    visibility: paying ? f.visibility : undefined,
  })

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault()
    if (!form.name || !form.stateId) {
      setMsg({ text: 'Name and state are required.', ok: false })
      return
    }
    setSubmitting(true)
    setMsg(null)
    try {
      const token = await getToken()
      const made = await createMySublocation(buildInput(form), token)
      setMsg({
        text:
          made.status === 'approved'
            ? 'Location added. It is private: only people in this account can see it.'
            : 'Location submitted for review!',
        ok: true,
      })
      setForm(emptyLocationForm())
      setShowCreate(false)
      await refresh()
    } catch (err) {
      setMsg({
        text: err instanceof Error ? err.message : 'Failed to add location.',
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
      await deleteMySublocation(confirmDelete.id, token)
      setConfirmDelete(null)
      await refresh()
    } catch (err) {
      setDeleteMsg({
        text: err instanceof Error ? err.message : 'Failed to delete location.',
        ok: false,
      })
      setConfirmDelete(null)
    } finally {
      setDeleting(false)
    }
  }

  return (
    <>
      <div className="space-y-4">
        {canEdit ? (
          <PanelHeader
            title="Locations"
            subtitle={
              paying
                ? 'Places in this account — private ones are ready at once, public ones are reviewed first'
                : 'Places in this account — review takes place before they go public'
            }
            showCreate={showCreate}
            onToggleCreate={() => {
              setShowCreate(!showCreate)
              setMsg(null)
            }}
            createLabel="Add Location"
          />
        ) : (
          <PanelHeaderStatic
            title="Locations"
            subtitle="Places in this account — you can view them but not change them"
          />
        )}

        {canEdit && showCreate && (
          <CreatePanel>
            <form onSubmit={handleSubmit} className="space-y-4">
              <div className="grid gap-4 sm:grid-cols-2">
                <FormField
                  label="Name"
                  value={form.name}
                  onChange={(v) => update({ name: v })}
                  placeholder="e.g. Miami Beach"
                />
                <SelectField
                  label="State"
                  options={states.map((s) => ({
                    value: s.state_id,
                    label: s.name,
                  }))}
                  selectedValue={form.stateId}
                  onSelect={(v) => update({ stateId: Number(v) })}
                />
              </div>
              <FormField
                label="Description"
                value={form.description}
                onChange={(v) => update({ description: v })}
                placeholder="Optional"
              />
              <FormField
                label="Address"
                value={form.address}
                onChange={(v) => update({ address: v })}
                placeholder="Optional"
              />
              <div className="grid gap-4 sm:grid-cols-2">
                <FormField
                  label="Latitude (optional)"
                  type="number"
                  value={form.lat}
                  onChange={(v) => update({ lat: v })}
                  placeholder="29.277"
                />
                <FormField
                  label="Longitude (optional)"
                  type="number"
                  value={form.lng}
                  onChange={(v) => update({ lng: v })}
                  placeholder="-89.354"
                />
              </div>
              <div className="grid gap-4 sm:grid-cols-2">
                <FormField
                  label="Host name (optional)"
                  value={form.hostName}
                  onChange={(v) => update({ hostName: v })}
                  placeholder="Venice Marina"
                />
                <FormField
                  label="Host website (optional)"
                  type="url"
                  value={form.hostUrl}
                  onChange={(v) => update({ hostUrl: v })}
                  placeholder="https://www.venicemarina.com"
                />
              </div>
              {paying && (
                <div>
                  <SelectField
                    label="Who can see it"
                    options={[
                      {
                        value: 'private',
                        label: 'Private: only people in this account',
                      },
                      {
                        value: 'public',
                        label: 'Public: listed on NationCam after review',
                      },
                    ]}
                    selectedValue={form.visibility}
                    onSelect={(v) =>
                      update({
                        visibility: v === 'public' ? 'public' : 'private',
                      })
                    }
                  />
                  <p className="mb-0 mt-1.5 text-xs text-subtext0">
                    {form.visibility === 'private'
                      ? 'Ready at once. Cameras you add here are live straight away and only your account can watch them.'
                      : 'NationCam reviews a public place and its cameras before anyone else can see them.'}
                  </p>
                </div>
              )}
              <FormFooter
                msg={msg}
                submitting={submitting}
                label={
                  paying && form.visibility === 'private'
                    ? 'Add location'
                    : 'Submit for review'
                }
              />
            </form>
          </CreatePanel>
        )}

        {loadError && (
          <p className="mb-0 rounded-lg bg-live/10 px-3.5 py-2.5 text-sm text-live">
            {loadError}
          </p>
        )}
        {deleteMsg && (
          <p
            className={`mb-0 rounded-lg px-3.5 py-2.5 text-sm ${
              deleteMsg.ok ? 'bg-teal/10 text-teal' : 'bg-live/10 text-live'
            }`}
          >
            {deleteMsg.text}
          </p>
        )}

        <DataList
          loading={loading}
          empty={!loadError && sortedLocations.length === 0}
          emptyIcon={Landmark}
          emptyText={
            canEdit
              ? 'No locations yet — add one to get started'
              : 'No locations to show'
          }
        >
          {sortedLocations.map((s, i) => (
            <LocationRow
              key={s.sublocation_id}
              location={s}
              index={i}
              canEdit={canEdit}
              onEdit={() => setEditing(s)}
              onDelete={() =>
                setConfirmDelete({ id: s.sublocation_id, name: s.name })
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
        <EditLocationModal
          location={editing}
          states={states}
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

/* ──── Location Row ──── */

function LocationRow({
  location,
  index,
  canEdit,
  onEdit,
  onDelete,
}: {
  location: OwnerSublocation
  index: number
  canEdit: boolean
  onEdit: () => void
  onDelete: () => void
}) {
  return (
    <div
      className="flex items-start gap-4 px-4 py-4 transition-colors duration-150 hover:bg-surface1/40 sm:px-5"
      style={staggerStyle(index)}
    >
      <Landmark size={18} className="text-accent" />
      <div className="min-w-0 flex-1">
        <div className="flex flex-wrap items-center gap-2">
          <p className="mb-0 min-w-0 truncate font-display text-sm font-semibold text-text sm:text-body">
            {location.name}
          </p>
          <StatusPill status={location.status} />
          {location.visibility && (
            <VisibilityPill isPrivate={location.visibility === 'private'} />
          )}
        </div>
        <p className="mb-0 mt-0.5 truncate text-xs text-subtext0">
          {location.state_name} &middot; {location.video_count} camera
          {location.video_count !== 1 ? 's' : ''}
        </p>
        <ReviewNote note={location.review_note} />
        {location.status === 'approved' && (
          <Link
            to="/dashboard/sites/$locationId"
            params={{ locationId: String(location.sublocation_id) }}
            className="mt-1.5 inline-flex items-center gap-1 text-xs font-medium text-accent-ink hover:underline"
          >
            <CloudSun size={13} />
            Site weather and history
          </Link>
        )}
      </div>
      {canEdit && (
        <div className="flex shrink-0 flex-col items-center gap-1 sm:flex-row">
          <ActionBtn icon={Pencil} onClick={onEdit} label="Edit" />
          <ActionBtn
            icon={Trash2}
            onClick={onDelete}
            label={
              location.video_count > 0
                ? 'Delete or move its cameras first'
                : 'Delete'
            }
            variant="danger"
          />
        </div>
      )}
    </div>
  )
}

/* ──── Edit Location Modal ──── */

function EditLocationModal({
  location,
  states,
  getToken,
  onSuccess,
  onClose,
}: {
  location: OwnerSublocation
  states: Array<State>
  getToken: () => Promise<string | null>
  onSuccess: () => void
  onClose: () => void
}) {
  const [form, setForm] = useState<LocationForm>(() => locationToForm(location))
  const update = (patch: Partial<LocationForm>) =>
    setForm((f) => ({ ...f, ...patch }))
  const [submitting, setSubmitting] = useState(false)
  const [msg, setMsg] = useState<FormMsg>(null)
  useAutoHide(msg, setMsg)

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault()
    if (!form.name || !form.stateId) {
      setMsg({ text: 'Name and state are required.', ok: false })
      return
    }
    setSubmitting(true)
    setMsg(null)
    try {
      const token = await getToken()
      await updateMySublocation(
        location.sublocation_id,
        {
          name: form.name,
          description: form.description || undefined,
          state_id: Number(form.stateId),
          address: form.address || undefined,
          lat: form.lat.trim() === '' ? null : Number(form.lat),
          lng: form.lng.trim() === '' ? null : Number(form.lng),
          host_name: form.hostName || undefined,
          host_url: form.hostUrl || undefined,
          // Not on this form; sent back so saving does not clear it (the
          // host is replaced whole).
          host_since: location.host_since,
        },
        token,
      )
      onSuccess()
    } catch (err) {
      setMsg({
        text: err instanceof Error ? err.message : 'Failed to update location.',
        ok: false,
      })
    } finally {
      setSubmitting(false)
    }
  }

  return (
    <ModalShell title="Edit Location" onClose={onClose}>
      <form onSubmit={handleSubmit} className="space-y-4">
        <FormField
          label="Name"
          value={form.name}
          onChange={(v) => update({ name: v })}
          placeholder="e.g. Miami Beach"
        />
        <SelectField
          label="State"
          options={states.map((s) => ({ value: s.state_id, label: s.name }))}
          selectedValue={form.stateId}
          onSelect={(v) => update({ stateId: Number(v) })}
        />
        <FormField
          label="Description"
          value={form.description}
          onChange={(v) => update({ description: v })}
          placeholder="Optional"
        />
        <FormField
          label="Address"
          value={form.address}
          onChange={(v) => update({ address: v })}
          placeholder="Optional"
        />
        <div className="grid gap-4 sm:grid-cols-2">
          <FormField
            label="Latitude (optional)"
            type="number"
            value={form.lat}
            onChange={(v) => update({ lat: v })}
            placeholder="29.277"
          />
          <FormField
            label="Longitude (optional)"
            type="number"
            value={form.lng}
            onChange={(v) => update({ lng: v })}
            placeholder="-89.354"
          />
        </div>
        <div className="grid gap-4 sm:grid-cols-2">
          <FormField
            label="Host name (optional)"
            value={form.hostName}
            onChange={(v) => update({ hostName: v })}
            placeholder="Venice Marina"
          />
          <FormField
            label="Host website (optional)"
            type="url"
            value={form.hostUrl}
            onChange={(v) => update({ hostUrl: v })}
            placeholder="https://www.venicemarina.com"
          />
        </div>
        <FormFooter msg={msg} submitting={submitting} label="Save Changes" />
      </form>
    </ModalShell>
  )
}
