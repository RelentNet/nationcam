import { createFileRoute, redirect } from '@tanstack/react-router'
import { planFromSearch } from '@/lib/constructionPricing'

/**
 * The commercial page moved to `/pricing` (it now speaks to marinas, yards
 * and commercial properties as well as job sites). Old bookmarks, search
 * results and links land there with a permanent redirect, keeping a valid
 * `?plan=`.
 */
export const Route = createFileRoute('/construction')({
  beforeLoad: ({ search }) => {
    const plan = planFromSearch((search as Record<string, unknown>).plan)
    throw redirect({
      to: '/pricing',
      search: plan ? { plan } : {},
      statusCode: 301,
      replace: true,
    })
  },
})
