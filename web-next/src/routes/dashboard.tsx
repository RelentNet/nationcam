import { createFileRoute, useNavigate } from '@tanstack/react-router'
import { useEffect, useRef, useState } from 'react'
import type { Me, MyAccount, OwnerSublocation, OwnerVideo } from '@/lib/types'
import type { DashboardView } from '@/lib/dashboardNav'
import { useAuth } from '@/hooks/useAuth'
import { fetchMe, fetchMySublocations, fetchMyVideos } from '@/lib/api'
import {
  accountFromSearch,
  accountName,
  pickAccount,
  searchForView,
  sortAccounts,
  viewFor,
  viewFromSearch,
} from '@/lib/dashboardNav'
import AccountSection, { LeaveDialog } from '@/components/owner/AccountSection'
import BillingBanner from '@/components/owner/BillingBanner'
import DashboardShell from '@/components/owner/DashboardShell'
import { AuthPending, SignInCard } from '@/components/owner/Workspace'

// Behind sign-in, so no crawler ever sees it and there is nothing to
// server-render — the sign-in client is browser-only anyway.
export const Route = createFileRoute('/dashboard')({
  ssr: false,
  validateSearch: (
    search: Record<string, unknown>,
  ): { view?: DashboardView; account?: number } =>
    searchForView(
      viewFromSearch(search.view),
      accountFromSearch(search.account),
    ),
  component: DashboardPage,
})

/* ════════════════════════════════════════════════
   Auth Gate
   ════════════════════════════════════════════════ */

function DashboardPage() {
  const { isAuthenticated, isLoading, user, login } = useAuth()

  // Track whether the initial auth check has completed. The sign-in client's
  // proxy wraps every method with setIsLoading(true/false), so calling
  // getAccessToken or getIdTokenClaims causes isLoading to flicker.
  // Without this guard, each flicker unmounts DashboardContent (which
  // triggers fetchMe → getToken → getAccessToken → isLoading
  // flicker → unmount → remount → infinite loop).
  const authSettled = useRef(false)
  if (!isLoading) authSettled.current = true

  if (!authSettled.current) return <AuthPending />

  if (!isAuthenticated)
    return (
      <SignInCard
        text="Your cameras, sites and team are behind sign-in."
        onLogin={login}
      />
    )

  return <DashboardContent userName={user?.name ?? user?.username ?? null} />
}

/* ════════════════════════════════════════════════
   Owner Dashboard (DAN-41) — a signed-in user's own
   locations and cameras, one account and one view at
   a time. Admins land here too (Sign In always returns
   to /dashboard) and get a Staff console link.
   ════════════════════════════════════════════════ */

function DashboardContent({ userName }: { userName: string | null }) {
  const { getToken, isAdmin, isAdminLoading } = useAuth()
  const search = Route.useSearch()
  const navigate = useNavigate({ from: '/dashboard' })

  const [me, setMe] = useState<Me | null>(null)
  const [accounts, setAccounts] = useState<Array<MyAccount>>([])
  const [videos, setVideos] = useState<Array<OwnerVideo>>([])
  const [locations, setLocations] = useState<Array<OwnerSublocation>>([])
  const [loading, setLoading] = useState(true)
  const [loadError, setLoadError] = useState<string | null>(null)
  const [openCreate, setOpenCreate] = useState(0)
  const [confirmLeave, setConfirmLeave] = useState(false)

  // One load of everything the caller can see; each view picks out its
  // account's rows by account_id (DAN-382).
  const loadAll = async () => {
    try {
      const token = await getToken()
      // Who the caller is and their accounts first; cameras and locations
      // are then one list per account.
      const meData = await fetchMe(token)
      const accountData = meData.accounts
      const [vids, locs] = await Promise.all([
        fetchMyVideos(token, accountData),
        fetchMySublocations(token, accountData),
      ])
      setMe(meData)
      setAccounts(accountData)
      setVideos(vids)
      setLocations(locs)
      setLoadError(null)
    } catch (err) {
      setLoadError(
        err instanceof Error ? err.message : 'Failed to load your dashboard.',
      )
    } finally {
      setLoading(false)
    }
  }

  // Fetch once on mount — same empty-deps pattern the admin console and
  // SubmissionsInbox use, to avoid an isLoading-flicker refetch loop
  // (see useAuth.ts).
  useEffect(() => {
    loadAll()
  }, [])

  const sorted = sortAccounts(accounts)
  const account = pickAccount(sorted, search.account)
  const view = viewFor(account, viewFromSearch(search.view))

  const go = (next: DashboardView, accountId = account?.account_id) =>
    navigate({
      search: searchForView(
        next,
        // The first account is the bare address.
        accountId === sorted.at(0)?.account_id ? undefined : accountId,
      ),
    })

  return (
    <DashboardShell
      accounts={sorted}
      account={account}
      onAccount={(id) => go(view, id)}
      view={view}
      onView={(v) => {
        setOpenCreate(0)
        go(v)
      }}
      onAddCamera={() => {
        go('cameras')
        setOpenCreate((n) => n + 1)
      }}
      onLeave={() => setConfirmLeave(true)}
      isStaff={!isAdminLoading && isAdmin}
      userName={userName}
    >
      <BillingBanner accounts={accounts} className="mb-6" />

      {loadError && (
        <p
          role="alert"
          className="mb-6 rounded-r-md border-l-2 border-live bg-live-glow px-3 py-2 text-sm font-medium text-text"
        >
          {loadError}
        </p>
      )}

      {/* A brand-new user has no account yet: an empty Personal one (its
          first location creates the real account). Keyed by account so a
          switch starts each panel fresh. */}
      <AccountSection
        key={account?.account_id ?? 'new'}
        account={account}
        view={view}
        onView={(v) => go(v)}
        videos={videos}
        locations={locations}
        maxCameras={
          account?.limits?.max_cameras ?? me?.limits?.max_cameras ?? null
        }
        currentUserId={me?.user_id ?? null}
        loading={loading}
        loadError={loadError}
        onChanged={loadAll}
        openCreate={openCreate}
      />

      {confirmLeave && account !== null && me?.user_id && (
        <LeaveDialog
          accountId={account.account_id}
          accountName={accountName(account)}
          userId={me.user_id}
          onLeft={async () => {
            setConfirmLeave(false)
            await navigate({ search: {} })
            await loadAll()
          }}
          onCancel={() => setConfirmLeave(false)}
        />
      )}
    </DashboardShell>
  )
}
