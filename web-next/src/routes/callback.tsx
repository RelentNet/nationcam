import { createFileRoute } from '@tanstack/react-router'

// The OIDC code exchange reads the URL fragment and sessionStorage, so this
// only ever runs in the browser. The exchange itself runs inside the lazily
// loaded sign-in module (components/auth/AuthSync.tsx), which redirects to
// /dashboard (or /invite) when it completes.
export const Route = createFileRoute('/callback')({
  ssr: false,
  component: CallbackPage,
})

function CallbackPage() {
  return (
    <div className="flex min-h-[60vh] items-center justify-center">
      <p className="text-subtext0">Signing in...</p>
    </div>
  )
}
