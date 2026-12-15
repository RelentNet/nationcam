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
  'text-sm text-subtext1 underline-offset-[3px] transition-colors hover:text-accent-ink hover:underline hover:decoration-accent'

export default function Footer() {
  return (
    <footer className="wide border-t border-border bg-mantle">
      <div className="measure pt-14 pb-8">
        <div className="grid grid-cols-2 gap-x-8 gap-y-10 md:grid-cols-[2fr_1fr_1fr]">
          <div className="col-span-2 md:col-span-1">
            <Logo />
            <p className="mt-4 mb-0 max-w-[44ch] text-sm leading-[1.55] text-subtext1">
              Free live cameras from across the United States, and private
              camera walls for job sites, marinas and commercial properties.
            </p>
          </div>

          {footerSections.map((section) => (
            <div key={section.title}>
              <h2 className="mb-4 font-sans text-sm leading-none font-semibold tracking-normal text-text">
                {section.title}
              </h2>
              <ul className="grid gap-3">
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

        <div className="mt-12 flex flex-wrap justify-between gap-2 border-t border-border pt-5 text-sm leading-[1.4] text-subtext1">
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
