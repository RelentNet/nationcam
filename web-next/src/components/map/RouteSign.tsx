interface RouteSignProps {
  stateAbbr: string
  route?: string
  className?: string
}

export function RouteSign({
  stateAbbr,
  route,
  className = '',
}: RouteSignProps) {
  if (!stateAbbr) return null
  return (
    <span
      className={`inline-flex items-center gap-2 rounded-[2px] border border-[var(--color-highway-border)] bg-[var(--color-highway)] px-2 py-1 font-mono text-xs leading-none font-semibold tracking-wide whitespace-nowrap text-white ${className}`}
    >
      {stateAbbr}
      {route && <> · {route}</>}
    </span>
  )
}

export default RouteSign

export function OnAirBadge({
  channel,
  className = '',
}: {
  channel?: number | string
  className?: string
}) {
  return (
    <span
      className={`inline-flex items-center gap-2 rounded-[2px] border border-border bg-surface0 px-2 py-1 font-mono text-xs leading-none font-semibold tracking-wide whitespace-nowrap text-text ${className}`}
    >
      <span
        aria-hidden="true"
        className="size-2 rounded-full bg-live shadow-[0_0_8px_var(--color-live-glow)]"
      />
      ON AIR{channel != null && ` · CH ${String(channel).padStart(2, '0')}`}
    </span>
  )
}
