import { useId, useState } from 'react'
import { Loader2 } from 'lucide-react'
import type { ReactNode } from 'react'
import type { WeatherDayRules, WeatherDayRulesAnswer } from '@/lib/types'
import type { RulesForm } from '@/lib/siteHistory'
import { SEVERITIES, formFromRules, rulesFromForm } from '@/lib/siteHistory'
import { setWeatherDayRules } from '@/lib/api'
import { ModalShell } from '@/components/dashboardUi'
import Button from '@/components/Button'
import Field, { Input, Select } from '@/components/ui/Field'

/**
 * An account admin's dialog for the account's weather-day rules (DAN-577).
 * Every field is one rule; an empty field is a rule that is off. Saving
 * replaces the whole set; "Use the defaults" stores none. Nothing recorded
 * changes: the API works the flags out from the rules each time the days
 * are read, so every past day is judged anew.
 */
export default function DayRulesDialog({
  accountId,
  current,
  getToken,
  onSaved,
  onClose,
}: {
  accountId: number
  current: WeatherDayRulesAnswer
  getToken: () => Promise<string | null>
  onSaved: (next: WeatherDayRulesAnswer) => void
  onClose: () => void
}) {
  const [form, setForm] = useState<RulesForm>(formFromRules(current.rules))
  const [error, setError] = useState<{ field: string; text: string } | null>(
    null,
  )
  const [saving, setSaving] = useState(false)
  const id = useId()

  const set = (field: keyof RulesForm) => (v: string) =>
    setForm((f) => ({ ...f, [field]: v }))

  const save = async (rules: WeatherDayRules | null) => {
    setSaving(true)
    setError(null)
    try {
      onSaved(await setWeatherDayRules(accountId, rules, await getToken()))
    } catch (err) {
      setError({
        field: 'rules',
        text: err instanceof Error ? err.message : 'Could not save the rules.',
      })
    } finally {
      setSaving(false)
    }
  }

  const submit = (e: React.FormEvent) => {
    e.preventDefault()
    const check = rulesFromForm(form)
    if (!check.ok) {
      setError({ field: check.field, text: check.message })
      return
    }
    void save(check.rules)
  }

  const err = (field: keyof RulesForm) =>
    error?.field === field ? error.text : undefined
  const num = (
    field: keyof RulesForm,
    label: ReactNode,
    hint: string,
    placeholder: string,
  ) => (
    <Field
      label={label}
      htmlFor={`${id}-${field}`}
      hint={hint}
      error={err(field)}
    >
      <Input
        id={`${id}-${field}`}
        inputMode={field.startsWith('hours') ? 'text' : 'decimal'}
        value={form[field]}
        placeholder={placeholder}
        onChange={(e) => set(field)(e.target.value)}
      />
    </Field>
  )

  return (
    <ModalShell title="Weather-day rules" onClose={onClose} wide>
      <form onSubmit={submit} className="space-y-4" data-testid="rules-form">
        <p className="mb-0 text-sm text-subtext1">
          A day is a weather day when any rule below is met. Leave a field empty
          to turn that rule off. The rules apply to every location of the
          account and to every day already recorded.
        </p>
        <div className="grid gap-4 sm:grid-cols-2">
          {num('rain_in', 'Rain, inches or more', '0.01 to 20', '0.10')}
          {num('gust_mph', 'Gust, mph or more', '5 to 200', '30')}
          {num('min_temp_f', 'Low, °F or lower', '-80 to 130', '')}
          {num('max_temp_f', 'High, °F or higher', '-80 to 150', '')}
          {num(
            'lightning_alert_minutes',
            'Lightning within 10 mi, minutes',
            '1 to 1440, satellite-detected',
            '30',
          )}
          <Field
            label="NWS alert, this severity or worse"
            htmlFor={`${id}-sev`}
          >
            <Select
              id={`${id}-sev`}
              value={form.nws_severity}
              onChange={(e) => set('nws_severity')(e.target.value)}
            >
              <option value="">Off</option>
              {SEVERITIES.map((s) => (
                <option key={s} value={s}>
                  {s}
                </option>
              ))}
            </Select>
          </Field>
          {num(
            'hours_from',
            'Working hours from (HH:MM)',
            "On the location's own clock; empty for the whole day",
            '07:00',
          )}
          {num(
            'hours_to',
            'Working hours to (HH:MM)',
            '24:00 for midnight',
            '17:00',
          )}
        </div>
        {error && error.field === 'rules' && (
          <p
            role="alert"
            className="mb-0 rounded-r-md border-l-2 border-live bg-live-glow px-3 py-2 text-sm font-medium text-text"
          >
            {error.text}
          </p>
        )}
        <div className="flex flex-col-reverse gap-3 sm:flex-row sm:justify-between">
          <Button
            variant="ghost"
            disabled={saving || current.is_default}
            onClick={() => void save(null)}
          >
            Use the defaults
          </Button>
          <Button type="submit" disabled={saving}>
            {saving && <Loader2 size={15} className="animate-spin" />}
            {saving ? 'Saving...' : 'Save rules'}
          </Button>
        </div>
      </form>
    </ModalShell>
  )
}
