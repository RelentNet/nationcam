import { Link } from '@tanstack/react-router'
import Logo from '@/components/Logo'

const footerSections = [
  {
    title: 'Explore',
    links: [
      { label: 'All Locations', to: '/locations' },
      { label: 'Field Notes', to: '/notes' },
      { label: 'Events', to: '/events' },
      { label: 'Pricing', to: '/pricing' },
      { label: 'Free Camera', to: '/free-camera' },
    ],
  },
  {
    title: 'Company',
    links: [
      { label: 'About', to: '/about' },
      { label: 'Contact', to: '/contact' },
      { label: 'Developers', to: '/developers' },
      { label: 'Privacy Policy', to: '/privacy' },
      { label: 'Terms of Service', to: '/terms' },
    ],
  },
] as const

const linkClass =
  'inline-flex min-h-6 items-center text-sm text-subtext1 underline-offset-[3px] transition-colors hover:text-accent-ink hover:underline hover:decoration-accent'

export default function Footer() {
  return (
    <footer className="wide border-t border-border bg-mantle">
      <div className="measure pt-10 pb-6">
        <div className="grid grid-cols-2 gap-8 md:grid-cols-[2fr_1fr_1fr]">
          <div className="col-span-2 md:col-span-1">
            <Logo />
            <p className="mt-4 mb-0 max-w-[44ch] text-sm leading-[1.55] text-subtext1">
              Free live cameras from across the United States, and private
              camera walls for job sites, marinas and commercial properties.
            </p>
          </div>

          {footerSections.map((section) => (
            <div
              key={section.title}
              className="border-t border-border pt-4 md:border-t-0 md:border-l md:pt-0 md:pl-8"
            >
              <h2 className="mb-4 font-display text-lg leading-none font-bold tracking-[0.08em] text-text uppercase">
                {section.title}
              </h2>
              <ul className="grid gap-2">
                {section.links.map((link) => (
                  <li key={link.to}>
                    <Link to={link.to} className={linkClass}>
                      {link.label}
                    </Link>
                  </li>
                ))}
              </ul>
            </div>
          ))}
        </div>

        <div className="mt-8 flex flex-wrap justify-between gap-2 border-t border-border pt-4 text-sm leading-[1.4] text-subtext1">
          <span>
            &copy; {new Date().getFullYear()} NationCam. All rights reserved.
          </span>
          {/* Never a sponsor link: the footer is on every page, including
              road-camera pages whose feed terms allow no sponsor offer. */}
          <a href="mailto:support@nationcam.com" className={linkClass}>
            support@nationcam.com
          </a>
        </div>
      </div>
    </footer>
  )
}
