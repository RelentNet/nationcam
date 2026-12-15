import { Link } from '@tanstack/react-router'
import { ArrowRight } from 'lucide-react'
import type { ReactNode } from 'react'
import { caps, kicker } from '@/components/PageHead'

/** Section wrapper: the draft's measure column and section rhythm. */
export function Section({
  id,
  labelledBy,
  label,
  children,
}: {
  id?: string
  labelledBy?: string
  label?: string
  children: ReactNode
}) {
  return (
    <section
      id={id}
      aria-labelledby={labelledBy}
      aria-label={label}
      className="measure section-y scroll-mt-16"
    >
      {children}
    </section>
  )
}

const faqs = [
  {
    q: 'Can I use a camera I already have?',
    a: 'Yes. Pick Bring your own. It needs a standard RTSP video stream; we check compatibility with you.',
  },
  {
    q: 'What happens if a rented camera fails?',
    a: 'We swap it. Rented cameras are paid monthly and come back to us when the project wraps up.',
  },
  {
    q: 'Do I need internet at the site?',
    a: 'NationCam can provide it: cellular or satellite internet, managed and remotely supported by us, starting at $60 a month per site. One connection can serve several cameras on the same site. Or use your site connection and pay only for the streaming service.',
  },
  {
    q: 'Who installs the camera?',
    a: 'Each camera needs power at the mounting spot. Depending on where your site is, we install it, or you do with our help.',
  },
  {
    q: 'Who can see the stream?',
    a: 'Only your team. If you want the exposure, your camera can also get a public page on NationCam.',
  },
  {
    q: 'Is video recorded?',
    a: 'Not yet. Recorded video is coming soon: 7, 30 or 90 days by plan. Today every plan keeps a time-lapse photo archive you can browse by day, every 15 minutes on Essential and every minute on Pro and Premium, with the site weather recorded beside it.',
  },
  {
    q: 'Is the estimate the final price?',
    a: 'Estimate only. Installation is quoted for your site; final pricing is confirmed on the quote call.',
  },
]

/**
 * The page's last section: the short answers, two columns of them so opening
 * one only moves the questions under it, and the free-camera cross-link.
 */
export function FaqSection() {
  const half = Math.ceil(faqs.length / 2)
  return (
    <Section labelledBy="faq-heading">
      <div className="mb-6 flex flex-wrap items-end justify-between gap-x-12 gap-y-2 border-b border-border pb-5">
        <h2
          id="faq-heading"
          className={`mb-0 text-[clamp(28px,3.4vw,40px)] leading-none ${caps}`}
        >
          Before you ask
        </h2>
        <p className={`mb-0 ${kicker}`}>
          {String(faqs.length).padStart(2, '0')} plain answers
        </p>
      </div>
      <div className="grid grid-cols-1 border-t border-border md:grid-cols-2 md:divide-x md:divide-border">
        {[faqs.slice(0, half), faqs.slice(half)].map((column, i) => (
          <div key={i} className={i === 1 ? 'md:pl-8' : 'md:pr-8'}>
            {column.map((f, n) => (
              <details key={f.q} className="group border-b border-border">
                <summary className="grid cursor-pointer list-none grid-cols-[36px_minmax(0,1fr)_auto] items-center gap-3 py-4 font-medium text-text transition-colors group-open:text-accent-ink hover:text-accent-ink [&::-webkit-details-marker]:hidden">
                  <span className="font-mono text-xs text-subtext1">
                    Q{String(i * half + n + 1).padStart(2, '0')}
                  </span>
                  {f.q}
                  <span
                    aria-hidden="true"
                    className="font-mono text-lg leading-none font-semibold text-accent-fg before:content-['+'] group-open:before:content-['−']"
                  />
                </summary>
                <p className="max-w-[64ch] pb-4 pl-12 text-sm text-subtext1">
                  {f.a}
                </p>
              </details>
            ))}
          </div>
        ))}
      </div>
      <div className="mt-8 grid grid-cols-1 border border-border bg-surface0 sm:grid-cols-[auto_minmax(0,1fr)_auto] sm:items-stretch">
        <span
          className={`flex items-center border-b border-border px-5 py-3 shadow-[inset_3px_0_0_var(--color-accent)] sm:border-r sm:border-b-0 ${kicker}`}
        >
          Free public program
        </span>
        <p className="mb-0 flex items-center px-5 py-3 text-text">
          Have a site worth watching? You may qualify for a free NationCam
          camera with a public live view.
        </p>
        <Link
          to="/free-camera"
          className="flex items-center gap-1.5 border-t border-border px-5 py-3 font-mono text-xs font-semibold tracking-[0.08em] text-accent-ink uppercase transition-colors hover:bg-surface1 sm:border-t-0 sm:border-l"
        >
          See how it works
          <ArrowRight size={16} aria-hidden="true" />
        </Link>
      </div>
    </Section>
  )
}
