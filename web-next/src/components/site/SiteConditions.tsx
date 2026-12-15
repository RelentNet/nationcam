import { useEffect, useRef, useState } from 'react'
import type { Alert, LightningResult, Weather } from '@/lib/types'
import NowPanel, { AlertsBanner, LightningCard } from '@/components/NowPanel'
import Panel from '@/components/ui/Panel'
import { WorkspaceSection } from '@/components/owner/Workspace'
import {
  fetchSiteAlerts,
  fetchSiteLightning,
  fetchSiteWeather,
} from '@/lib/api'

/* Site conditions (DAN-588): the live panel of one location, by id. Shared
   by the member camera page and the site page (DAN-577 step 4). */

/** The weather is asked for again this often while the tab is visible; the
 *  API keeps a reading for ten minutes. */
const SITE_WEATHER_REFRESH_MS = 10 * 60_000

/**
 * Weather, satellite lightning and NWS alerts at the camera's location, read
 * by location id with the caller's bearer token, so it works for a private
 * location (the public panel reads by slug, which a private location does
 * not have). Renders nothing when there is nothing to show: a location with
 * no coordinates, or one the API refuses (a private location of an account
 * the viewer does not belong to; a public one is answered for anyone who may
 * view a camera there). The caller keys it by `locationId`: the readers
 * below are made once for the id it was mounted with.
 */
export default function SiteConditions({
  locationId,
  name,
  getToken,
  title,
}: {
  locationId: number
  name: string
  getToken: () => Promise<string | null>
  /** Draws the panel as a titled workspace section; the heading goes with
   *  it, so an empty panel leaves no empty section behind. */
  title?: string
}) {
  // Read at call time so a new function identity never re-runs the effect.
  const getTokenRef = useRef(getToken)
  getTokenRef.current = getToken
  const [weather, setWeather] = useState<Weather | null>(null)
  const [lightning, setLightning] = useState<LightningResult>(null)
  const [alerts, setAlerts] = useState<Array<Alert>>([])

  const member = useRef({
    refetchAlerts: async () =>
      fetchSiteAlerts(locationId, await getTokenRef.current()),
    refetchLightning: async () =>
      fetchSiteLightning(locationId, await getTokenRef.current()),
  }).current

  useEffect(() => {
    const run = { cancelled: false }
    const loadWeather = async () => {
      const next = await fetchSiteWeather(
        locationId,
        await getTokenRef.current(),
      )
      // Keep the last reading if a later one fails.
      if (!run.cancelled && next) setWeather(next)
    }
    ;(async () => {
      const token = await getTokenRef.current()
      const [w, l, a] = await Promise.all([
        fetchSiteWeather(locationId, token),
        fetchSiteLightning(locationId, token),
        fetchSiteAlerts(locationId, token),
      ])
      if (run.cancelled) return
      setWeather(w)
      setLightning(l)
      setAlerts(a)
    })().catch(() => undefined)
    const timer = setInterval(() => {
      if (document.visibilityState !== 'hidden')
        loadWeather().catch(() => undefined)
    }, SITE_WEATHER_REFRESH_MS)
    return () => {
      run.cancelled = true
      clearInterval(timer)
    }
  }, [locationId])

  const key = `loc:${locationId}`
  const titled = (node: React.ReactNode) =>
    title ? (
      <WorkspaceSection id={`site-now-${locationId}`} title={title}>
        {node}
      </WorkspaceSection>
    ) : (
      node
    )
  if (weather) {
    return titled(
      <section className="max-w-2xl" data-testid="site-conditions">
        <NowPanel
          weather={weather}
          sublocation={{ name: name || 'this site', slug: key }}
          lightning={lightning}
          alerts={alerts}
          member={member}
        />
      </section>,
    )
  }
  // No weather (its source is down): lightning and alerts still stand alone.
  if (lightning === null && alerts.length === 0) return null
  return titled(
    <section className="max-w-2xl space-y-3" data-testid="site-conditions">
      <AlertsBanner
        slug={key}
        initial={alerts}
        standalone
        refetch={member.refetchAlerts}
      />
      {lightning !== null && (
        <Panel>
          <LightningCard
            slug={key}
            initial={lightning}
            refetch={member.refetchLightning}
          />
        </Panel>
      )}
    </section>,
  )
}
