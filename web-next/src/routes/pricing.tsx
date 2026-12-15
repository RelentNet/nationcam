import { useEffect, useState } from 'react'
import { createFileRoute } from '@tanstack/react-router'
import type { PlanId, QuoteConfig } from '@/lib/constructionPricing'
import {
  FaqSection,
  Section,
} from '@/components/construction/ConstructionIntro'
import ConstructionHero from '@/components/construction/ConstructionHero'
import Configurator from '@/components/construction/Configurator'
import HowItWorks from '@/components/construction/HowItWorks'
import QuoteForm from '@/components/construction/QuoteForm'
import { defaultConfig, planFromSearch } from '@/lib/constructionPricing'
import { seo } from '@/lib/seo'

export const Route = createFileRoute('/pricing')({
  // `?plan=` from a plan card elsewhere on the site. An unknown value is
  // dropped, never an error.
  validateSearch: (search: Record<string, unknown>): { plan?: PlanId } => {
    const plan = planFromSearch(search.plan)
    return plan ? { plan } : {}
  },
  head: () =>
    seo({
      title: 'Pricing & Plans | NationCam',
      description:
        'Private live cameras for job sites, marinas, yards and commercial properties, on one wall. Pick a plan, rent or buy an Axis kit or bring your own RTSP camera, and see a running estimate before you ask for a quote.',
      path: '/pricing',
    }),
  component: PricingPage,
})

function PricingPage() {
  // One configuration for the whole page: the configurator edits it, and
  // "How it works" and the quote form read it. It
  // starts on the plan the link named, if it named one. The value is checked
  // again here: the router hands a route the address's own keys as well as
  // what `validateSearch` returned, so `?plan=bogus` would arrive as written.
  const plan = planFromSearch(Route.useSearch().plan)
  const [config, setConfig] = useState<QuoteConfig>(() =>
    plan ? { ...defaultConfig, plan } : defaultConfig,
  )
  // Search-only navigation (a plan link while already here, Back/Forward)
  // keeps this component mounted: follow the address's plan, and the default
  // plan when the address names none.
  useEffect(() => {
    const nextPlan = plan ?? defaultConfig.plan
    setConfig((prev) =>
      prev.plan === nextPlan ? prev : { ...prev, plan: nextPlan },
    )
  }, [plan])
  const set = (patch: Partial<QuoteConfig>) =>
    setConfig((prev) => ({ ...prev, ...patch }))

  return (
    // Tighter than the site's 96px rhythm: one flow, not six chapters.
    <div className="wide pb-(--section-y) [--section-y:64px]">
      <ConstructionHero />
      <Configurator config={config} set={set} />
      <Section id="quote" labelledBy="quote-heading">
        <QuoteForm config={config} />
      </Section>
      <Section labelledBy="how-it-works-heading">
        <HowItWorks config={config} />
      </Section>
      <FaqSection />
    </div>
  )
}
