import { useState } from 'react'
import { createFileRoute } from '@tanstack/react-router'
import type { QuoteConfig } from '@/lib/constructionPricing'
import {
  ComparePlans,
  FaqSection,
  FreeCameraLink,
  IncludedSection,
} from '@/components/construction/ConstructionIntro'
import PlanPicker from '@/components/construction/PlanPicker'
import QuoteBuilder from '@/components/construction/QuoteBuilder'
import { defaultConfig } from '@/lib/constructionPricing'
import { seo } from '@/lib/seo'

export const Route = createFileRoute('/construction')({
  head: () =>
    seo({
      title: 'Construction Cameras | NationCam',
      description:
        'Build a quote for job-site cameras: pick a plan, buy or rent a camera or bring your own, choose internet and add-ons, and see a running estimate.',
      path: '/construction',
    }),
  component: ConstructionPage,
})

function ConstructionPage() {
  // One configuration for the whole page: the plan cards and estimator at the
  // top, the builder and the quote form below all edit and read this.
  const [config, setConfig] = useState<QuoteConfig>(defaultConfig)
  const set = (patch: Partial<QuoteConfig>) =>
    setConfig((prev) => ({ ...prev, ...patch }))

  return (
    <div className="wide pb-(--section-y)">
      <PlanPicker config={config} set={set} />
      <IncludedSection />
      <ComparePlans />
      <QuoteBuilder config={config} set={set} />
      <FaqSection />
      <FreeCameraLink />
    </div>
  )
}
