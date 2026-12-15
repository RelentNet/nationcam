import { Link, createFileRoute } from '@tanstack/react-router'
import { useEffect, useRef, useState } from 'react'
import { Check, Copy, X } from 'lucide-react'
import type { ReactNode } from 'react'
import type { Field, OpenApiSpec, Operation } from '@/lib/openapi'
import { API_BASE } from '@/lib/api'
import { v1Error } from '@/lib/v1/http'
import { pageData } from '@/lib/v1/pageData'
import { curlFor, readSpec } from '@/lib/openapi'
import { SITE_URL, seo } from '@/lib/seo'
import PageHead, { caps, kicker, pageShell } from '@/components/PageHead'

/* ════════════════════════════════════════════════
   The developers page (DAN-584). The reference half
   is drawn from the API's own OpenAPI document, read
   when the page is rendered, so it cannot describe an
   operation the server does not have. Only the prose
   about conventions is written here; it restates
   docs/api-v1-conventions.md.
   ════════════════════════════════════════════════ */

export const Route = createFileRoute('/developers')({
  head: () =>
    seo({
      title: 'Developers | NationCam API',
      description:
        'The NationCam API: cameras, locations, archive, members and webhooks over HTTPS, with an OpenAPI document and an AI connector.',
      path: '/developers',
    }),
  loader: async () => {
    // The spec is this page's primary data: a failed read answers 429/503.
    const spec = await pageData(
      fetch(`${API_BASE}/v1/openapi.json`, {
        headers: { Accept: 'application/json' },
      }).then(async (res) => {
        if (!res.ok) throw await v1Error(res)
        return (await res.json()) as OpenApiSpec
      }),
    )
    return readSpec(spec)
  },
  component: DevelopersPage,
})

const BASE = `${SITE_URL}/api/v1`

const ERROR_CODES: Array<[string, string, string]> = [
  [
    '400',
    'bad_request',
    'The request could not be read, such as a bad cursor.',
  ],
  ['401', 'unauthorized', 'No valid credential.'],
  ['403', 'forbidden', 'A valid credential without the scope or the role.'],
  ['404', 'not_found', 'No such thing, or not one this credential can see.'],
  ['409', 'conflict', 'The change does not fit the current state.'],
  ['410', 'gone', 'It existed and has expired.'],
  ['415', 'unsupported_media_type', 'A body that is not JSON.'],
  ['422', 'validation_failed', 'A field is wrong; `fields` says which.'],
  ['429', 'rate_limited', 'Over the limit for the minute.'],
  ['500', 'internal', 'Our fault. Quote the request id.'],
  ['502', 'upstream_failed', 'The streaming server did not do what was asked.'],
  ['503', 'unavailable', 'A part this operation needs is not running.'],
]

function slug(s: string): string {
  return s.toLowerCase().replace(/[^a-z0-9]+/g, '-')
}

function Code({ children }: { children: ReactNode }) {
  return (
    <code className="rounded-[2px] bg-surface1 px-1.5 py-0.5 font-mono text-[0.85em] text-text">
      {children}
    </code>
  )
}

type CopyState = 'idle' | 'copied' | 'failed'

/** A code block with a copy button (visible on every device, not on hover). */
function Pre({ children }: { children: string }) {
  const [copied, setCopied] = useState<CopyState>('idle')
  return (
    <div className="relative my-4">
      <pre className="m-0 overflow-x-auto rounded-none border border-border bg-crust shadow-[inset_3px_0_0_var(--color-accent)] p-4 pr-14 font-mono text-[13px] leading-relaxed text-subtext1">
        <code>{children}</code>
      </pre>
      <button
        type="button"
        aria-label={
          copied === 'copied'
            ? 'Copied'
            : copied === 'failed'
              ? 'Copy failed: select the text to copy it'
              : 'Copy to clipboard'
        }
        onClick={() => {
          // No clipboard (plain http, an old browser) or a refusal: say so on
          // the button instead of throwing; the text can still be selected.
          const done = (state: CopyState) => {
            setCopied(state)
            setTimeout(() => setCopied('idle'), 1500)
          }
          // The types say `clipboard` is always there; outside a secure
          // context the property does not exist at all.
          if (!('clipboard' in navigator)) {
            done('failed')
            return
          }
          try {
            navigator.clipboard.writeText(children).then(
              () => done('copied'),
              () => done('failed'),
            )
          } catch {
            done('failed')
          }
        }}
        className="absolute top-2 right-2 inline-flex h-8 w-8 items-center justify-center rounded-[2px] border border-border bg-surface0 text-subtext1 transition-colors hover:border-accent hover:text-accent-ink"
      >
        {copied === 'copied' ? (
          <Check size={16} />
        ) : copied === 'failed' ? (
          <X size={16} />
        ) : (
          <Copy size={16} />
        )}
      </button>
    </div>
  )
}

/** Prose with `code` spans, as the API's own descriptions are written. */
function Prose({ text }: { text: string }) {
  if (!text) return null
  return (
    <>
      {text
        .split('`')
        .map((part, i) =>
          i % 2 === 1 ? (
            <Code key={i}>{part}</Code>
          ) : (
            <span key={i}>{part}</span>
          ),
        )}
    </>
  )
}

function Section({
  id,
  title,
  children,
}: {
  id: string
  title: string
  children: ReactNode
}) {
  return (
    <section
      id={id}
      className="scroll-mt-24 border-t border-border pt-8 pb-12 first:border-t-0 first:pt-0"
    >
      <h2 className={`mb-5 text-h2 ${caps}`}>{title}</h2>
      <div className="max-w-[72ch] [&_a]:text-accent-ink [&_a]:underline-offset-2 [&_a:hover]:underline [&_li]:mb-1.5 [&_li]:text-subtext1 [&_p]:text-subtext1 [&_ul]:list-disc [&_ul]:pl-6">
        {children}
      </div>
    </section>
  )
}

/* Each method its own tint, drawn as a filled 2px plate. The colours are
   set per theme (the site's theme is the `html.dark` class) and every pair
   holds at least 6:1 against its own fill. */
const METHOD_TONE: Record<string, string> = {
  GET: 'border-[#55708f] bg-[#e6eef7] text-[#2d4a6b] [html.dark_&]:border-[#55708f] [html.dark_&]:bg-[#141c27] [html.dark_&]:text-[#9fb8d6]',
  POST: 'border-[#c8420e] bg-[#fdeee6] text-[#9a3412] [html.dark_&]:border-[#c8420e] [html.dark_&]:bg-[#1f130d] [html.dark_&]:text-[#ff7a33]',
  PUT: 'border-[#a8730a] bg-[#fbf1dc] text-[#7a4f00] [html.dark_&]:border-[#a8730a] [html.dark_&]:bg-[#1e1a10] [html.dark_&]:text-[#f2c14e]',
  PATCH:
    'border-[#a8730a] bg-[#fbf1dc] text-[#7a4f00] [html.dark_&]:border-[#a8730a] [html.dark_&]:bg-[#1e1a10] [html.dark_&]:text-[#f2c14e]',
  DELETE:
    'border-[#b42318] bg-[#fbe9e9] text-[#a11d1d] [html.dark_&]:border-[#b42318] [html.dark_&]:bg-[#22100f] [html.dark_&]:text-[#ff6b66]',
}

function Method({ method }: { method: string }) {
  return (
    <span
      className={`inline-block w-[4.25rem] shrink-0 rounded-[2px] border px-1.5 py-1 text-center font-mono text-[11px] leading-none font-bold tracking-[0.08em] ${
        METHOD_TONE[method] ?? METHOD_TONE.GET
      }`}
    >
      {method}
    </span>
  )
}

/** The id of the section the reader is in: the last one whose top has
 *  passed the line under the sticky header. Drives the sidebar's mark. */
function useActiveSection(ids: Array<string>): string | null {
  const [active, setActive] = useState<string | null>(null)
  const key = ids.join(' ')
  useEffect(() => {
    let frame = 0
    const update = () => {
      cancelAnimationFrame(frame)
      frame = requestAnimationFrame(() => {
        let current: string | null = null
        for (const id of ids) {
          const el = document.getElementById(id)
          if (el && el.getBoundingClientRect().top <= 120) current = id
        }
        setActive(current)
      })
    }
    update()
    window.addEventListener('scroll', update, { passive: true })
    window.addEventListener('resize', update)
    return () => {
      cancelAnimationFrame(frame)
      window.removeEventListener('scroll', update)
      window.removeEventListener('resize', update)
    }
  }, [key])
  return active
}

/** A sidebar link; the section in view gets the orange edge and full ink. */
function NavLink({
  href,
  active,
  children,
}: {
  href: string
  active: boolean
  children: ReactNode
}) {
  return (
    <a
      href={href}
      aria-current={active ? 'location' : undefined}
      className={`block py-1 pl-3 transition-[color,box-shadow] duration-150 hover:text-accent-ink hover:shadow-[inset_3px_0_0_var(--color-accent)] ${
        active
          ? 'font-semibold text-text shadow-[inset_3px_0_0_var(--color-accent)]'
          : 'text-subtext1'
      }`}
    >
      {children}
    </a>
  )
}

function FieldTable({
  caption,
  fields,
  showIn = false,
}: {
  caption: string
  fields: Array<Field & { in?: string }>
  showIn?: boolean
}) {
  if (fields.length === 0) return null
  return (
    <div className="mt-5">
      <p
        className={`mb-0 border border-b-0 border-border bg-surface1 px-3 py-2.5 ${kicker}`}
      >
        {caption}
      </p>
      <div className="overflow-x-auto border border-border">
        <table className="w-full min-w-[520px] border-collapse text-left text-sm">
          <tbody>
            {fields.map((f) => (
              <tr
                key={f.name}
                className="border-b border-border align-top last:border-b-0"
              >
                <td className="w-[34%] px-3 py-2 font-mono text-[13px] text-text">
                  {f.name}
                  {f.required && (
                    <span className="ml-1.5 text-[10px] tracking-wide text-accent-ink uppercase">
                      required
                    </span>
                  )}
                </td>
                <td className="w-[24%] px-3 py-2 font-mono text-[12px] break-words text-subtext1">
                  {f.type}
                  {showIn && f.in ? ` · ${f.in}` : ''}
                </td>
                <td className="px-3 py-2 text-subtext1">
                  <Prose text={f.description} />
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </div>
  )
}

function OperationCard({ op }: { op: Operation }) {
  return (
    <article
      id={op.id}
      className="mt-4 scroll-mt-24 border border-border bg-surface0 p-5 sm:p-6"
    >
      <h3 className="m-0 text-lg">{op.summary}</h3>
      <p className="mt-3 mb-0 flex flex-wrap items-center gap-x-3 gap-y-2">
        <Method method={op.method} />
        <span className="font-mono text-[13px] break-all text-text">
          /api/v1{op.path}
        </span>
      </p>
      <p className="mt-3 mb-0 flex flex-wrap gap-2 font-mono text-[11px]">
        {op.sessionOnly ? null : op.scopes.length === 0 ? (
          <span className="rounded-[2px] border border-border px-1.5 py-0.5 text-subtext1">
            any credential
          </span>
        ) : (
          op.scopes.map((s) => (
            <span
              key={s}
              className="rounded-[2px] border border-border px-1.5 py-0.5 text-subtext1"
            >
              {s}
            </span>
          ))
        )}
        {op.sessionOnly && (
          <span className="rounded-[2px] border border-accent/40 px-1.5 py-0.5 text-accent-ink">
            {op.scopes.includes('admin')
              ? 'NationCam staff, signed in; not for tokens'
              : 'signed in only, not for tokens'}
          </span>
        )}
        {op.tool && (
          <span className="rounded-[2px] border border-border px-1.5 py-0.5 text-subtext1">
            tool: {op.tool}
          </span>
        )}
      </p>
      {op.description && (
        <p className="mt-4 mb-0 max-w-[72ch] text-subtext1">
          <Prose text={op.description} />
        </p>
      )}
      <FieldTable caption="Parameters" fields={op.params} showIn />
      <FieldTable caption="Request body" fields={op.body} />
      <FieldTable caption={`Response · ${op.status}`} fields={op.response} />
      {op.response.length === 0 && (
        <p className="mt-5 mb-0 text-sm text-subtext1">
          {op.returns === 'json'
            ? `Answers ${op.status} with no body.`
            : `Answers ${op.status} with the file itself (${op.returns}).`}
        </p>
      )}
      {!op.sessionOnly && <Pre>{curlFor(op, SITE_URL)}</Pre>}
    </article>
  )
}

function DevelopersPage() {
  const api = Route.useLoaderData()
  const nav: Array<[string, string]> = [
    ['start', 'Getting started'],
    ['auth', 'Tokens and scopes'],
    ['errors', 'Errors'],
    ['paging', 'Lists'],
    ['limits', 'Rate limits'],
    ['webhooks', 'Webhooks'],
    ['connector', 'AI connector'],
  ]
  const active = useActiveSection([
    ...nav.map(([id]) => id),
    ...api.groups.map((g) => `ref-${slug(g.tag)}`),
  ])
  // Keep the marked link in sight inside the sidebar's own scroll box; set
  // its scrollTop rather than scrollIntoView, which could move the page.
  const navRef = useRef<HTMLElement>(null)
  useEffect(() => {
    const sidebar = navRef.current
    const link = sidebar?.querySelector<HTMLElement>('a[aria-current]')
    if (!sidebar || !link) return
    const box = sidebar.getBoundingClientRect()
    const at = link.getBoundingClientRect()
    if (at.top < box.top) sidebar.scrollTop += at.top - box.top - 8
    else if (at.bottom > box.bottom)
      sidebar.scrollTop += at.bottom - box.bottom + 8
  }, [active])

  return (
    <div className={pageShell}>
      <PageHead
        meta={`API v${api.version} · OpenAPI 3.1`}
        title="NationCam for developers"
        lede={`Everything the NationCam interface does, it does through this API. ${api.operationCount} operations, described below from the same document the server runs on.`}
      >
        <p className="mt-5 mb-0 flex flex-wrap gap-x-5 gap-y-2 text-sm font-semibold">
          <a
            href="/api/v1/openapi.json"
            className="text-accent-ink underline-offset-4 hover:underline"
          >
            openapi.json
          </a>
          <a
            href="#start"
            className="text-accent-ink underline-offset-4 hover:underline"
          >
            Getting started
          </a>
          <a
            href="#connector"
            className="text-accent-ink underline-offset-4 hover:underline"
          >
            AI connector
          </a>
        </p>
      </PageHead>

      <div className="mt-10 grid grid-cols-1 gap-x-16 lg:grid-cols-[232px_minmax(0,1fr)]">
        <nav
          ref={navRef}
          aria-label="On this page"
          className="mb-10 hidden self-start border-r border-border pr-6 text-sm lg:sticky lg:top-24 lg:block lg:max-h-[calc(100vh-7rem)] lg:overflow-y-auto"
        >
          <p className={`mb-0 border-b border-border pb-2.5 ${kicker}`}>
            Guide
          </p>
          <ul className="m-0 mb-6 list-none p-0 pt-2">
            {nav.map(([id, label]) => (
              <li key={id} className="mb-1">
                <NavLink href={`#${id}`} active={active === id}>
                  {label}
                </NavLink>
              </li>
            ))}
          </ul>
          <p className={`mb-0 border-b border-border pb-2.5 ${kicker}`}>
            Reference
          </p>
          <ul className="m-0 list-none p-0 pt-2">
            {api.groups.map((g) => (
              <li key={g.tag} className="mb-1">
                <NavLink
                  href={`#ref-${slug(g.tag)}`}
                  active={active === `ref-${slug(g.tag)}`}
                >
                  <span className="flex items-baseline justify-between gap-2 pr-1">
                    {g.tag}
                    <span className="num font-mono text-xs font-normal text-subtext1">
                      {g.operations.length}
                    </span>
                  </span>
                </NavLink>
              </li>
            ))}
          </ul>
        </nav>

        <div className="min-w-0">
          <Section id="start" title="Getting started">
            <p>
              The API lives at <Code>{BASE}</Code>. Bodies are JSON, times are
              ISO 8601 in UTC, and every response carries an{' '}
              <Code>X-Request-Id</Code> to quote if something goes wrong.
            </p>
            <p>
              An account admin creates a token under{' '}
              <Link to="/dashboard">Dashboard</Link>, in the account&rsquo;s API
              access panel. API access is part of selected plans;{' '}
              <Link to="/contact">ask us</Link> if the panel says it is not on
              for your account. Then check the token works:
            </p>
            <Pre>{`curl "${BASE}/credential" \\\n  -H "Authorization: Bearer $NATIONCAM_TOKEN"`}</Pre>
            <p>
              The machine-readable description is OpenAPI 3.1 at{' '}
              <a href="/api/v1/openapi.json">/api/v1/openapi.json</a> (also{' '}
              <a href="/api/v1/openapi.yaml">.yaml</a>). It needs no credential,
              and client generators can read it directly.
            </p>
            <p>
              Some operations are marked as signed in only. The NationCam
              interface uses them with a person&rsquo;s session: making and
              revoking tokens, accepting an invitation, and everything in the
              Staff and Content groups, which only NationCam staff may call. No
              token can call them. The Catalogue group is what nationcam.com
              shows everyone; any token may read it.
            </p>
            <p>
              Older JSON addresses under <Code>/api</Code> without{' '}
              <Code>/v1</Code> are deprecated and answer with a{' '}
              <Code>Deprecation</Code> header; use the operations below. Stream,
              still and embed addresses are not affected.
            </p>
          </Section>

          <Section id="auth" title="Tokens and scopes">
            <p>
              Send the token as <Code>Authorization: Bearer …</Code> on every
              request. A token belongs to one account and never reaches another
              account&rsquo;s data. It is a server-side secret: do not put one
              in a browser, an app a customer installs, or a URL. It is shown
              once when created; revoke it in the same panel.
            </p>
            <p>
              A token holds scopes, chosen when it is made. An operation that
              needs a scope the token lacks answers 403.
            </p>
            <div className="my-5 overflow-x-auto border border-border">
              <table className="w-full min-w-[480px] border-collapse text-left text-sm">
                <tbody>
                  {api.scopes.map((s) => (
                    <tr
                      key={s.scope}
                      className="border-b border-border align-top last:border-b-0"
                    >
                      <td className="w-[32%] px-3 py-2 font-mono text-[13px] text-text">
                        {s.scope}
                      </td>
                      <td className="px-3 py-2 text-subtext1">
                        {s.scope === 'admin'
                          ? 'NationCam staff, signed in. No token can hold it.'
                          : s.operations.map((id, i) => (
                              <span key={id}>
                                {i > 0 && ', '}
                                <a href={`#${id}`}>{id}</a>
                              </span>
                            ))}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </Section>

          <Section id="errors" title="Errors">
            <p>
              Every error has the same shape. <Code>code</Code> is stable and
              meant for programs; <Code>message</Code> is meant for people.{' '}
              <Code>fields</Code> appears only when a field is wrong.
            </p>
            <Pre>{`{
  "error": {
    "code": "validation_failed",
    "message": "the request is not valid",
    "request_id": "req_5f2c9a…",
    "fields": [{ "field": "body.name", "message": "is required" }]
  }
}`}</Pre>
            <div className="my-5 overflow-x-auto border border-border">
              <table className="w-full min-w-[480px] border-collapse text-left text-sm">
                <tbody>
                  {ERROR_CODES.map(([status, code, meaning]) => (
                    <tr
                      key={code}
                      className="border-b border-border last:border-b-0"
                    >
                      <td className="w-16 px-3 py-2 font-mono text-[13px] text-subtext1">
                        {status}
                      </td>
                      <td className="w-[34%] px-3 py-2 font-mono text-[13px] text-text">
                        {code}
                      </td>
                      <td className="px-3 py-2 text-subtext1">
                        <Prose text={meaning} />
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </Section>

          <Section id="paging" title="Lists">
            <p>
              Long lists come a page at a time. Ask with <Code>limit</Code> (50
              unless you say otherwise, 200 at most). If the answer has a{' '}
              <Code>next_cursor</Code>, send it back as <Code>cursor</Code> for
              the next page; when it is absent you have everything.
            </p>
            <Pre>{`{ "data": [ … ], "next_cursor": "MTIz" }`}</Pre>
          </Section>

          <Section id="limits" title="Rate limits">
            <p>
              Each token has a number of requests it may make per minute. Every
              response says where you stand:
            </p>
            <ul>
              <li>
                <Code>RateLimit-Limit</Code>: requests allowed per minute
              </li>
              <li>
                <Code>RateLimit-Remaining</Code>: how many are left in this
                minute
              </li>
              <li>
                <Code>RateLimit-Reset</Code>: seconds until the count starts
                over
              </li>
            </ul>
            <p>
              Past the limit the answer is 429 with <Code>Retry-After</Code>.
              Wait that many seconds and carry on.
            </p>
          </Section>

          <Section id="webhooks" title="Webhooks">
            <p>
              Instead of asking repeatedly, give us an https address and we will
              POST to it when something changes in the account. Add one with{' '}
              <a href="#create-account-webhook">create-account-webhook</a>; the
              answer carries a signing secret, shown once.
            </p>
            <Pre>{`POST /your/endpoint
NationCam-Event: camera.paused
NationCam-Delivery: 1842
NationCam-Signature: t=1796400000,v1=5d41402abc4b2a76…

{
  "id": "evt_9f8e7d6c5b4a39281706f5e4",
  "type": "camera.paused",
  "created_at": "2026-12-04T15:04:05Z",
  "account_id": 12,
  "data": { … }
}`}</Pre>
            <p>
              To check a delivery is ours, compute HMAC-SHA256 of{' '}
              <Code>{'<t>.<raw body>'}</Code> with your secret and compare it
              with <Code>v1</Code>. Refuse a <Code>t</Code> more than a few
              minutes old.
            </p>
            <p>
              Answer 2xx within 10 seconds. Anything else is tried again after 1
              minute, 5 minutes, 30 minutes, 2 hours and 6 hours, then given up
              on. The same event can arrive twice; use <Code>id</Code> to ignore
              repeats.{' '}
              <a href="#list-webhook-deliveries">list-webhook-deliveries</a>{' '}
              shows what your endpoint answered, and{' '}
              <a href="#test-account-webhook">test-account-webhook</a> sends a{' '}
              <Code>webhook.test</Code> event on demand.
            </p>
            <div className="my-5 overflow-x-auto border border-border">
              <table className="w-full min-w-[480px] border-collapse text-left text-sm">
                <tbody>
                  {api.events.map((e) => (
                    <tr
                      key={e.type}
                      className="border-b border-border last:border-b-0"
                    >
                      <td className="w-[34%] px-3 py-2 font-mono text-[13px] text-text">
                        {e.type}
                      </td>
                      <td className="px-3 py-2 text-subtext1">
                        {e.description}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </Section>

          <Section id="connector" title="AI connector">
            <p>
              The same operations are offered to AI assistants as Model Context
              Protocol tools at <Code>{BASE}/mcp</Code>: {api.toolCount} tools,
              one per operation that answers in JSON. Each operation below shows
              its tool name. A tool can do exactly what the token can, no more:
              the assistant only sees the tools the token&rsquo;s scopes allow.
            </p>
            <p>To add it to Claude Code:</p>
            <Pre>{`claude mcp add --transport http nationcam ${BASE}/mcp \\\n  --header "Authorization: Bearer $NATIONCAM_TOKEN"`}</Pre>
            <p>
              Any client that speaks streamable HTTP and can send a header works
              the same way. Give an assistant a token with only the scopes it
              needs; a read-only token is a good place to start.
            </p>
          </Section>

          {api.groups.map((g) => (
            <section
              key={g.tag}
              id={`ref-${slug(g.tag)}`}
              className="scroll-mt-24 border-t border-border pt-8 pb-12"
            >
              <h2 className={`mb-2 text-h2 ${caps}`}>{g.tag}</h2>
              {g.description && (
                <p className="mt-0 mb-2 max-w-[72ch] text-subtext1">
                  {g.description}
                </p>
              )}
              {g.operations.map((op) => (
                <OperationCard key={op.id} op={op} />
              ))}
            </section>
          ))}
        </div>
      </div>
    </div>
  )
}
