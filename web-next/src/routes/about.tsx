import { Link, createFileRoute } from '@tanstack/react-router'
import { ArrowRight } from 'lucide-react'
import type { ReactNode } from 'react'
import { seo } from '@/lib/seo'
import { formatUSD, getPlan } from '@/lib/constructionPricing'
import PageHead, { caps, kicker, pageShell, sharp } from '@/components/PageHead'
import { buttonClasses } from '@/components/Button'

export const Route = createFileRoute('/about')({
  head: () =>
    seo({
      title: 'About NationCam',
      description:
        'NationCam is a free network of live cameras across the United States, and a private camera wall for job sites, marinas and commercial properties.',
      path: '/about',
    }),
  component: AboutPage,
})

/** The two halves of the network, side by side under one statement. */
const jobs = [
  {
    key: '01 · Public network',
    title: 'Free public streams, coast to coast',
    text: 'Live views of marinas, waterfronts, landmarks and towns. No sign-up, no subscription, around the clock. Each camera is hosted by the place itself.',
  },
  {
    key: '02 · Private Overwatch',
    title: 'Private camera walls for teams',
    text: `Overwatch puts a company's own cameras on one private wall, with time-lapse and site weather, from ${formatUSD(getPlan('essential').monthly)} a camera a month.`,
  },
]

/** What the network does, one plain line each. No icons, no numbers made up. */
const capabilities = [
  {
    name: 'Free to watch',
    text: 'Every public feed plays in the browser with no account and no subscription.',
  },
  {
    name: 'Hosted by the places themselves',
    text: 'A marina, a hotel or a restaurant gives us power and a spot to mount it. We supply the camera, the stream and the page.',
  },
  {
    name: 'A page for every host',
    text: 'Each host gets a public page of their own to share and embed on their own site.',
  },
  {
    name: 'Private walls for business',
    text: "A company's own cameras on one private wall, visible only to its team.",
  },
  {
    name: 'Photo archive and site weather',
    text: 'Overwatch keeps a time-lapse photo archive with the weather recorded beside it.',
  },
]

const routes = [
  { to: '/locations' as const, key: 'Watch', label: 'Browse locations' },
  { to: '/pricing' as const, key: 'Private', label: 'See pricing' },
  {
    to: '/free-camera' as const,
    key: 'Host',
    label: 'Apply for a free camera',
  },
]

function Story({ title, children }: { title: string; children: ReactNode }) {
  return (
    <section className="grid grid-cols-1 border-b border-border lg:grid-cols-[minmax(0,4fr)_minmax(0,7fr)] lg:divide-x lg:divide-border">
      <h2 className={`mb-0 py-6 text-h2 lg:py-8 lg:pr-10 ${caps}`}>{title}</h2>
      <div className="max-w-[65ch] pb-6 lg:py-8 lg:pl-10 [&_p:last-child]:mb-0">
        {children}
      </div>
    </section>
  )
}

function AboutPage() {
  return (
    <div className={pageShell}>
      <PageHead
        title="Live cameras for everyone, private walls for business."
        lede="NationCam puts real-time views of places across the United States online, free to watch. The same network runs private camera walls for job sites, marinas and commercial properties."
      />

      <section
        aria-labelledby="jobs-heading"
        className="mt-10 border border-border"
      >
        <div className="flex min-h-10 items-center border-b border-border bg-surface1 px-5">
          <h2 id="jobs-heading" className={`mb-0 text-[13px]! ${kicker}`}>
            Two jobs, one live camera network
          </h2>
        </div>
        <div className="grid grid-cols-1 divide-y divide-border bg-surface0 md:grid-cols-2 md:divide-x md:divide-y-0">
          {jobs.map((j) => (
            <div key={j.key} className="min-w-0">
              <p className={`mb-0 border-b border-border px-5 py-3 ${kicker}`}>
                {j.key}
              </p>
              <div className="px-5 py-6">
                <h3
                  className={`mb-3 text-[clamp(22px,2.4vw,30px)] leading-[1.05] ${caps}`}
                >
                  {j.title}
                </h3>
                <p className="mb-0 max-w-[52ch] text-subtext1">{j.text}</p>
              </div>
            </div>
          ))}
        </div>
      </section>

      <section aria-labelledby="capabilities-heading" className="mt-10">
        <h2 id="capabilities-heading" className={`mb-4 text-h2 ${caps}`}>
          What the network does
        </h2>
        <ol className="m-0 list-none border-y border-border p-0">
          {capabilities.map((c, i) => (
            <li
              key={c.name}
              className="grid grid-cols-[56px_minmax(0,1fr)] border-b border-border last:border-b-0 md:grid-cols-[56px_minmax(0,2fr)_minmax(0,3fr)]"
            >
              <span className="row-span-2 flex items-center justify-center border-r border-border font-mono text-sm font-semibold text-accent-ink md:row-span-1">
                {String(i + 1).padStart(2, '0')}
              </span>
              <span
                className={`px-4 pt-4 text-lg leading-tight md:py-4 ${caps}`}
              >
                {c.name}
              </span>
              <span className="px-4 pt-1 pb-4 text-sm text-subtext1 md:py-4 md:text-body">
                {c.text}
              </span>
            </li>
          ))}
        </ol>
      </section>

      <nav
        aria-label="Where to go next"
        className="mt-10 grid grid-cols-1 border border-border sm:grid-cols-3 sm:divide-x sm:divide-border max-sm:divide-y max-sm:divide-border"
      >
        {routes.map((r) => (
          <Link
            key={r.to}
            to={r.to}
            className="group flex items-center justify-between gap-4 bg-surface0 px-5 py-4 transition-colors hover:bg-surface1 hover:shadow-[inset_3px_0_0_var(--color-accent)]"
          >
            <span className="min-w-0">
              <span className={`block ${kicker}`}>{r.key}</span>
              <span className="mt-2 block font-semibold text-text group-hover:text-accent-ink">
                {r.label}
              </span>
            </span>
            <ArrowRight
              size={18}
              aria-hidden="true"
              className="shrink-0 text-accent-ink transition-transform group-hover:translate-x-0.5"
            />
          </Link>
        ))}
      </nav>

      <div className="mt-10 border-t border-border">
        <Story title="Why we built it">
          <p>
            Some of the most useful information about a place is what it looks
            like right now. An angler wants to see the water at the marina
            before driving down. A family wants to check the beach before
            packing the car. Someone far from home wants a window onto the town
            they grew up in. A live camera answers that directly.
          </p>
          <p>
            The same is true at work. A project manager wants to see every site
            before the morning call, and an owner wants to know the boats are
            where they were left. So the cameras that power the public network
            also run Overwatch: a company&rsquo;s own cameras on one private
            wall, with a photo archive and the weather recorded beside it.
          </p>
        </Story>

        <Story title="Where we are">
          <p>
            We started in Louisiana, on the Gulf, with cameras at Venice Marina,
            one of the busiest sport-fishing marinas in the country. From there
            we are growing state by state, working directly with the marinas,
            hotels, restaurants and attractions that host each camera.
          </p>
        </Story>

        <Story title="How the cameras get here">
          <p>
            Every public feed is hosted by a real business or property owner who
            wants to share their view. Hosting is free: NationCam supplies the
            camera, the host provides power, an internet connection and a spot
            to mount it. We handle the streaming, the page and the audience, and
            the host gets a public page of their own to share and embed.
          </p>
          <p>
            Questions, press or partnerships? Reach us through the{' '}
            <Link
              to="/contact"
              className="text-accent-ink underline-offset-2 hover:underline"
            >
              contact page
            </Link>
            .
          </p>
        </Story>
      </div>

      <section className="mt-10 flex flex-col gap-6 border border-border bg-surface1 p-6 shadow-[inset_3px_0_0_var(--color-accent)] sm:p-8 lg:flex-row lg:items-center lg:justify-between">
        <div>
          <h2 className={`mb-2 text-h2 ${caps}`}>
            Have a place worth watching?
          </h2>
          <p className="mb-0 max-w-[60ch] text-subtext1">
            Put it on the public network for free, or keep it private to your
            team.
          </p>
        </div>
        <div className="flex flex-wrap gap-3">
          <Link
            to="/free-camera"
            className={buttonClasses({
              variant: 'primary',
              size: 'lg',
              className: `max-sm:w-full ${sharp}`,
            })}
          >
            Apply for a free camera
          </Link>
          <Link
            to="/pricing"
            className={buttonClasses({
              variant: 'secondary',
              size: 'lg',
              className: `max-sm:w-full ${sharp}`,
            })}
          >
            See private plans
          </Link>
        </div>
      </section>
    </div>
  )
}
