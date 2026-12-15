import { Link, createFileRoute, notFound } from '@tanstack/react-router'
import { ChevronLeft, ChevronRight } from 'lucide-react'
import type { Post } from '@/lib/types'
import { POSTS_REACHABLE, fetchPosts } from '@/lib/api'
import { pageData } from '@/lib/v1/pageData'
import { seo } from '@/lib/seo'
import Reveal from '@/components/Reveal'
import PageHead, { caps, kicker, pageShell, sharp } from '@/components/PageHead'
import { buttonClasses } from '@/components/Button'

const NOTES_PER_PAGE = 12

// Optional so `<Link to="/notes">` (no page — page 1) never has to pass a
// search object; validateSearch/loaderDeps normalize the missing case to 1.
type NotesSearch = { page?: number }

/** The three pages a note's scope link can lead to, with their params kept in
 *  step — same discriminated-union shape as PosterTile's LinkTarget. */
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
 *  it should link to, or null for an unscoped post. A camera with no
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

export const Route = createFileRoute('/notes/')({
  validateSearch: (search: Record<string, unknown>): NotesSearch => {
    const page = Number(search.page)
    return Number.isFinite(page) && page > 1 ? { page: Math.floor(page) } : {}
  },
  loaderDeps: ({ search }) => ({ page: search.page ?? 1 }),
  loader: async ({ deps }) => {
    const offset = (deps.page - 1) * NOTES_PER_PAGE
    // A numbered page is read by walking the list from the newest post, so
    // the walk is bounded: a page past the bound does not exist.
    if (offset >= POSTS_REACHABLE) throw notFound()
    const { data, has_more } = await pageData(
      fetchPosts({ limit: NOTES_PER_PAGE, offset }),
    )
    return { posts: data, hasMore: has_more, page: deps.page }
  },
  head: () =>
    seo({
      title: 'Field Notes | NationCam',
      description:
        'Dispatches from the marinas, waterfronts and communities on NationCam — written by the people behind the cameras.',
      path: '/notes',
    }),
  component: NotesIndexPage,
  pendingComponent: NotesSkeleton,
})

function NotesHeader() {
  return (
    <PageHead
      title="Field notes"
      lede="Dispatches from the marinas, waterfronts and communities on NationCam, written by the people behind the cameras."
    />
  )
}

function NoteCard({ post: p }: { post: Post }) {
  const scope = postScopeLink(p)
  return (
    // One link per card: the title's, stretched over the whole card, so the
    // cover is not a second, nameless tab stop. The scope link sits above it.
    <article className="group relative flex flex-col border-r border-b border-border bg-surface0 transition-colors duration-150 hover:bg-surface1 hover:shadow-[inset_0_3px_0_var(--color-accent)]">
      <div className="aspect-video overflow-hidden border-b border-border bg-crust">
        {p.cover_url ? (
          <img
            src={p.cover_url}
            alt=""
            loading="lazy"
            className="h-full w-full object-cover transition-transform duration-300 group-hover:scale-[1.03]"
          />
        ) : (
          <div
            className={`flex h-full w-full items-center justify-center ${kicker}`}
          >
            Field note
          </div>
        )}
      </div>
      <div className="flex flex-1 flex-col p-5">
        {p.published_at && (
          <p className={`mb-3 ${kicker}`}>
            <time dateTime={p.published_at}>{formatDate(p.published_at)}</time>
          </p>
        )}
        <h2 className="mb-2 text-lg leading-snug font-semibold">
          <Link
            to="/notes/$slug"
            params={{ slug: p.slug }}
            className="text-text no-underline transition-colors group-hover:text-accent-ink after:absolute after:inset-0 after:content-[''] focus-visible:outline-none focus-visible:after:outline-2 focus-visible:after:-outline-offset-2 focus-visible:after:outline-accent"
          >
            {p.title}
          </Link>
        </h2>
        {p.excerpt && (
          <p className="mb-4 line-clamp-3 flex-1 text-sm text-subtext1">
            {p.excerpt}
          </p>
        )}
        {scope && (
          <Link
            {...scope.target}
            className="relative z-10 mt-auto self-start text-sm font-medium text-accent-ink underline-offset-4 hover:underline"
          >
            {scope.label} &rarr;
          </Link>
        )}
      </div>
    </article>
  )
}

function NotesEmpty() {
  return (
    <div className="mt-10 border border-border bg-surface0">
      <p className={`mb-0 border-b border-border px-5 py-3 ${kicker}`}>
        Field notes · 0 filed
      </p>
      <h2 className={`mx-5 mt-12 mb-2 text-xl ${caps}`}>No field notes yet</h2>
      <p className="mx-5 mb-12 max-w-[52ch] text-subtext1">
        Dispatches from the cameras show up here as they are written.
      </p>
    </div>
  )
}

function NotesPagination({
  page,
  hasMore,
}: {
  page: number
  hasMore: boolean
}) {
  if (page === 1 && !hasMore) return null
  return (
    <div className="mt-8 flex items-center justify-between border-t border-border pt-6">
      {page > 1 ? (
        <Link
          to="/notes"
          search={{ page: page - 1 }}
          className={buttonClasses({
            variant: 'secondary',
            size: 'sm',
            className: sharp,
          })}
        >
          <ChevronLeft size={15} />
          Newer
        </Link>
      ) : (
        <span />
      )}
      {hasMore && (
        <Link
          to="/notes"
          search={{ page: page + 1 }}
          className={buttonClasses({
            variant: 'secondary',
            size: 'sm',
            className: sharp,
          })}
        >
          Older
          <ChevronRight size={15} />
        </Link>
      )}
    </div>
  )
}

function NotesSkeleton() {
  return (
    <div className={pageShell}>
      <NotesHeader />
      <div className="mt-10 grid grid-cols-1 border-t border-l border-border sm:grid-cols-2 lg:grid-cols-3 xl:grid-cols-4">
        {Array.from({ length: 6 }).map((_, i) => (
          <div
            key={i}
            className="aspect-[4/5] border-r border-b border-border bg-surface0"
            style={{
              opacity: 0,
              animation: `fade-in 400ms var(--spring-ease-out) ${i * 60}ms forwards`,
            }}
          >
            <div
              className="h-full w-full bg-gradient-to-r from-surface0 via-mantle to-surface0 bg-[length:200%_100%]"
              style={{ animation: 'shimmer 1.5s ease-in-out infinite' }}
            />
          </div>
        ))}
      </div>
    </div>
  )
}

function NotesIndexPage() {
  const { posts, hasMore, page } = Route.useLoaderData()

  return (
    <div className={pageShell}>
      <NotesHeader />
      {posts.length === 0 ? (
        <NotesEmpty />
      ) : (
        <>
          <Reveal stagger>
            <div className="mt-10 grid grid-cols-1 border-t border-l border-border sm:grid-cols-2 lg:grid-cols-3 xl:grid-cols-4">
              {posts.map((p) => (
                <NoteCard key={p.post_id} post={p} />
              ))}
            </div>
          </Reveal>
          <NotesPagination page={page} hasMore={hasMore} />
        </>
      )}
    </div>
  )
}
