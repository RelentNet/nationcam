import { Link } from '@tanstack/react-router'
import { ArrowRight } from 'lucide-react'
import type { ReactNode } from 'react'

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
      <h2 id="faq-heading" className="mb-6">
        Before you ask
      </h2>
      <div className="grid grid-cols-1 gap-x-12 border-t border-border md:grid-cols-2">
        {[faqs.slice(0, half), faqs.slice(half)].map((column, i) => (
          <div key={i}>
            {column.map((f) => (
              <details key={f.q} className="group border-b border-border">
                <summary className="flex cursor-pointer list-none items-center justify-between gap-4 py-4 font-medium text-text transition-colors group-open:text-accent-ink hover:text-accent-ink [&::-webkit-details-marker]:hidden">
                  {f.q}
                  <span
                    aria-hidden="true"
                    className="font-mono text-lg leading-none font-semibold text-accent-fg before:content-['+'] group-open:before:content-['−']"
                  />
                </summary>
                <p className="max-w-[64ch] pb-4 text-sm text-subtext1">{f.a}</p>
              </details>
            ))}
          </div>
        ))}
      </div>
      <p className="mt-8 mb-0 flex flex-wrap items-center gap-x-4 gap-y-2 text-text">
        Have a site worth watching? You may qualify for a free NationCam camera
        with a public live view.
        <Link
          to="/free-camera"
          className="inline-flex items-center gap-1.5 font-semibold text-accent-ink underline-offset-4 hover:underline"
        >
          See how it works
          <ArrowRight size={16} aria-hidden="true" />
        </Link>
      </p>
    </Section>
  )
}
