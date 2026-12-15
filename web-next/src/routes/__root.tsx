import {
  HeadContent,
  Scripts,
  createRootRoute,
  useMatches,
  useRouterState,
} from '@tanstack/react-router'
import { TanStackRouterDevtoolsPanel } from '@tanstack/react-router-devtools'
import { TanStackDevtools } from '@tanstack/react-devtools'
import { useEffect, useState } from 'react'

import BannerSlot from '@/components/BannerSlot'
import Navbar from '@/components/Navbar'
import Footer from '@/components/Footer'
import GrainOverlay from '@/components/GrainOverlay'
import ThemeProvider, { themeInitScript } from '@/components/ThemeProvider'
import AuthBridge from '@/components/auth/AuthBridge'
import { isOverwatchHost } from '@/lib/overwatchHost'
import UmamiInit from '@/lib/analytics'
import { afterLoadIdle } from '@/lib/afterLoadIdle'

import appCss from '@/styles.css?url'

export const Route = createRootRoute({
  head: () => ({
    meta: [
      { charSet: 'utf-8' },
      { name: 'viewport', content: 'width=device-width, initial-scale=1' },
      { title: 'NationCam' },
      {
        name: 'description',
        content:
          'Live cameras from across the United States. Explore cities, landmarks, and communities through real-time video feeds.',
      },
      // AdSense site-ownership verification ("Meta tag" method). Harmless on
      // app surfaces, and a <meta> is hoisted, so it never disturbs hydration.
      { name: 'google-adsense-account', content: 'ca-pub-7286243668972753' },
      { name: 'theme-color', content: '#0e1014' },
    ],
    links: [
      { rel: 'icon', href: '/favicon.svg', type: 'image/svg+xml' },
      { rel: 'icon', href: '/favicon.ico', sizes: '16x16 32x32 48x48' },
      { rel: 'apple-touch-icon', href: '/apple-touch-icon.png' },
      { rel: 'manifest', href: '/manifest.webmanifest' },
      { rel: 'preconnect', href: 'https://fonts.googleapis.com' },
      {
        rel: 'preconnect',
        href: 'https://fonts.gstatic.com',
        crossOrigin: 'anonymous',
      },
      {
        rel: 'stylesheet',
        href: 'https://fonts.googleapis.com/css2?family=Space+Grotesk:wght@500;600;700&family=Inter:wght@400;500;600;700&family=JetBrains+Mono:wght@400;500;600&display=swap',
      },
      { rel: 'stylesheet', href: appCss },
    ],
  }),
  shellComponent: RootDocument,
})

/**
 * Google AdSense publisher ID. Public by design (it is in every page's HTML and
 * in /ads.txt), so it is committed rather than injected. Change it here and in
 * `public/ads.txt` together.
 */
export const ADSENSE_CLIENT = 'ca-pub-7286243668972753'

/**
 * Dashboard, admin and the sign-in callback are app surfaces, not content:
 * they render full-width with no ad slots and no AdSense loader. (The
 * construction and free-camera pages are ad-free too, see `isAdFreeSurface`.)
 */
export function isAppSurface(pathname: string): boolean {
  return /^\/(dashboard|admin|callback)(\/|$)/.test(pathname)
}

/**
 * The staff console is a full-height workspace with its own sidebar: the
 * marketing footer under it would be a second page stacked below the tool.
 * Only `/admin`; the owner dashboard keeps the footer.
 */
export function isAdminSurface(pathname: string): boolean {
  return /^\/admin(\/|$)/.test(pathname)
}

/**
 * The construction sales page (DAN-204) and the free-camera application page
 * (DAN-223) are public pages with the normal navbar, footer and analytics,
 * but no ads: a network ad for a competing camera company must not sit beside
 * their forms. They render full-width with no ad slots and no AdSense loader,
 * like an app surface.
 */
export function isAdFreeSurface(pathname: string): boolean {
  return /^\/(construction|free-camera)(\/|$)/.test(pathname)
}

/**
 * The embeddable host widget (DAN-33): a self-contained card meant to sit
 * inside another site's `<iframe>`. It renders through the same root route
 * as everything else (TanStack Start has one shell per app), so `RootDocument`
 * strips the navbar/footer/ad slots/AdSense loader/PostHog/devtools for it
 * instead of standing up a second document shell.
 */
export function isEmbedSurface(pathname: string): boolean {
  return /^\/embed(\/|$)/.test(pathname)
}

/**
 * Loads the AdSense library once, from an effect, on the first public page
 * the visitor reaches. Deliberately NOT a server-rendered `<script async src>`:
 * when the library runs it inserts its own script before the first <script>
 * in the document, and if that happens before React has hydrated <head> it
 * lands ahead of the inline scripts React matches by position (the theme init
 * script, JSON-LD) and mispairs every one of them. Loading after hydration
 * makes that impossible. Site ownership is verified server-side through the
 * `google-adsense-account` meta tag and /ads.txt, so Google does not need the
 * literal snippet in the HTML.
 */
function AdSenseLoader() {
  const pathname = useRouterState({ select: (s) => s.location.pathname })
  useEffect(() => {
    if (
      isAppSurface(pathname) ||
      isEmbedSurface(pathname) ||
      isAdFreeSurface(pathname)
    )
      return
    // The Overwatch address (DAN-585) is the customers' camera wall on its
    // own host: no network ads there, whatever page a link leads to.
    if (isOverwatchHost(window.location.hostname)) return
    // Waits for `load` + an idle moment as well (DAN-239): the library and
    // the ~170 KB it pulls in next otherwise compete with the camera still and
    // the app's own scripts for the first seconds on a phone.
    afterLoadIdle(() => {
      // The visitor may have moved on to an app/ad-free page in the meantime.
      const now = window.location.pathname
      if (isAppSurface(now) || isEmbedSurface(now) || isAdFreeSurface(now))
        return
      if (document.querySelector('script[src*="adsbygoogle.js"]')) return
      const s = document.createElement('script')
      s.async = true
      s.crossOrigin = 'anonymous'
      s.src = `https://pagead2.googlesyndication.com/pagead/js/adsbygoogle.js?client=${ADSENSE_CLIENT}`
      document.head.appendChild(s)
    })
  }, [pathname])
  return null
}

/**
 * The film-grain overlay, mounted only once the page has loaded and gone
 * idle (DAN-239). It is a full-viewport SVG `feTurbulence` filter: rasterising
 * it in the first frame held back first paint by ~2 s on a throttled phone
 * profile. At 3–4% opacity, the texture fading in a moment later is not
 * something a visitor can see.
 */
function DeferredGrain() {
  const [show, setShow] = useState(false)
  useEffect(() => {
    afterLoadIdle(() => setShow(true))
  }, [])
  return show ? <GrainOverlay /> : null
}

/** `?theme=` on an `/embed/*` URL — anything but `light` is dark (the widget's
 *  default). Read from the raw query string, not the child route's parsed
 *  search, so this has no dependency on that route's `validateSearch` shape. */
function embedTheme(searchStr: string): 'dark' | 'light' {
  return new URLSearchParams(searchStr).get('theme') === 'light'
    ? 'light'
    : 'dark'
}

function RootDocument({ children }: { children: React.ReactNode }) {
  const pathname = useRouterState({ select: (s) => s.location.pathname })
  const searchStr = useRouterState({ select: (s) => s.location.searchStr })

  // The embed widget (DAN-33) renders through a bare document: no navbar,
  // footer, ad slots/AdSense, PostHog or devtools, and its theme comes from
  // the `?theme=` query param rather than localStorage — a host's page must
  // render the same for every visitor, not whatever the visitor last picked
  // on nationcam.com. `html.dark` is what the Observatory theme's CSS
  // variables key off (see styles.css), so it's set directly here instead of
  // going through `themeInitScript`/`ThemeProvider`, both of which read
  // localStorage.
  if (isEmbedSurface(pathname)) {
    const theme = embedTheme(searchStr)
    return (
      <html
        lang="en"
        className={theme === 'dark' ? 'dark' : ''}
        suppressHydrationWarning
      >
        <head>
          <HeadContent />
        </head>
        <body>
          {children}
          <Scripts />
        </body>
      </html>
    )
  }

  return (
    // The theme class is rewritten by themeInitScript before first paint, so
    // the server-rendered value is only a default — don't warn about the diff.
    <html lang="en" className="dark" suppressHydrationWarning>
      <head>
        <HeadContent />
        {/* Must run before the body paints, so it lives here rather than in
            <Scripts />, which renders at the end of the body. */}
        <script dangerouslySetInnerHTML={{ __html: themeInitScript }} />
      </head>
      <body>
        <UmamiInit />
        <AdSenseLoader />
        {/* The sign-in client is loaded lazily by AuthBridge, never in this bundle. */}
        <AuthBridge>
          <ThemeProvider>
            <DeferredGrain />
            <Navbar />
            <PageBody>{children}</PageBody>
            {!isAdminSurface(pathname) && <Footer />}
          </ThemeProvider>
        </AuthBridge>
        <TanStackDevtools
          config={{
            position: 'bottom-right',
          }}
          plugins={[
            {
              name: 'Tanstack Router',
              render: <TanStackRouterDevtoolsPanel />,
            },
          ]}
        />
        <Scripts />
      </body>
    </html>
  )
}

type AdScope = {
  videoId?: number
  sublocationId?: number
  stateId?: number
}

/**
 * Derive the banner page scope from the active route's loader data, so a single
 * set of slots in the root layout can target every page type without each page
 * wiring its own: camera pages expose `camera.video_id`, sublocation pages
 * `sublocation.sublocation_id`, state pages `state.state_id`, and everything
 * else (home, contact) falls through to house/global. Deepest match wins.
 */
function adScopeFromMatches(matches: ReturnType<typeof useMatches>): AdScope {
  for (let i = matches.length - 1; i >= 0; i--) {
    const data = matches[i].loaderData as Record<string, unknown> | undefined
    if (!data) continue
    const camera = data.camera as { video_id?: number } | undefined
    if (camera?.video_id) return { videoId: camera.video_id }
    const sub = data.sublocation as { sublocation_id?: number } | undefined
    if (sub?.sublocation_id) return { sublocationId: sub.sublocation_id }
    const state = data.state as { state_id?: number } | undefined
    if (state?.state_id) return { stateId: state.state_id }
  }
  return {}
}

/**
 * Page body with banner ad slots in reserved in-flow gutter columns on wide
 * screens plus one mobile slot below the content. The gutter columns are
 * reserved space, never overlays: they take their own width beside the content,
 * and on wide screens they stick just below the navbar so a sold banner stays on
 * screen while the page scrolls (the same treatment the state and sublocation
 * sidebars already use). Each `BannerSlot` renders nothing until an ad is sold,
 * so empty gutters just stay empty. Dashboard/admin/auth surfaces and the
 * ad-free construction page render full-width with no ad slots. The home page
 * is the Live Wall, which runs edge to edge: it has no gutter columns and
 * keeps the one banner slot below the content at every width.
 */
function PageBody({ children }: { children: React.ReactNode }) {
  const pathname = useRouterState({ select: (s) => s.location.pathname })
  const matches = useMatches()

  if (isAppSurface(pathname) || isAdFreeSurface(pathname)) {
    return <main className="pt-14">{children}</main>
  }

  if (pathname === '/') {
    return (
      <main className="pt-14">
        {children}
        <BannerSlot
          placement="mobile"
          className="mx-auto mb-10 flex justify-center px-4"
        />
      </main>
    )
  }

  const scope = adScopeFromMatches(matches)
  // `self-start` + `h-fit` keep the column shorter than the flex row, which is
  // what lets `sticky` engage; `top-20` clears the 56px navbar with a margin.
  const gutter =
    'hidden h-fit w-40 shrink-0 self-start pt-3 xl:sticky xl:top-20 xl:block'

  return (
    <main className="pt-14">
      <div className="relative mx-auto flex w-full justify-center gap-6 xl:px-6">
        <div className={gutter}>
          <BannerSlot placement="left" {...scope} />
        </div>
        <div className="min-w-0 flex-1">{children}</div>
        <div className={gutter}>
          <BannerSlot placement="right" {...scope} />
        </div>
      </div>
      <BannerSlot
        placement="mobile"
        {...scope}
        className="mx-auto mb-10 flex justify-center px-4 xl:hidden"
      />
    </main>
  )
}
