import type { Conditions } from '@/lib/types'
import { dayLabel } from '@/lib/siteHistory'

const r = Math.round

/**
 * The next 12 hours and the 3-day forecast of a location, from
 * `get-location-conditions`. Open-Meteo's forecast, credited below it.
 */
export default function SiteForecast({
  conditions,
}: {
  conditions: Conditions
}) {
  if (conditions.hourly.length === 0 && conditions.forecast.length === 0)
    return null
  return (
    <div className="space-y-4" data-testid="site-forecast">
      {conditions.hourly.length > 0 && (
        <div className="-mx-1 flex gap-2 overflow-x-auto px-1 pb-2">
          {conditions.hourly.map((h, i) => (
            <div
              key={i}
              className="flex w-[84px] shrink-0 flex-col items-center gap-1.5 rounded-lg border border-border bg-surface0 px-2 py-3"
            >
              <span className="font-mono text-[11px] text-label">{h.hour}</span>
              <span className="font-display text-xl font-bold text-text tabular-nums">
                {r(h.temp_f)}°
              </span>
              <span className="font-mono text-[11px] text-label tabular-nums">
                {r(h.rain_pct)}% rain
              </span>
              <span className="font-mono text-[11px] text-label tabular-nums">
                {r(h.wind_mph)} mph
              </span>
            </div>
          ))}
        </div>
      )}
      {conditions.forecast.length > 0 && (
        <div className="grid gap-3 sm:grid-cols-3">
          {conditions.forecast.map((d) => (
            <div
              key={d.date}
              className="rounded-lg border border-border bg-surface0 px-4 py-3"
            >
              <p className="mono-label mb-2 leading-none">{dayLabel(d.date)}</p>
              <div className="flex items-baseline gap-2">
                <span className="font-display text-2xl font-bold text-text tabular-nums">
                  {r(d.high_f)}°
                </span>
                <span className="text-sm text-label">{r(d.low_f)}° low</span>
              </div>
              <div className="mt-2 grid grid-cols-2 gap-x-3 gap-y-1 font-mono text-xs text-label">
                <span>Rain {r(d.precip_chance)}%</span>
                <span>Wind {r(d.wind_max_mph)} mph</span>
              </div>
            </div>
          ))}
        </div>
      )}
      <p className="mb-0 font-mono text-[11px] text-label">
        Forecast for the location&apos;s coordinates. Weather data by
        Open-Meteo.com
      </p>
    </div>
  )
}
