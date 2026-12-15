import type { ReactNode } from 'react'

/**
 * The camera grid: 1 column, 2 from 560px, 3 from 960px, 12px apart. Put
 * `PosterTile`s inside. `dense` is for the wide directories and the strips
 * under a player: 2 columns, 3 from 768px, 4 from 1280px.
 * `compact` keeps two columns on phones, for narrow side columns.
 */
export default function CameraGrid({
  children,
  compact = false,
  dense = false,
  className = '',
}: {
  children: ReactNode
  compact?: boolean
  dense?: boolean
  className?: string
}) {
  const cols = dense
    ? 'grid-cols-2 md:grid-cols-3 xl:grid-cols-4'
    : compact
      ? 'grid-cols-2 min-[960px]:grid-cols-3'
      : 'grid-cols-1 min-[560px]:grid-cols-2 min-[960px]:grid-cols-3'
  return <div className={`grid gap-3 ${cols} ${className}`}>{children}</div>
}
