import { useEffect } from 'react'
import { DEFAULT_ANALYTICS_URL } from '@/lib/adminOps'
import { afterLoadIdle } from '@/lib/afterLoadIdle'

export const DEFAULT_UMAMI_URL = '/_rn'
export const DEFAULT_UMAMI_WEBSITE_ID = 'e9c3c99f-3186-479d-ae90-4540fc06e35b'

declare global {
  interface Window {
    nationCamBeforeSend?: typeof nationCamBeforeSend
    umami?: {
      track: (
        eventOrPayload?: string | Record<string, unknown>,
        data?: Record<string, string | number | boolean>,
      ) => void | Promise<unknown>
    }
  }
}

export interface UmamiConfig {
  url: string
  websiteId: string
}

/** The default dashboard origin also selects Traefik, even when set explicitly. */
export function resolveUmamiConfig(
  env: Record<string, string | undefined>,
): UmamiConfig {
  const rawUrl = env.VITE_ANALYTICS_URL?.trim()
  let url = DEFAULT_UMAMI_URL
  if (rawUrl && /^https:\/\//i.test(rawUrl)) {
    try {
      const { origin } = new URL(rawUrl)
      if (origin !== DEFAULT_ANALYTICS_URL) url = origin
    } catch {
      url = DEFAULT_UMAMI_URL
    }
  }
  const websiteId =
    env.VITE_UMAMI_WEBSITE_ID?.trim() || DEFAULT_UMAMI_WEBSITE_ID
  return { url, websiteId }
}

/** Keep Umami's absolute URL or relative path, without search or fragment. */
function publicUrl(value: unknown): string {
  if (typeof value !== 'string' || !value) return ''
  try {
    const { pathname } = new URL(value, 'https://nationcam.com')
    if (/^\/+admin(?:\/|$)/i.test(decodeURIComponent(pathname))) return ''
    return value.split(/[?#]/, 1)[0]
  } catch {
    return ''
  }
}

/** Umami calls this synchronously for page views and custom events, including SPA navigation. */
export function nationCamBeforeSend(_type: string, payload: unknown) {
  try {
    if (!payload || typeof payload !== 'object' || !('url' in payload))
      return null
    const url = publicUrl(payload.url)
    if (!url) return null
    const referrer = 'referrer' in payload ? publicUrl(payload.referrer) : ''
    return { ...payload, url, referrer }
  } catch {
    // Even a payload with a throwing getter must not interrupt the caller.
    return null
  }
}

export function injectUmami({ url, websiteId }: UmamiConfig) {
  if (document.querySelector('script[data-umami-nationcam]')) return
  const script = document.createElement('script')
  script.defer = true
  script.src = url === DEFAULT_UMAMI_URL ? '/_rn/m.js' : `${url}/script.js`
  script.referrerPolicy = 'no-referrer'
  script.dataset.hostUrl = url
  script.dataset.websiteId = websiteId
  script.dataset.domains = 'nationcam.com,www.nationcam.com'
  script.dataset.excludeSearch = 'true'
  script.dataset.excludeHash = 'true'
  script.dataset.umamiNationcam = '1'
  window.nationCamBeforeSend = nationCamBeforeSend
  script.dataset.beforeSend = 'nationCamBeforeSend'
  document.head.appendChild(script)
}

let injected = false

/**
 * Client-only Umami bootstrap. Runs only in production builds after load+idle so
 * SSR never touches `window` and local dev traffic never pollutes prod.
 */
export default function UmamiInit() {
  useEffect(() => {
    if (injected || !import.meta.env.PROD) return
    injected = true
    afterLoadIdle(() => injectUmami(resolveUmamiConfig(import.meta.env)))
  }, [])
  return null
}

/**
 * Record a named custom event in Umami. Safe no-op during SSR, local dev, or
 * when a script blocker prevents Umami from loading.
 */
export function trackEvent(
  name: string,
  data?: Record<string, string | number | boolean>,
): void {
  if (typeof window === 'undefined') return
  try {
    if (typeof window.umami?.track !== 'function') return
    void Promise.resolve(window.umami.track(name, data)).catch(() => {})
  } catch {
    /* analytics is best-effort */
  }
}

/* ──── Staff analytics report types & helpers ──── */

export interface TrafficDay {
  date: string
  pageviews: number
  sessions: number
}

export interface MetricRow {
  label: string
  count: number
}

export interface TrafficReport {
  active_visitors: number
  pageviews: number
  visitors: number
  visits: number
  bounces: number
  total_time: number
  prev_pageviews: number
  prev_visitors: number
  daily: Array<TrafficDay>
  top_pages: Array<MetricRow>
  top_referrers: Array<MetricRow>
  top_countries: Array<MetricRow>
  top_devices: Array<MetricRow>
  top_events: Array<MetricRow>
}

export interface AdDay {
  date: string
  impressions: number
  clicks: number
}

export interface AdCampaignRow {
  ad_id: number
  name: string
  type: string
  scope: string
  enabled: boolean
  impressions: number
  clicks: number
}

export interface StaffAnalyticsReport {
  days: number
  generated_at: string
  traffic_status: 'ok' | 'unconfigured' | 'error'
  traffic?: TrafficReport | null
  ads: {
    total_impressions: number
    total_clicks: number
    daily: Array<AdDay>
    campaigns: Array<AdCampaignRow>
  }
  business: {
    company_accounts: number
    active_cameras: number
    total_views: number
    unhandled_leads: number
    leads_by_kind: Array<{ kind: string; count: number }>
  }
  top_cameras: Array<{
    video_id: number
    title: string
    location: string
    state_name: string
    views: number
  }>
}

/** CTR as a formatted percentage string ("2.4%", or "0.0%" with zero plays). */
export function formatCtr(impressions: number, clicks: number): string {
  if (impressions <= 0) return '0.0%'
  return `${((clicks / impressions) * 100).toFixed(1)}%`
}

/**
 * The Analytics toolbar's status pill. A report that could not be loaded is
 * "Unavailable", never "Loading" for good; traffic that failed upstream is
 * told apart from traffic that was never set up.
 */
export function trafficPillLabel(
  report: Pick<StaffAnalyticsReport, 'traffic' | 'traffic_status'> | null,
  failed: boolean,
): string {
  if (!report) return failed ? 'Unavailable' : 'Loading'
  if (report.traffic) return `${report.traffic.active_visitors} online now`
  return report.traffic_status === 'error'
    ? 'Traffic unavailable'
    : 'Traffic off'
}

/** Percent change vs previous period, or null when there is no baseline. */
export function percentDelta(current: number, previous: number): number | null {
  if (previous <= 0) return current > 0 ? 100 : null
  return Math.round(((current - previous) / previous) * 100)
}

/** Average visit duration in mm:ss (or "0s" when visits <= 0). */
export function formatVisitDuration(
  totalTimeSec: number,
  visits: number,
): string {
  if (visits <= 0 || totalTimeSec <= 0) return '0s'
  const avg = Math.round(totalTimeSec / visits)
  if (avg < 60) return `${avg}s`
  const mins = Math.floor(avg / 60)
  const secs = avg % 60
  return `${mins}m ${secs}s`
}

/**
 * Ready-to-email plain-English sponsor report for one campaign. `days` null
 * means the numbers are the campaign's lifetime totals, not a window.
 */
export function formatSponsorReport(
  campaign: Pick<AdCampaignRow, 'name' | 'scope' | 'impressions' | 'clicks'>,
  days: number | null,
  generatedAt: string,
): string {
  const dateLabel = generatedAt.slice(0, 10)
  const plays = campaign.impressions.toLocaleString('en-US')
  const clicks = campaign.clicks.toLocaleString('en-US')
  const ctr = formatCtr(campaign.impressions, campaign.clicks)
  return [
    `NationCam Sponsor Report — ${campaign.name}`,
    `Placement: ${campaign.scope}`,
    `Period: ${days === null ? 'Lifetime' : `Last ${days} days`} (as of ${dateLabel} UTC)`,
    `Plays (impressions): ${plays}`,
    `Tracked clicks: ${clicks}`,
    `Click-through rate: ${ctr}`,
  ].join('\n')
}
