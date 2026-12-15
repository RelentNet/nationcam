import { Link } from '@tanstack/react-router'
import { ArrowRight } from 'lucide-react'
import type { WallCamera } from '@/lib/homeWall'
import {
  SPONSOR_EXCLUSIVE_MONTHLY,
  SPONSOR_SHARED_MONTHLY,
  wallOffer,
} from '@/lib/homeWall'

/**
 * The rail's offer beside a camera, the same one the Live Wall makes
 * (`wallOffer`): sponsorship at a location cleared for it, a free camera
 * everywhere else. A state DOT's feed never gets sponsor copy.
 */
export default function OfferCard({ cam }: { cam: WallCamera | null }) {
  const offer = wallOffer(cam)
  const sponsor = offer.kind === 'sponsor'
  return (
    <Link
      to={offer.to}
      search={
        sponsor ? { topic: 'sponsor', camera: cam?.video.title } : undefined
      }
      className={`wall-card group bg-surface0 ${sponsor ? 'primary' : ''}`}
    >
      <span className="mb-2 block font-mono text-[11px] tracking-[0.12em] text-subtext0 uppercase">
        {sponsor ? 'Local sponsorship' : 'Public camera'}
      </span>
      <strong className="block font-display text-[22px] leading-none font-extrabold tracking-[0.02em] uppercase">
        {offer.title}
      </strong>
      <span className="mt-1 block text-sm leading-snug text-subtext1">
        {offer.text}
      </span>
      {sponsor ? (
        <>
          <span className="num mt-3 block text-sm leading-snug text-text">
            ${SPONSOR_SHARED_MONTHLY}/mo shared or ${SPONSOR_EXCLUSIVE_MONTHLY}
            /mo exclusive, with counted plays and clicks.
          </span>
          {/* The card is the link; this is its button face. */}
          <span className="mt-4 flex h-11 items-center justify-center gap-2 rounded-[2px] bg-accent px-4 font-display text-[15px] font-bold tracking-[0.1em] text-on-accent uppercase transition-colors group-hover:bg-accent-hover">
            Sponsor this feed
            <ArrowRight size={16} aria-hidden="true" />
          </span>
        </>
      ) : (
        <span className="mt-3 inline-flex items-center gap-1.5 font-display text-[15px] font-bold tracking-[0.1em] text-accent-ink uppercase">
          Apply for a free camera
          <ArrowRight size={16} aria-hidden="true" />
        </span>
      )}
    </Link>
  )
}
