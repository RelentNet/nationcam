import { Link, createFileRoute } from '@tanstack/react-router'
import { ArrowRight, Camera, LayoutGrid, MapPin } from 'lucide-react'
import type { ReactNode } from 'react'
import { seo } from '@/lib/seo'
import { formatUSD, getPlan } from '@/lib/constructionPricing'
import PageHead, { pageShell } from '@/components/PageHead'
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

const pillars = [
  {
    icon: MapPin,
    title: 'Free to watch',
    text: 'Live views of marinas, waterfronts, landmarks and towns. No sign-up, no subscription, around the clock.',
    link: { to: '/locations' as const, label: 'Browse locations' },
  },
  {
    icon: Camera,
    title: 'Hosted by the places themselves',
    text: 'A marina, a hotel or a restaurant gives us power and a spot to mount it. We supply the camera, the stream and the page.',
    link: { to: '/free-camera' as const, label: 'Apply for a free camera' },
  },
  {
    icon: LayoutGrid,
    title: 'Private walls for business',
    text: `Overwatch puts a company's own cameras on one private wall, with time-lapse and site weather, from ${formatUSD(getPlan('essential').monthly)} a camera a month.`,
    link: { to: '/pricing' as const, label: 'See pricing' },
  },
]

function Story({ title, children }: { title: string; children: ReactNode }) {
  return (
    <section className="grid grid-cols-1 gap-x-16 gap-y-3 border-t border-border py-10 lg:grid-cols-[minmax(0,4fr)_minmax(0,7fr)]">
      <h2 className="mb-0 text-h2">{title}</h2>
      <div className="max-w-[65ch] [&_p:last-child]:mb-0">{children}</div>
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

      <ul className="m-0 grid list-none grid-cols-1 gap-4 p-0 py-10 md:grid-cols-3">
        {pillars.map(({ icon: Icon, title, text, link }) => (
          <li
            key={title}
            className="flex flex-col rounded-xl border border-border bg-surface0 p-6"
          >
            <Icon size={24} className="mb-5 text-accent-ink" aria-hidden />
            <h3 className="mb-2 text-lg">{title}</h3>
            <p className="mb-5 flex-1 text-sm text-subtext1">{text}</p>
            <Link
              to={link.to}
              className="inline-flex items-center gap-1.5 text-sm font-semibold text-accent-ink underline-offset-4 hover:underline"
            >
              {link.label}
              <ArrowRight size={16} aria-hidden="true" />
            </Link>
          </li>
        ))}
      </ul>

      <Story title="Why we built it">
        <p>
          Some of the most useful information about a place is what it looks
          like right now. An angler wants to see the water at the marina before
          driving down. A family wants to check the beach before packing the
          car. Someone far from home wants a window onto the town they grew up
          in. A live camera answers that directly.
        </p>
        <p>
          The same is true at work. A project manager wants to see every site
          before the morning call, and an owner wants to know the boats are
          where they were left. So the cameras that power the public network
          also run Overwatch: a company&rsquo;s own cameras on one private wall,
          with a photo archive and the weather recorded beside it.
        </p>
      </Story>

      <Story title="Where we are">
        <p>
          We started in Louisiana, on the Gulf, with cameras at Venice Marina,
          one of the busiest sport-fishing marinas in the country. From there we
          are growing state by state, working directly with the marinas, hotels,
          restaurants and attractions that host each camera.
        </p>
      </Story>

      <Story title="How the cameras get here">
        <p>
          Every public feed is hosted by a real business or property owner who
          wants to share their view. Hosting is free: NationCam supplies the
          camera, the host provides power, an internet connection and a spot to
          mount it. We handle the streaming, the page and the audience, and the
          host gets a public page of their own to share and embed.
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

      <section className="flex flex-col gap-6 rounded-xl border border-border-strong bg-surface1 p-6 shadow-[inset_0_2px_0_var(--color-accent)] sm:p-8 lg:flex-row lg:items-center lg:justify-between">
        <div>
          <h2 className="mb-2 text-h2">Have a place worth watching?</h2>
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
              className: 'max-sm:w-full',
            })}
          >
            Apply for a free camera
          </Link>
          <Link
            to="/pricing"
            className={buttonClasses({
              variant: 'secondary',
              size: 'lg',
              className: 'max-sm:w-full',
            })}
          >
            See private plans
          </Link>
        </div>
      </section>
    </div>
  )
}
