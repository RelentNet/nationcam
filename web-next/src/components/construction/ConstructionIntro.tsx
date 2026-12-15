import { ArrowRight } from 'lucide-react'
import type { ReactNode } from 'react'
import SectionHead from '@/components/ui/SectionHead'
import RuledGrid, { RuledCell } from '@/components/ui/RuledGrid'
import DataTable from '@/components/ui/DataTable'
import { buttonClasses } from '@/components/Button'
import { formatUSD, plans } from '@/lib/constructionPricing'

const includedItems = [
  {
    title: 'Private live view',
    text: 'Only your team can see the stream.',
  },
  {
    title: 'Overwatch',
    text: 'Every one of your cameras on one screen.',
  },
  {
    title: 'Time-lapse every 15 minutes',
    text: 'A still is captured every 15 minutes, with an archive you can browse by day.',
  },
  {
    title: 'Site conditions',
    text: 'Weather, satellite-detected lightning and NWS alerts for your site. The lightning data is informational only.',
  },
  {
    title: 'Invite your team',
    text: 'Add the people who need to watch the site.',
  },
  {
    title: 'Optional public page',
    text: 'If you want the exposure, your camera can also get a public page on NationCam.',
  },
]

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

export function IncludedSection() {
  return (
    <Section labelledBy="included-heading">
      <SectionHead
        id="included-heading"
        title="Every camera includes"
        body="On every plan, whichever camera you pick."
      />
      <RuledGrid as="ul" cols={3}>
        {includedItems.map((item) => (
          <RuledCell key={item.title} as="li" title={item.title}>
            <p>{item.text}</p>
          </RuledCell>
        ))}
      </RuledGrid>
    </Section>
  )
}

export function ComparePlans() {
  const included = <span className="text-text">Included</span>
  const dash = <span className="text-label">—</span>
  return (
    <Section id="compare" labelledBy="compare-heading">
      <SectionHead
        id="compare-heading"
        title="Compare plans"
        body="The three plans side by side, priced per camera, per month."
      />
      <DataTable
        caption="Plan comparison table, scrolls sideways on small screens"
        minWidth={640}
        columns={[
          { key: 'feature', header: 'Feature' },
          ...plans.map((p) => ({
            key: p.id,
            header: p.name,
            sub: `from ${formatUSD(p.monthly)}`,
            highlight: true,
          })),
        ]}
        rows={[
          {
            key: 'live',
            cells: [
              'Private live view and Overwatch',
              included,
              included,
              included,
            ],
          },
          {
            key: 'users',
            cells: ['Unlimited team users', included, included, included],
          },
          {
            key: 'conditions',
            cells: [
              'Site conditions: weather, satellite-detected lightning, NWS alerts',
              included,
              included,
              included,
            ],
          },
          {
            key: 'timelapse',
            cells: [
              'Time-lapse photo',
              'Every 15 minutes',
              'Every minute',
              'Every minute',
            ],
          },
          {
            key: 'video',
            cells: [
              'Recorded video (coming soon)',
              ...plans.map((p) => (
                <span key={p.id} className="text-label">
                  {p.recordedVideoDays} days
                </span>
              )),
            ],
          },
          {
            key: 'photos',
            cells: [
              'Photos kept',
              '1 year after the project',
              '3 years',
              'Permanently',
            ],
          },
          {
            key: 'station',
            cells: [
              'On-site weather station service',
              '+$15 / month per site',
              '+$15 / month per site',
              included,
            ],
          },
          {
            key: 'film',
            cells: [
              'Edited time-lapse film at project end',
              dash,
              dash,
              included,
            ],
          },
        ]}
      />
    </Section>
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

export function FaqSection() {
  return (
    <Section labelledBy="faq-heading">
      <div className="grid grid-cols-1 gap-12 min-[900px]:grid-cols-[5fr_7fr] min-[900px]:gap-16">
        <SectionHead
          id="faq-heading"
          title="Before you ask"
          body="The short answers to what people ask before they request a quote."
          stacked
          className="mb-0! self-start"
        />
        <div className="border-t border-border">
          {faqs.map((f) => (
            <details key={f.q} className="group border-b border-border">
              <summary className="flex cursor-pointer list-none items-center justify-between gap-4 py-5 font-medium text-text transition-colors group-open:text-accent-ink hover:text-accent-ink [&::-webkit-details-marker]:hidden">
                {f.q}
                <span
                  aria-hidden="true"
                  className="font-mono text-lg leading-none font-semibold text-accent-fg before:content-['+'] group-open:before:content-['−']"
                />
              </summary>
              <p className="max-w-[64ch] pb-5 text-sm text-subtext1">{f.a}</p>
            </details>
          ))}
        </div>
      </div>
    </Section>
  )
}

/** Free-camera cross-link, at the end of the page. */
export function FreeCameraLink() {
  return (
    <Section label="Free camera">
      <div className="grid grid-cols-1 items-center gap-4 rounded-xl border border-border bg-surface0 p-6 shadow-[inset_3px_0_0_var(--color-accent)] md:grid-cols-[1fr_auto]">
        <div>
          <p className="mb-0 font-display text-lg leading-snug font-semibold text-text">
            Have a site worth watching? You may qualify for a free NationCam
            camera with a public live view.
          </p>
        </div>
        {/* Plain anchor: /free-camera is added in a separate PR. */}
        <a
          href="/free-camera"
          className={buttonClasses({ variant: 'secondary', size: 'marketing' })}
        >
          See how it works
          <ArrowRight size={16} aria-hidden="true" />
        </a>
      </div>
    </Section>
  )
}
