import { Check, Copy } from 'lucide-react'
import { SITE_URL } from '@/lib/seo'
import { buttonClasses } from '@/components/Button'
import { useCopy } from '@/components/viewing/Chrome'

interface EmbedSnippetProps {
  stateSlug: string
  sublocationSlug: string
  cameraSlug: string
  /** Camera title — used only for the iframe's `title` attribute. */
  title: string
  className?: string
}

/** Default iframe size (DAN-33 — locked decision, not configurable). */
export const EMBED_WIDTH = 400
export const EMBED_HEIGHT = 360

/** Absolute URL of the embed page for one camera. */
export function embedUrl(
  stateSlug: string,
  sublocationSlug: string,
  cameraSlug: string,
): string {
  return `${SITE_URL}/embed/${stateSlug}/${sublocationSlug}/${cameraSlug}`
}

/** The `<iframe>` snippet a host pastes into their own site. */
export function embedSnippetCode({
  stateSlug,
  sublocationSlug,
  cameraSlug,
  title,
}: Omit<EmbedSnippetProps, 'className'>): string {
  const src = embedUrl(stateSlug, sublocationSlug, cameraSlug)
  // The title is the owner's own text and lands inside an HTML attribute.
  const safeTitle = title
    .replace(/&/g, '&amp;')
    .replace(/"/g, '&quot;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
  return `<iframe src="${src}" width="${EMBED_WIDTH}" height="${EMBED_HEIGHT}" style="border:0" loading="lazy" title="${safeTitle} — NationCam"></iframe>`
}

/**
 * A read-only code box with the host iframe snippet and a copy button — the
 * "Embed this camera" content shown on the camera page and in the dashboard's
 * camera row (DAN-33). Each call site provides its own disclosure/toggle.
 */
export default function EmbedSnippet({
  stateSlug,
  sublocationSlug,
  cameraSlug,
  title,
  className = '',
}: EmbedSnippetProps) {
  const [copied, copy] = useCopy()
  const code = embedSnippetCode({
    stateSlug,
    sublocationSlug,
    cameraSlug,
    title,
  })

  return (
    <div
      className={`rounded-[2px] border border-border bg-base p-4 ${className}`}
    >
      <div className="mb-3 flex flex-wrap items-center justify-between gap-3">
        <p className="mb-0 max-w-[65ch] text-sm leading-snug text-subtext1">
          Paste this into your site to show this camera: a live still (or
          player), current conditions, and a link back to NationCam.
        </p>
        <button
          type="button"
          onClick={() => copy(code)}
          className={buttonClasses({
            variant: 'secondary',
            size: 'sm',
            className: 'w-28 shrink-0',
          })}
        >
          {copied ? (
            <Check size={14} aria-hidden="true" />
          ) : (
            <Copy size={14} aria-hidden="true" />
          )}
          {copied ? 'Copied' : 'Copy code'}
        </button>
      </div>
      <code className="block font-mono text-xs break-all whitespace-pre-wrap text-text">
        {code}
      </code>
    </div>
  )
}
