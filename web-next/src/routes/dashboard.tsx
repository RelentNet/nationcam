import { createFileRoute, useNavigate } from '@tanstack/react-router'
import { useEffect, useRef, useState } from 'react'
import { CloudOff, RefreshCw } from 'lucide-react'
import type { Me, MyAccount, OwnerSublocation, OwnerVideo } from '@/lib/types'
import type { DashboardView } from '@/lib/dashboardNav'
import { useAuth } from '@/hooks/useAuth'
import { fetchMe, fetchMySublocations, fetchMyVideos } from '@/lib/api'
import {
  accountFromSearch,
  accountName,
  dashboardPhase,
  identityKey,
  leaveTargetFor,
  pickAccount,
  searchForView,
  sortAccounts,
  viewFor,
  viewFromSearch,
} from '@/lib/dashboardNav'
import AccountSection, { LeaveDialog } from '@/components/owner/AccountSection'
import BillingBanner from '@/components/owner/BillingBanner'
import DashboardShell from '@/components/owner/DashboardShell'
import Button from '@/components/Button'
import {
  AuthPending,
  SignInCard,
  WorkspaceLoading,
  WorkspaceNotice,
} from '@/components/owner/Workspace'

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

  // Keyed by who is signed in: another person in this tab starts from
  // nothing (no accounts, cameras or private stills of the last one). The
  // sub is stable through the isLoading flicker, so this never remounts
  // for it.
  return (
    <DashboardContent
      key={identityKey(user)}
      userName={user?.name ?? user?.username ?? null}
    />
  )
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
  // Whether one load has worked: until then nothing is known about the
  // caller's accounts (see dashboardPhase).
  const [loaded, setLoaded] = useState(false)
  const [loadError, setLoadError] = useState<string | null>(null)
  const [openCreate, setOpenCreate] = useState(0)
  // The account the Leave confirm is about, never "whichever is shown".
  const [leaveTarget, setLeaveTarget] = useState<MyAccount | null>(null)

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
      setLoaded(true)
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
  // Back/Forward or the switcher showing another account drops the confirm.
  const leaving = leaveTargetFor(leaveTarget, account)
  // An Add camera form opened by the shortcut belongs to the account and
  // view it was opened in: Back/Forward to another never reopens it.
  const shownAccountId = account?.account_id ?? null
  useEffect(() => {
    setOpenCreate(0)
  }, [shownAccountId, view])
  useEffect(() => {
    if (leaveTarget !== null && leaving === null) setLeaveTarget(null)
  }, [leaveTarget, leaving])

  const go = (next: DashboardView, accountId = account?.account_id) =>
    navigate({
      search: searchForView(
        next,
        // The first account is the bare address.
        accountId === sorted.at(0)?.account_id ? undefined : accountId,
      ),
    })

  const phase = dashboardPhase({ loaded, loadError })
  if (phase === 'loading')
    return <WorkspaceLoading label="Loading your dashboard" />
  if (phase === 'error')
    return (
      <WorkspaceNotice
        icon={<CloudOff size={18} />}
        title="Could not load your dashboard"
        action={
          <Button
            disabled={loading}
            onClick={() => {
              setLoading(true)
              void loadAll()
            }}
          >
            <RefreshCw size={14} className={loading ? 'animate-spin' : ''} />
            Try again
          </Button>
        }
      >
        {loadError}
      </WorkspaceNotice>
    )

  // What the caller can see of the account in view: a restricted viewer
  // sees fewer than the account holds.
  const shownCameras = videos.filter(
    (v) => v.account_id === (account?.account_id ?? null),
  ).length
  const shownSites = locations.filter(
    (l) => l.account_id === (account?.account_id ?? null),
  ).length

  return (
    <DashboardShell
      accounts={sorted}
      account={account}
      counts={{ cameras: shownCameras, sites: shownSites }}
      onAccount={(id) => {
        setOpenCreate(0)
        // A view the next account does not have (Team for a viewer) is not
        // carried over in the address.
        go(viewFor(sorted.find((a) => a.account_id === id) ?? null, view), id)
      }}
      view={view}
      onView={(v) => {
        setOpenCreate(0)
        go(v)
      }}
      onAddCamera={() => {
        go('cameras')
        setOpenCreate((n) => n + 1)
      }}
      onLeave={() => setLeaveTarget(account)}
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
        key={`account-${account?.account_id ?? 'personal'}`}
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

      {leaving !== null && me?.user_id && (
        <LeaveDialog
          key={`leave-${leaving.account_id}`}
          accountId={leaving.account_id}
          accountName={accountName(leaving)}
          userId={me.user_id}
          onLeft={async () => {
            setLeaveTarget(null)
            await navigate({ search: {} })
            await loadAll()
          }}
          onCancel={() => setLeaveTarget(null)}
        />
      )}
    </DashboardShell>
  )
}
