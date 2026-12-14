import type { WeatherDay, WeatherDays } from '@/lib/types'
import DataTable from '@/components/ui/DataTable'
import {
  coverageLow,
  coverageText,
  dayLabel,
  figure,
  flagLabel,
  flagTone,
  formatAt,
  primarySource,
  rainCoverageText,
  sourceLabel,
  usesOpenMeteo,
} from '@/lib/siteHistory'

const toneClass = {
  alert: 'bg-live/10 text-live',
  calm: 'bg-teal/10 text-teal',
  muted: 'bg-surface1 text-label',
} as const

function FlagCell({ day }: { day: WeatherDay }) {
  const { flag, reasons } = day.weather_day
  return (
    <div className="space-y-1" data-testid={`flag-${day.day}`}>
      <span
        className={`inline-block rounded-full px-2 py-0.5 font-mono text-[11px] font-medium ${toneClass[flagTone(flag)]}`}
      >
        {flagLabel(flag)}
      </span>
      {reasons.length > 0 && (
        <ul className="m-0 list-none space-y-0.5 p-0 font-mono text-[11px] leading-snug text-label">
          {reasons.map((r, i) => (
            <li key={i}>{r.detail}</li>
          ))}
        </ul>
      )}
    </div>
  )
}

function CoverageCell({
  day,
  threshold,
}: {
  day: WeatherDay
  threshold: number
}) {
  return (
    <ul className="m-0 list-none space-y-0.5 p-0 font-mono text-[11px] leading-snug">
      {day.sources.map((s) => (
        <li
          key={s.source}
          className={
            coverageLow(s.samples, s.expected_samples, threshold)
              ? 'text-live'
              : 'text-label'
          }
        >
          {sourceLabel(s.source)}: {coverageText(s.samples, s.expected_samples)}
          {s.rain_expected !== s.expected_samples ||
          s.rain_samples !== s.samples ? (
            <span
              className={`block ${
                coverageLow(s.rain_samples, s.rain_expected, threshold)
                  ? 'text-live'
                  : 'text-label'
              }`}
            >
              rain: {rainCoverageText(s)}
            </span>
          ) : null}
        </li>
      ))}
      {day.lightning_expected_samples > 0 && (
        <li
          className={
            coverageLow(
              day.lightning_samples,
              day.lightning_expected_samples,
              threshold,
            )
              ? 'text-live'
              : 'text-label'
          }
        >
          Lightning:{' '}
          {coverageText(day.lightning_samples, day.lightning_expected_samples)}
        </li>
      )}
      {day.sources.length === 0 && day.lightning_expected_samples === 0 && (
        <li className="text-live">Nothing recorded</li>
      )}
    </ul>
  )
}

/**
 * The weather days of a location (DAN-577): one row per local day, newest
 * first, with the figures of the source the day was judged on, the
 * coverage of every source (low coverage in the alert colour, so a thin day
 * is visible), and the flag with its reasons. The flag is worked out by the
 * API for each answer from the rules shown above the table.
 */
export default function WeatherDaysTable({ answer }: { answer: WeatherDays }) {
  const zone = answer.timezone
  const rows = answer.data.map((day) => {
    const p = primarySource(day)
    return {
      key: day.day,
      cells: [
        <div key="d">
          {dayLabel(day.day)}
          {!day.complete && (
            <span className="block font-mono text-[11px] font-normal text-label">
              so far
            </span>
          )}
          {day.from !== '' && day.to !== '' && (
            <span className="block font-mono text-[11px] font-normal text-label">
              {formatAt(day.from, zone)} – {formatAt(day.to, zone)}
            </span>
          )}
          {p?.backfilled && (
            <span
              className="block font-mono text-[11px] font-normal text-label"
              data-testid={`filled-in-${day.day}`}
            >
              Figures: {sourceLabel(p.source)}
            </span>
          )}
        </div>,
        <FlagCell key="f" day={day} />,
        p ? (
          <span key="r" className="tabular-nums">
            {figure(p.rain_in, ' in', 2)}
            {p.rain_hours !== null && p.rain_hours > 0 && (
              <span className="block font-mono text-[11px] text-label">
                over {figure(p.rain_hours, ' h', 2)}
              </span>
            )}
          </span>
        ) : (
          '—'
        ),
        p ? (
          <span key="w" className="tabular-nums">
            {figure(p.max_gust_mph, ' mph')}
            <span className="block font-mono text-[11px] text-label">
              wind {figure(p.max_wind_mph, ' mph')}
            </span>
          </span>
        ) : (
          '—'
        ),
        p ? (
          <span key="t" className="tabular-nums">
            {figure(p.min_temp_f, '°')} / {figure(p.max_temp_f, '°F')}
          </span>
        ) : (
          '—'
        ),
        <span key="l" className="tabular-nums">
          {day.lightning_alert_minutes === null
            ? '—'
            : `${day.lightning_alert_minutes} min`}
          {day.lightning_caution_minutes !== null && (
            <span className="block font-mono text-[11px] text-label">
              {day.lightning_caution_minutes} min within 30 mi
            </span>
          )}
        </span>,
        day.alerts.length === 0 ? (
          <span key="a" className="text-label">
            None seen
          </span>
        ) : (
          <ul key="a" className="m-0 list-none space-y-0.5 p-0 text-xs">
            {day.alerts.map((a, i) => (
              <li key={i}>
                {a.event}{' '}
                <span className="font-mono text-[11px] text-label">
                  ({a.severity})
                </span>
              </li>
            ))}
          </ul>
        ),
        <CoverageCell
          key="c"
          day={day}
          threshold={answer.coverage_threshold}
        />,
      ],
    }
  })

  return (
    <div className="space-y-2">
      <DataTable
        caption="Weather days"
        minWidth={980}
        columns={[
          { key: 'day', header: 'Day' },
          { key: 'flag', header: 'Weather day' },
          { key: 'rain', header: 'Rain' },
          { key: 'gust', header: 'Max gust' },
          { key: 'temp', header: 'Low / high' },
          { key: 'lightning', header: 'Lightning ≤10 mi' },
          { key: 'alerts', header: 'NWS alerts' },
          { key: 'coverage', header: 'Coverage' },
        ]}
        rows={rows}
      />
      <p className="mb-0 font-mono text-[11px] leading-normal text-label">
        Every source is judged on its own: a rule met by any of them makes a
        weather day, and its reason names the source and whether it was measured
        or a model. The figures shown are those of the best source with at least{' '}
        {Math.round(answer.coverage_threshold * 100)}% of its samples (a dash
        when none has); one filled in later was fetched after the fact, not
        recorded at the time. A day that met no rule is &quot;not a weather
        day&quot; only when some source has that much of its samples, rain
        judged on the hours that reported rain; otherwise it is Unknown. Days
        are midnight to midnight on the location&apos;s own clock (23 or 25
        hours when the clocks change). Lightning: Satellite-detected (NOAA
        GOES). Informational only — not a certified safety system.
        {usesOpenMeteo(answer.data) && ' Weather data by Open-Meteo.com'}
      </p>
    </div>
  )
}
