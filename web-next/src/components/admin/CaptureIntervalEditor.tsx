import { useEffect, useState } from 'react'
import type { AdminAccount, Plan, Video } from '@/lib/types'
import type { FormMsg } from '@/components/dashboardUi'
import { StatusBanner, useAutoHide } from '@/components/dashboardUi'
import {
  fetchAllAccounts,
  fetchPlans,
  setVideoCaptureInterval,
} from '@/lib/api'
import {
  STANDARD_CAPTURE_MINUTES,
  captureIntervalLabel,
  captureOptions,
} from '@/lib/capture'

/**
 * How often a camera is photographed for the archive (DAN-208), inside the
 * admin Edit Camera dialog: every 15, 5 or 1 minute. Saved on its own
 * (`PUT /cameras/{id}/capture-interval`), apart from the form above, like
 * the dewarp setting. The choices the camera's account plan does not allow
 * are disabled with the reason; the API decides, and its own message shows
 * if it refuses anyway.
 */
export default function CaptureIntervalEditor({
  video,
  getToken,
  onSaved,
}: {
  video: Video
  getToken: () => Promise<string | null>
  /** The setting saved; the list reloads but the dialog stays open. */
  onSaved: () => void
}) {
  // The dialog keeps the row it was opened with, so what was saved since is
  // held here.
  const [stored, setStored] = useState(
    video.capture_interval_set_minutes ?? STANDARD_CAPTURE_MINUTES,
  )
  const [effective, setEffective] = useState(
    video.capture_interval_minutes ?? STANDARD_CAPTURE_MINUTES,
  )
  const [choice, setChoice] = useState(stored)
  const [saving, setSaving] = useState(false)
  const [msg, setMsg] = useState<FormMsg>(null)
  useAutoHide(msg, setMsg)

  // The camera's account and the plans, to say which choices its plan
  // allows. null = the camera has no account; undefined = not known (still
  // loading, or the lookup failed), and then nothing is disabled.
  const accountId = video.account_id ?? null
  const [account, setAccount] = useState<AdminAccount | null | undefined>(
    accountId === null ? null : undefined,
  )
  const [plans, setPlans] = useState<Array<Plan>>([])
  useEffect(() => {
    if (accountId === null) return
    let alive = true
    getToken()
      .then((token) =>
        Promise.all([fetchAllAccounts(token), fetchPlans(token)]),
      )
      .then(([accounts, planList]) => {
        if (!alive) return
        setPlans(planList)
        setAccount(accounts.find((a) => a.account_id === accountId))
      })
      .catch(() => {
        // Not known: every choice stays enabled and the API has the say.
      })
    return () => {
      alive = false
    }
    // Once per dialog: getToken's identity changes with the auth state.
  }, [accountId])

  const options = captureOptions(account, plans)

  const save = async () => {
    setSaving(true)
    setMsg(null)
    try {
      const res = await setVideoCaptureInterval(
        video.video_id,
        choice,
        await getToken(),
      )
      setStored(res.set_minutes)
      setEffective(res.effective_minutes)
      setChoice(res.set_minutes)
      setMsg({
        text: `Photographed ${captureIntervalLabel(res.effective_minutes).toLowerCase()}.`,
        ok: true,
      })
      onSaved()
    } catch (err) {
      setMsg({
        text:
          err instanceof Error
            ? err.message
            : 'Failed to save the photo interval.',
        ok: false,
      })
    } finally {
      setSaving(false)
    }
  }

  return (
    <section className="mt-6 space-y-3 border-t border-overlay0 pt-5">
      <fieldset className="m-0 border-0 p-0">
        <legend className="mb-1 p-0 text-sm font-medium text-text">
          Photo every
        </legend>
        <p className="mb-3 text-xs text-subtext0">
          How often this camera is photographed for its archive. 15 minutes is
          the standard; faster needs an account plan that allows it.
        </p>
        <div className="space-y-2">
          {options.map((o) => (
            <label
              key={o.minutes}
              className={`flex items-start gap-3 rounded-md border px-3.5 py-2.5 transition-colors duration-150 ${
                choice === o.minutes
                  ? 'border-accent/40 bg-accent/8'
                  : 'border-border-input bg-base'
              } ${o.disabled ? 'cursor-not-allowed opacity-60' : 'cursor-pointer'}`}
            >
              <input
                type="radio"
                name={`capture-interval-${video.video_id}`}
                value={o.minutes}
                checked={choice === o.minutes}
                disabled={o.disabled}
                onChange={() => setChoice(o.minutes)}
                className="mt-0.5 accent-accent"
              />
              <span className="min-w-0">
                <span className="block text-sm font-medium text-text">
                  {o.label}
                  {o.minutes === STANDARD_CAPTURE_MINUTES && (
                    <span className="ml-2 font-mono text-[11px] font-normal text-subtext0 uppercase">
                      Standard
                    </span>
                  )}
                </span>
                {o.reason && (
                  <span className="mt-0.5 block text-xs text-subtext0">
                    {o.reason}
                  </span>
                )}
              </span>
            </label>
          ))}
        </div>
      </fieldset>
      <p className="mb-0 text-xs text-subtext1">
        Set to {captureIntervalLabel(stored).toLowerCase()}.
        {effective !== stored && (
          <>
            {' '}
            Photographed {captureIntervalLabel(effective).toLowerCase()} for
            now: the account&rsquo;s plan does not allow the setting, which
            applies again when it does.
          </>
        )}
      </p>
      {msg && <StatusBanner msg={msg} />}
      <button
        type="button"
        onClick={save}
        disabled={saving || choice === stored}
        className="rounded-lg bg-accent px-4 py-2 text-sm font-semibold text-crust transition-opacity disabled:opacity-60"
      >
        {saving ? 'Saving…' : 'Save photo interval'}
      </button>
    </section>
  )
}
