import { useEffect, useState } from 'react'
import type { Branding } from '@/lib/types'
import { afterLoadIdle } from '@/lib/afterLoadIdle'

interface LocationsHeroSectionProps {
  title: string
  /** A state's or location's own branding; pages with none leave it out. */
  branding?: Branding
  /** Breadcrumb trail (`LocationCrumbs`), on the line above the title. */
  breadcrumb?: React.ReactNode
  /** Stat line under the title (live count, views, local time, …). */
  stats?: React.ReactNode
  /** One line under the stats: the entity's `description`. */
  tagline?: string
  /** Controls at the right of the title row (previous / next camera, …). */
  actions?: React.ReactNode
  /** Tourism link used when `branding.tourism_url` is empty (a sublocation
   *  inherits its state's). */
  fallbackTourism?: { name: string; url: string }
  /** Show the branding's sponsor logo and link. Off unless the page says the
   *  place is cleared for a paid sponsor: never on a state page or a DOT feed. */
  allowSponsorBranding?: boolean
}

/**
 * First-frame still for a bundled `/videos/*.webm` hero (`*.poster.webp`
 * beside it, ~20–45 KB). It paints at once while the video loads after the
 * page (DAN-239). A hero pasted as an external URL has no still.
 */
function heroPoster(url: string): string | undefined {
  const m = url.match(/^\/videos\/([\w.-]+)\.webm$/)
  return m ? `/videos/${m[1]}.poster.webp` : undefined
}

// videoType maps a hero video URL to a <source> type. Unknown extensions (e.g. a
// signed CDN URL with no extension) return undefined so the browser sniffs.
function videoType(url: string): string | undefined {
  if (url.endsWith('.webm')) return 'video/webm'
  if (url.endsWith('.mp4')) return 'video/mp4'
  if (url.endsWith('.ogg') || url.endsWith('.ogv')) return 'video/ogg'
  return undefined
}

/**
 * The viewing pages' masthead: a compact broadcast header, not a hero. One
 * line of breadcrumb, the title with its stat line, and the page's controls,
 * about 130px tall, so the player or the grid under it starts above the fold.
 *
 * Branding is optional and stays small: the logo beside the title, a wordmark
 * in place of the text title, the tourism link beside the breadcrumb and the
 * sponsor's logo at the right. A hero image or video uploaded for the place is
 * a faint backdrop behind the bar, washed with the page colour so the text
 * keeps its contrast in both themes. A place with no hero of its own gets a
 * plain bar (there is no default hero video any more).
 */
export default function LocationsHeroSection({
  title,
  branding,
  breadcrumb,
  stats,
  tagline,
  actions,
  fallbackTourism,
  allowSponsorBranding = false,
}: LocationsHeroSectionProps) {
  const hero = branding?.hero_url ?? ''
  const heroIsImage = branding?.hero_kind === 'image'
  const tourism = branding?.tourism_url
    ? { name: branding.tourism_name, url: branding.tourism_url }
    : fallbackTourism
  // Label falls back to the bare host ("explorelouisiana.com") when no name
  // is set. String ops rather than `new URL()` so a bad value can't throw in SSR.
  const tourismLabel =
    tourism?.name ||
    (tourism?.url ?? '').replace(/^https?:\/\/(www\.)?/, '').split('/')[0]
  const sponsorLogo = allowSponsorBranding ? branding?.sponsor_url : undefined
  const sponsorLink = branding?.sponsor_link ?? ''
  const external = sponsorLink.startsWith('http')

  // Decorative and multi-megabyte, so a hero video's <source> is only added
  // once the page has loaded (DAN-239).
  const [heroVideoReady, setHeroVideoReady] = useState(false)
  useEffect(() => {
    if (hero && !heroIsImage) afterLoadIdle(() => setHeroVideoReady(true))
  }, [hero, heroIsImage])

  // Beside the breadcrumb from `sm`; on a phone, where the crumbs wrap, it
  // sits on its own line under the title instead of floating between them.
  const tourismLink = (className: string) =>
    tourism?.url && (
      <a
        href={tourism.url}
        target="_blank"
        rel="noopener"
        className={`group inline-flex min-w-0 items-center gap-1.5 ${className}`}
      >
        <span className="max-sm:sr-only">Official tourism:</span>
        <span className="truncate font-medium text-accent-ink underline-offset-4 group-hover:underline">
          {tourismLabel} ↗
        </span>
      </a>
    )

  return (
    <header className="relative isolate border-b border-border">
      {hero && (
        <div
          aria-hidden="true"
          className="absolute inset-0 -z-10 overflow-hidden"
        >
          {heroIsImage ? (
            <img src={hero} alt="" className="h-full w-full object-cover" />
          ) : (
            <video
              autoPlay
              loop
              muted
              playsInline
              poster={heroPoster(hero)}
              className="h-full w-full object-cover"
            >
              {heroVideoReady && <source src={hero} type={videoType(hero)} />}
            </video>
          )}
          <div className="absolute inset-0 bg-linear-to-r from-base from-30% via-base/85 to-base/60" />
          <div className="absolute inset-x-0 bottom-0 h-6 bg-linear-to-t from-base to-transparent" />
        </div>
      )}

      <div className="measure pt-5 pb-4">
        {(breadcrumb || tourism?.url) && (
          <div
            className={`mb-2 flex flex-wrap items-center justify-between gap-x-6 gap-y-1 font-mono text-xs tracking-[0.06em] text-subtext1 uppercase ${breadcrumb ? '' : 'max-sm:hidden'}`}
          >
            {breadcrumb && (
              <nav
                aria-label="Breadcrumb"
                className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1"
              >
                {breadcrumb}
              </nav>
            )}
            {tourismLink('ml-auto max-sm:hidden')}
          </div>
        )}

        <div className="flex flex-wrap items-end justify-between gap-x-6 gap-y-3">
          <div className="flex min-w-0 items-center gap-3">
            {branding?.logo_url && (
              <img
                src={branding.logo_url}
                alt=""
                width={48}
                height={48}
                className="h-12 w-12 shrink-0 rounded-[2px] object-cover"
              />
            )}
            <div className="min-w-0">
              {/* A wordmark stands in for the text title; the h1 (with alt)
                  stays so the page keeps its heading for crawlers and readers. */}
              <h1 className="mb-0 font-display text-[32px] leading-[0.95] font-extrabold tracking-[0.01em] uppercase sm:text-[44px]">
                {branding?.title_url ? (
                  <img
                    src={branding.title_url}
                    alt={title}
                    // A wordmark drawn in dark ink vanishes on the carbon
                    // page: a soft light lift keeps its edges readable there.
                    // `html.dark`, not `dark:` — the site's theme is the class.
                    className="max-h-10 w-auto max-w-full [html.dark_&]:[filter:drop-shadow(0_0_1px_rgba(255,255,255,0.85))_drop-shadow(0_1px_12px_rgba(255,255,255,0.28))]"
                  />
                ) : (
                  title
                )}
              </h1>
              {stats && (
                <div className="mt-2 flex flex-wrap items-center gap-x-4 gap-y-1.5 font-mono text-xs tracking-[0.06em] text-subtext1 uppercase">
                  {stats}
                </div>
              )}
              {tourism?.url && (
                <div className="mt-2 font-mono text-xs tracking-[0.06em] uppercase sm:hidden">
                  {tourismLink('max-w-full')}
                </div>
              )}
              {tagline && (
                <p className="mt-1 mb-0 max-w-[65ch] text-sm leading-snug text-subtext1">
                  {tagline}
                </p>
              )}
            </div>
          </div>

          {(actions || sponsorLogo) && (
            <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
              {sponsorLogo && (
                <a
                  href={sponsorLink || undefined}
                  target={external ? '_blank' : undefined}
                  rel={external ? 'noopener noreferrer' : undefined}
                  className="flex items-center gap-2 text-sm text-subtext1"
                >
                  <span>Sponsored by</span>
                  <img
                    src={sponsorLogo}
                    alt={`${title} sponsor`}
                    className="h-10 rounded-[2px]"
                  />
                </a>
              )}
              {actions}
            </div>
          )}
        </div>
      </div>
    </header>
  )
}
