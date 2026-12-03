import { createFileRoute, redirect } from '@tanstack/react-router'

/**
 * The wall was called the command center until it was renamed Overwatch.
 * Old bookmarks and links keep working.
 */
export const Route = createFileRoute('/dashboard_/command-center')({
  ssr: false,
  beforeLoad: () => {
    throw redirect({ to: '/dashboard/overwatch', replace: true })
  },
})
