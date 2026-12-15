import { useState } from 'react'
import { Film } from 'lucide-react'
import type { Video } from '@/lib/types'
import { cameraThumbUrls } from '@/lib/adminOps'

/**
 * A camera's latest still in a 16:9 box, for a staff list row. Tries each
 * address `cameraThumbUrls` names and settles on the film icon when the
 * camera is not live or none of them loads, so a row never shows a broken
 * image.
 */
export default function CameraThumb({
  video,
  className = 'h-11 w-20',
}: {
  /** Undefined for a camera no longer in the staff list. */
  video: Video | undefined
  className?: string
}) {
  const urls = video ? cameraThumbUrls(video) : []
  // Failures are counted against the address list they happened on, so a
  // corrected still address is tried at once on a row that is already drawn.
  const key = urls.join('|')
  const [failure, setFailure] = useState({ key, count: 0 })
  const failed = failure.key === key ? failure.count : 0
  const src = urls.at(failed)

  return (
    <span
      className={`flex shrink-0 items-center justify-center overflow-hidden rounded-md bg-crust ${className}`}
    >
      {src ? (
        <img
          src={src}
          alt=""
          loading="lazy"
          decoding="async"
          onError={() => setFailure({ key, count: failed + 1 })}
          className="h-full w-full object-cover"
        />
      ) : (
        <Film size={16} className="text-subtext0" aria-hidden="true" />
      )}
    </span>
  )
}
