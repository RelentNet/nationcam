import type { Frame } from '@/lib/types'
import {
  LIGHTNING_FOOTNOTE,
  OPEN_METEO_CREDIT,
  frameConditionsLine,
} from '@/lib/frameConditions'

/**
 * The conditions line under the picture in the member's photo viewer
 * (DAN-577): what the weather recorder stored for the place and time of the
 * selected still. The wording is `frameConditionsLine`'s; this only lays it
 * out. Renders nothing for a frame that carries no conditions.
 */
export default function FrameConditionsRow({
  frame,
}: {
  frame: Pick<Frame, 'conditions' | 'conditions_note'>
}) {
  const line = frameConditionsLine(frame)
  if (!line) return null
  return (
    <div
      data-testid="frame-conditions"
      className="border-t border-border px-5 py-3 font-mono text-xs text-subtext0"
    >
      {line.parts.length > 0 && (
        <p
          className="mb-1 text-sm text-text"
          title={
            line.alertNames.length > 0 ? line.alertNames.join(', ') : undefined
          }
        >
          {line.parts.join(' · ')}
        </p>
      )}
      {line.source && <p className="mb-0">{line.source}</p>}
      {line.note && <p className="mb-0">{line.note}</p>}
      {(line.lightningFootnote || line.openMeteoCredit) && (
        <p className="mt-1 mb-0 text-[11px] text-overlay1">
          {[
            line.lightningFootnote ? LIGHTNING_FOOTNOTE : null,
            line.openMeteoCredit ? OPEN_METEO_CREDIT : null,
          ]
            .filter(Boolean)
            .join(' ')}
        </p>
      )}
    </div>
  )
}
