import { Link, createFileRoute } from '@tanstack/react-router'
import { ArrowLeft } from 'lucide-react'
import type { Post } from '@/lib/types'
import { fetchPostBySlug } from '@/lib/api'
import { pageData } from '@/lib/v1/pageData'
import { seo } from '@/lib/seo'
import EditorialText from '@/components/EditorialText'
import { buttonClasses } from '@/components/Button'
import { caps, kicker, pageShell, sharp } from '@/components/PageHead'

/** The three pages a note's scope link can lead to, with their params kept in
 *  step — same discriminated-union shape as PosterTile's LinkTarget. Kept in
 *  step with the identical helper in notes.index.tsx. */
type ScopeTarget =
  | { to: '/locations/$slug'; params: { slug: string } }
  | {
      to: '/locations/$slug/$sublocationSlug'
      params: { slug: string; sublocationSlug: string }
    }
  | {
      to: '/locations/$slug/$sublocationSlug/$cameraSlug'
      params: { slug: string; sublocationSlug: string; cameraSlug: string }
    }

type ScopeLink = { label: string; target: ScopeTarget }

/** Resolves a post's attachment (camera > sublocation > state) into the page
 *  it should link back to, or null for an unscoped post. A camera with no
 *  sublocation has no page of its own (see the sitemap route), so a
 *  camera-scoped post with an empty `sublocation_slug` also links nowhere. */
function postScopeLink(p: Post): ScopeLink | null {
  if (p.video_id && p.video_slug && p.state_slug && p.sublocation_slug) {
    return {
      label: p.video_title || 'this camera',
      target: {
        to: '/locations/$slug/$sublocationSlug/$cameraSlug',
        params: {
          slug: p.state_slug,
          sublocationSlug: p.sublocation_slug,
          cameraSlug: p.video_slug,
        },
      },
    }
  }
  if (p.sublocation_id && p.sublocation_slug && p.state_slug) {
    return {
      label: p.sublocation_name || 'this location',
      target: {
        to: '/locations/$slug/$sublocationSlug',
        params: { slug: p.state_slug, sublocationSlug: p.sublocation_slug },
      },
    }
  }
  if (p.state_id && p.state_slug) {
    return {
      label: p.state_name || 'this state',
      target: { to: '/locations/$slug', params: { slug: p.state_slug } },
    }
  }
  return null
}

function formatDate(iso: string | null): string {
  if (!iso) return ''
  return new Date(iso).toLocaleDateString('en-US', {
    month: 'long',
    day: 'numeric',
    year: 'numeric',
    // UTC on the server and in every browser, so the rendered date never
    // differs between the two and hydration never mismatches.
    timeZone: 'UTC',
  })
}

export const Route = createFileRoute('/notes/$slug')({
  loader: async ({ params }) => {
    const post = await pageData(fetchPostBySlug(params.slug))
    return { post }
  },
  head: ({ loaderData }) => {
    if (!loaderData) return {}
    const { post } = loaderData
    return seo({
      title: `${post.title} | NationCam Field Notes`,
      description: post.excerpt || post.title,
      path: `/notes/${post.slug}`,
      image: post.cover_url || undefined,
    })
  },
  component: NotePage,
  pendingComponent: LoadingSpinner,
  notFoundComponent: NoteNotFound,
})

function LoadingSpinner() {
  return (
    <div className={pageShell}>
      <div
        className="flex flex-col items-center justify-center py-20"
        style={{
          opacity: 0,
          animation: 'scale-fade-in 500ms var(--spring-poppy) forwards',
        }}
      >
        <div
          className="h-8 w-8 border-2 border-accent border-t-transparent"
          style={{ animation: 'spin 800ms linear infinite' }}
        />
        <p className="mt-4 font-mono text-sm text-subtext1" role="status">
          Loading…
        </p>
      </div>
    </div>
  )
}

function NoteNotFound() {
  return (
    <div className={`${pageShell} text-center`}>
      <h1 className={`text-h2 ${caps}`}>Note not found</h1>
      <p>The field note you are looking for does not exist.</p>
      <Link
        to="/notes"
        className={buttonClasses({ variant: 'primary', className: sharp })}
      >
        Back to Field Notes
      </Link>
    </div>
  )
}

function NotePage() {
  const { post } = Route.useLoaderData()
  const scope = postScopeLink(post)

  return (
    <article className={pageShell}>
      <header className="mx-auto max-w-[760px] border-b border-border pb-8">
        <p className="mb-6 flex min-h-10 flex-wrap items-center gap-x-4 gap-y-2 border-y border-border py-2 text-sm">
          <Link
            to="/notes"
            className="inline-flex items-center gap-1.5 font-medium text-subtext1 transition-colors hover:text-accent-ink"
          >
            <ArrowLeft size={16} aria-hidden="true" />
            Field notes
          </Link>
          {post.published_at && (
            <time dateTime={post.published_at} className={`ml-auto ${kicker}`}>
              {formatDate(post.published_at)}
            </time>
          )}
        </p>
        <h1
          className={`mb-4 text-[clamp(32px,4vw,52px)] leading-[1.02] ${caps}`}
        >
          {post.title}
        </h1>
        {post.excerpt && (
          <p className="mb-0 text-lede text-pretty text-subtext1">
            {post.excerpt}
          </p>
        )}
      </header>

      {post.cover_url && (
        <div className="mx-auto mt-8 aspect-video max-w-[1080px] overflow-hidden rounded-[2px] border border-border bg-crust">
          <img
            src={post.cover_url}
            alt=""
            className="h-full w-full object-cover"
          />
        </div>
      )}

      <div className="mx-auto mt-10 max-w-[65ch] [&>p:last-child]:mb-0 [&>ul:last-child]:mb-0">
        {post.body_md.trim() ? (
          <EditorialText text={post.body_md} />
        ) : (
          <p className="mb-0 text-subtext1">This note has no body yet.</p>
        )}
      </div>

      {scope && (
        <div className="mx-auto mt-12 max-w-[65ch] border-t border-border pt-6">
          <Link
            {...scope.target}
            className="inline-flex items-center gap-1.5 font-sans text-sm font-medium text-accent-ink underline-offset-4 hover:underline"
          >
            See {scope.label} on NationCam &rarr;
          </Link>
        </div>
      )}
    </article>
  )
}
