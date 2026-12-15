import { Link, createFileRoute } from '@tanstack/react-router'
import { useState } from 'react'
import { ArrowDown, ArrowRight, CheckCircle } from 'lucide-react'
import StartNow from '@/components/billing/StartNow'
import Button, { buttonClasses } from '@/components/Button'
import Field, { Input, Select, Textarea } from '@/components/ui/Field'
import { caps, kicker, sharp } from '@/components/PageHead'
import { seo } from '@/lib/seo'
import { submitContact } from '@/lib/api'

export const Route = createFileRoute('/free-camera')({
  head: () =>
    seo({
      title: 'Free Camera | NationCam',
      description:
        'NationCam installs one of its cameras at a place worth watching, at no charge. In return the live view is public on NationCam. Apply for a camera at your site.',
      path: '/free-camera',
    }),
  component: FreeCameraPage,
})

/** The example in the hero: a live public camera hosted this way. */
const EXAMPLE = {
  id: 6,
  name: 'Venice Marina',
  place: 'Venice, Louisiana',
  state: 'louisiana',
  sublocation: 'venice-marina',
}

/** The offer as a rate strip: the big figure, then what it means. */
const specs = [
  { v: '$0', k: 'Hardware', m: 'NationCam-owned camera' },
  { v: '$0', k: 'Monthly', m: 'No subscription' },
  { v: '24/7', k: 'Stream', m: 'Public live view' },
]

const supplies = [
  'A live camera on NationCam, at no charge.',
  'Your own page with your logo, a description and a link to your business.',
  'Live weather and conditions beside the camera, and a photo archive viewers can scrub through.',
  'An embed to put the camera on your own website.',
  'A share of revenue if your camera becomes popular, on terms agreed with you.',
]

const provides = [
  'A site worth viewing.',
  'Power at the mounting spot.',
  'An internet connection at the site.',
  'A place to mount the camera.',
]

const sequence = [
  {
    title: 'Apply',
    text: 'Tell us about your site below: where it is and what the camera would look at.',
  },
  {
    title: 'Review',
    text: 'We review it. We choose which sites get a camera, and which camera fits.',
  },
  {
    title: 'Install',
    text: 'The camera goes up. Depending on where you are, we install it or you do, with our help.',
  },
  {
    title: 'On air',
    text: 'Your view goes live on NationCam, with its own page, live weather and an embed for your site.',
  },
]

const goodToKnow = [
  'The camera is owned by NationCam and stays NationCam’s property.',
  'The camera may not be new, and we choose the model. We do not guarantee a resolution.',
  'The view is public. Anyone can watch it on NationCam.',
  'We choose which sites get a camera, so applying does not guarantee one.',
]

/** One side of the supply matrix: a rule bar, then numbered ruled rows. */
function SupplyColumn({
  id,
  title,
  prefix,
  items,
  ours,
}: {
  id: string
  title: string
  prefix: string
  items: Array<string>
  ours?: boolean
}) {
  return (
    <div aria-labelledby={id} role="group" className="min-w-0">
      <div className="flex h-11 items-center justify-between gap-4 border-b border-border px-5">
        <h2 id={id} className={`mb-0 ${kicker} text-text`}>
          {title}
        </h2>
        <span className={`${kicker} ${ours ? 'text-accent-ink' : ''}`}>
          {String(items.length).padStart(2, '0')} items
        </span>
      </div>
      <ul className="m-0 list-none divide-y divide-border p-0">
        {items.map((item, n) => (
          <li
            key={item}
            className="grid min-h-13 grid-cols-[52px_minmax(0,1fr)]"
          >
            <span
              className={`flex items-center justify-center border-r border-border font-mono text-[11px] font-semibold ${
                ours ? 'text-accent-ink' : 'text-subtext1'
              }`}
            >
              {prefix}
              {n + 1}
            </span>
            <span className="flex items-center px-5 py-3 text-[15px] leading-snug text-text">
              {item}
            </span>
          </li>
        ))}
      </ul>
    </div>
  )
}

function FreeCameraPage() {
  const [still, setStill] = useState(true)
  return (
    <div className="wide pb-(--section-y)">
      {/* Hero: the offer and the action, beside a live camera hosted this way. */}
      <section aria-labelledby="fc-h1" className="measure pt-10 sm:pt-14">
        <div className="grid grid-cols-1 border-y border-border lg:grid-cols-[minmax(0,5fr)_minmax(0,6fr)] lg:divide-x lg:divide-border">
          <div className="flex min-w-0 flex-col py-8 lg:py-10 lg:pr-10">
            <p className={`mb-5 ${kicker}`}>
              Free public camera program · host partner spec
            </p>
            <h1
              id="fc-h1"
              className={`mb-6 max-w-[16ch] text-[clamp(36px,4.4vw,60px)] leading-[0.95] ${caps}`}
            >
              Get a free live camera for your waterfront, marina or landmark.
            </h1>
            <p className="mb-8 max-w-[50ch] text-lg text-pretty text-subtext1">
              NationCam installs one of its cameras at a place worth watching,
              at no charge. In return, the live view is public on NationCam.
            </p>
            <div className="mb-8 flex flex-wrap gap-3">
              <a
                href="#apply"
                className={buttonClasses({
                  variant: 'primary',
                  size: 'lg',
                  className: `max-sm:w-full ${sharp}`,
                })}
              >
                Apply for a camera
                <ArrowDown size={16} aria-hidden="true" />
              </a>
              <Link
                to="/pricing"
                className={buttonClasses({
                  variant: 'secondary',
                  size: 'lg',
                  className: `max-sm:w-full ${sharp}`,
                })}
              >
                Need a private camera?
              </Link>
            </div>
            <dl className="m-0 mt-auto grid grid-cols-3 divide-x divide-border border-t border-border">
              {specs.map((x) => (
                <div
                  key={x.k}
                  className="flex min-w-0 flex-col py-4 pl-4 first:pl-0"
                >
                  <dt className={`order-2 mt-3 ${kicker} text-text`}>{x.k}</dt>
                  <dd className="num order-1 m-0 text-[clamp(30px,3.6vw,48px)] leading-[0.85] font-bold text-text">
                    {x.v}
                  </dd>
                  <dd className="order-3 m-0 mt-1.5 text-xs leading-snug text-subtext1">
                    {x.m}
                  </dd>
                </div>
              ))}
            </dl>
          </div>

          <figure className="m-0 min-w-0 border-t border-border py-8 lg:border-t-0 lg:py-10 lg:pl-10">
            <Link
              to="/locations/$slug/$sublocationSlug"
              params={{
                slug: EXAMPLE.state,
                sublocationSlug: EXAMPLE.sublocation,
              }}
              className="group block border border-border-strong bg-crust"
            >
              <span className="relative block aspect-video overflow-hidden bg-[#0b0d10]">
                {still && (
                  <img
                    src={`/api/hls/${EXAMPLE.id}/poster.jpg`}
                    alt={`Live view at ${EXAMPLE.name}`}
                    width={640}
                    height={360}
                    decoding="async"
                    onError={() => setStill(false)}
                    // An error before hydration had no listener: catch it.
                    ref={(el) => {
                      if (el?.complete && el.naturalWidth === 0) setStill(false)
                    }}
                    className="absolute inset-0 h-full w-full object-cover"
                  />
                )}
                <span
                  aria-hidden="true"
                  className="absolute inset-0 bg-linear-to-b from-[rgba(7,8,11,0.55)] to-transparent to-30%"
                />
                {/* Top only: the still's watermark owns the bottom-right. */}
                <span className="absolute top-3 left-3 flex items-center gap-2 border border-[rgba(243,242,236,0.18)] bg-[rgba(9,10,12,0.82)] px-2.5 py-1.5 font-mono text-[11px] leading-none font-semibold tracking-[0.14em] text-[#f3f2ec] uppercase">
                  {still ? (
                    <>
                      <span className="wall-live-dot" aria-hidden="true" />
                      On air
                    </>
                  ) : (
                    'Sample preview'
                  )}
                </span>
              </span>
              <span className="flex items-center justify-between gap-4 border-t border-border-strong bg-surface0 px-4 py-3 transition-colors group-hover:bg-surface1">
                <span className="min-w-0">
                  <span
                    className={`block truncate text-[17px] leading-tight text-text ${caps}`}
                  >
                    {EXAMPLE.name}
                  </span>
                  <span className={`mt-1.5 block truncate ${kicker}`}>
                    {EXAMPLE.place} · host partner
                  </span>
                </span>
                <span className="inline-flex shrink-0 items-center gap-1.5 font-mono text-xs font-semibold tracking-[0.08em] text-accent-ink uppercase">
                  Watch live
                  <ArrowRight size={16} aria-hidden="true" />
                </span>
              </span>
            </Link>
            <figcaption className="mt-4 text-sm leading-snug text-subtext1">
              Venice Marina hosts a NationCam camera this way: a public page,
              live weather and an embed on the marina&rsquo;s own site.
            </figcaption>
          </figure>
        </div>
      </section>

      {/* The offer as a supply matrix, then the install sequence. */}
      <section aria-label="The offer" className="measure section-y">
        <div className="grid grid-cols-1 border border-border bg-surface0 md:grid-cols-2 md:divide-x md:divide-border max-md:divide-y max-md:divide-border">
          <SupplyColumn
            id="fc-get"
            title="What NationCam supplies"
            prefix="N"
            items={supplies}
            ours
          />
          <div className="flex min-w-0 flex-col">
            <SupplyColumn
              id="fc-need"
              title="What the venue provides"
              prefix="V"
              items={provides}
            />
            <div className="flex flex-1 flex-col items-start justify-end gap-4 border-t border-border bg-[repeating-linear-gradient(135deg,transparent_0_10px,var(--color-surface1)_10px_11px)] px-5 py-5">
              <span className={kicker}>That is the whole list</span>
              <a
                href="#apply"
                className={buttonClasses({
                  variant: 'primary',
                  className: sharp,
                })}
              >
                Apply for a free camera
                <ArrowRight size={16} aria-hidden="true" />
              </a>
            </div>
          </div>
        </div>

        <div className="mt-10 mb-5 flex flex-wrap items-end justify-between gap-x-12 gap-y-2 border-b border-border pb-5">
          <h2
            id="fc-flow"
            className={`mb-0 text-[clamp(28px,3.4vw,40px)] leading-none ${caps}`}
          >
            How it works
          </h2>
          <p className={`mb-0 ${kicker}`}>Install sequence · four steps</p>
        </div>
        <ol
          aria-labelledby="fc-flow"
          className="m-0 grid list-none grid-cols-1 gap-px border border-border bg-border p-0 sm:grid-cols-2 lg:grid-cols-4"
        >
          {sequence.map((s, n) => (
            <li key={s.title} className="min-w-0 bg-surface0 p-5 sm:p-6">
              <span className="num block text-[44px] leading-[0.8] font-bold text-accent-ink">
                {String(n + 1).padStart(2, '0')}
              </span>
              <h3 className={`mt-4 mb-2 text-[19px] leading-none ${caps}`}>
                {s.title}
              </h3>
              <p className="mb-0 text-sm leading-[1.55] text-subtext1">
                {s.text}
              </p>
            </li>
          ))}
        </ol>
      </section>

      {/* Apply */}
      <section
        id="apply"
        aria-labelledby="fc-app"
        className="measure section-y scroll-mt-16"
      >
        <div className="grid grid-cols-1 gap-x-16 gap-y-10 lg:grid-cols-[minmax(0,4fr)_minmax(0,7fr)]">
          <div className="min-w-0 self-start lg:sticky lg:top-24">
            <p className={`mb-3 ${kicker}`}>
              <span className="text-accent-ink">Step 01</span> · application
            </p>
            <h2
              id="fc-app"
              className={`mb-3 text-[clamp(28px,3.4vw,40px)] leading-none ${caps}`}
            >
              Apply for a camera
            </h2>
            <p className="mb-6 text-subtext1">
              Tell us about your site. We review every application and get back
              to you.
            </p>
            <h3
              className={`mb-0 border-b border-border pb-3 ${kicker} text-text`}
            >
              Plain terms
            </h3>
            <ul className="m-0 list-none p-0">
              {goodToKnow.map((g, n) => (
                <li
                  key={g}
                  className="grid grid-cols-[36px_minmax(0,1fr)] border-b border-border py-3 text-sm text-text"
                >
                  <span className="font-mono text-[11px] leading-[1.7] text-subtext1">
                    T{n + 1}
                  </span>
                  {g}
                </li>
              ))}
            </ul>
            <p className="mt-6 mb-0 text-body text-subtext1">
              Need a private camera for a job site, yard or property?{' '}
              <Link
                to="/pricing"
                className="font-medium text-accent-ink underline underline-offset-2"
              >
                See pricing.
              </Link>
            </p>
            {/* Only while card payment is on; otherwise nothing renders. */}
            <StartNow plan="pro" variant="inline" />
          </div>
          <ApplyForm />
        </div>
      </section>
    </div>
  )
}

/* ──── Application form ──── */

/** The form's ledger surface: hairline box, orange top bar. */
const sheet =
  'border border-border bg-surface0 shadow-[inset_0_3px_0_var(--color-accent)]'

/** Square corners on the shared controls. */
const sq = 'rounded-[2px]!'

const siteTypeOptions = [
  { value: 'waterfront', label: 'Waterfront or marina' },
  { value: 'downtown', label: 'Downtown or street' },
  { value: 'venue', label: 'Venue or attraction' },
  { value: 'construction', label: 'Construction site' },
  { value: 'other', label: 'Other' },
]

const yesNoOptions = [
  { value: 'yes', label: 'Yes' },
  { value: 'no', label: 'No' },
  { value: 'unsure', label: 'Not sure' },
]

const installOptions = [
  { value: 'self', label: 'We can install it ourselves' },
  { value: 'nationcam', label: 'We need NationCam to install it' },
  { value: 'unsure', label: 'Not sure' },
]

const NOTES_MAX_CHARS = 1500
// The API caps the message at 5000 bytes, so free text is trimmed to fit even
// when it contains multi-byte characters.
const MESSAGE_MAX_BYTES = 4800

interface FormData {
  name: string
  company: string
  email: string
  phone: string
  city: string
  state: string
  views: string
  siteType: string
  power: string
  internet: string
  install: string
  notes: string
}

type TextField = keyof FormData

const emptyForm: FormData = {
  name: '',
  company: '',
  email: '',
  phone: '',
  city: '',
  state: '',
  views: '',
  siteType: '',
  power: '',
  internet: '',
  install: '',
  notes: '',
}

const labelFor = (
  options: Array<{ value: string; label: string }>,
  value: string,
) => options.find((o) => o.value === value)?.label ?? value

const byteLength = (s: string) => new TextEncoder().encode(s).length

// Pack the structured fields into one readable message body so the backend
// stays a generic name/email/message contact store. Rendered as plain text in
// the dashboard.
function buildMessage(form: FormData): string {
  const pack = (views: string, notes: string) =>
    [
      `Business or organisation: ${form.company.trim()}`,
      `Phone: ${form.phone.trim() || 'Not given'}`,
      `Site location: ${form.city.trim()}, ${form.state.trim()}`,
      `Site type: ${labelFor(siteTypeOptions, form.siteType)}`,
      `Power at the mounting spot: ${labelFor(yesNoOptions, form.power)}`,
      `Internet at the site: ${labelFor(yesNoOptions, form.internet)}`,
      `Who would install: ${labelFor(installOptions, form.install)}`,
      '',
      'What the camera would look at:',
      views,
      '',
      'Notes:',
      notes || 'None',
    ].join('\n')

  let views = form.views.trim().slice(0, 300)
  let notes = form.notes.trim().slice(0, NOTES_MAX_CHARS)
  let message = pack(views, notes)
  while (byteLength(message) > MESSAGE_MAX_BYTES && notes.length > 0) {
    notes = notes.slice(0, Math.floor(notes.length * 0.8))
    message = pack(views, notes)
  }
  while (byteLength(message) > MESSAGE_MAX_BYTES && views.length > 1) {
    views = views.slice(0, Math.floor(views.length * 0.8))
    message = pack(views, notes)
  }
  return message
}

function ApplyForm() {
  const [form, setForm] = useState<FormData>(emptyForm)
  const [submitted, setSubmitted] = useState(false)
  const [submitting, setSubmitting] = useState(false)
  const [error, setError] = useState('')

  const update = (field: TextField, value: string) => {
    setForm((prev) => ({ ...prev, [field]: value }))
  }

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault()

    const required: Array<TextField> = [
      'name',
      'company',
      'email',
      'city',
      'state',
      'views',
      'siteType',
      'power',
      'internet',
      'install',
    ]
    const missing = required.filter((f) => !form[f].trim())
    if (missing.length > 0) {
      setError('Please fill out all required fields.')
      return
    }

    setSubmitting(true)
    setError('')
    try {
      await submitContact({
        name: form.name.trim(),
        email: form.email.trim(),
        message: buildMessage(form),
        kind: 'free-camera',
        company: form.company.trim(),
        phone: form.phone.trim(),
        site_city: form.city.trim(),
        site_state: form.state.trim(),
        details: {
          view: form.views.trim(),
          site_type: labelFor(siteTypeOptions, form.siteType),
          power: labelFor(yesNoOptions, form.power),
          internet: labelFor(yesNoOptions, form.internet),
          installer: labelFor(installOptions, form.install),
        },
      })
      setSubmitted(true)
    } catch {
      setError('Something went wrong sending your request. Please try again.')
    } finally {
      setSubmitting(false)
    }
  }

  if (submitted) {
    return (
      <div
        className={`${sheet} flex flex-col items-center px-6 py-12 text-center`}
      >
        <CheckCircle size={48} className="mb-4 text-accent-fg" />
        <p className={`mb-3 ${kicker}`}>Application received</p>
        <h3 className={`text-[24px] ${caps}`}>Thank you!</h3>
        <p className="mb-0 max-w-sm">
          We have received your application. Our team will review it and get
          back to you soon.
        </p>
      </div>
    )
  }

  const text = (field: TextField, id: string) => ({
    id,
    value: form[field],
    onChange: (e: React.ChangeEvent<HTMLInputElement>) =>
      update(field, e.target.value),
  })
  const select = (field: TextField, id: string) => ({
    id,
    value: form[field],
    onChange: (e: React.ChangeEvent<HTMLSelectElement>) =>
      update(field, e.target.value),
  })
  const optionsOf = (options: Array<{ value: string; label: string }>) => (
    <>
      <option value="">Select…</option>
      {options.map((o) => (
        <option key={o.value} value={o.value}>
          {o.label}
        </option>
      ))}
    </>
  )

  return (
    <div className={`${sheet} p-4 sm:p-7`}>
      <form onSubmit={handleSubmit} noValidate className="grid gap-5">
        <div className="flex h-9 items-center justify-between border-b border-border pb-3">
          <span className={kicker}>Host application</span>
          <span className={kicker}>All fields marked required</span>
        </div>
        <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
          <Field label="Name" htmlFor="fc-name" required>
            <Input
              className={sq}
              {...text('name', 'fc-name')}
              maxLength={100}
              autoComplete="name"
            />
          </Field>
          <Field label="Business or organisation" htmlFor="fc-company" required>
            <Input
              className={sq}
              {...text('company', 'fc-company')}
              maxLength={120}
              autoComplete="organization"
            />
          </Field>
          <Field label="Email" htmlFor="fc-email" required>
            <Input
              className={sq}
              {...text('email', 'fc-email')}
              type="email"
              maxLength={200}
              autoComplete="email"
            />
          </Field>
          <Field label="Phone" htmlFor="fc-phone">
            <Input
              className={sq}
              {...text('phone', 'fc-phone')}
              type="tel"
              maxLength={40}
              autoComplete="tel"
            />
          </Field>
          <Field label="Site city" htmlFor="fc-city" required>
            <Input
              {...text('city', 'fc-city')}
              maxLength={100}
              className={sq}
            />
          </Field>
          <Field label="Site state" htmlFor="fc-state" required>
            <Input
              {...text('state', 'fc-state')}
              maxLength={60}
              className={sq}
            />
          </Field>
        </div>

        <Field
          label="What the camera would look at"
          htmlFor="fc-views"
          required
        >
          <Input
            {...text('views', 'fc-views')}
            maxLength={300}
            className={sq}
          />
        </Field>

        <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
          <Field label="Site type" htmlFor="fc-type" required>
            <Select {...select('siteType', 'fc-type')} className={sq}>
              {optionsOf(siteTypeOptions)}
            </Select>
          </Field>
          <Field label="Who would install" htmlFor="fc-install" required>
            <Select {...select('install', 'fc-install')} className={sq}>
              {optionsOf(installOptions)}
            </Select>
          </Field>
          <Field
            label="Power available at the mounting spot"
            htmlFor="fc-power"
            required
          >
            <Select {...select('power', 'fc-power')} className={sq}>
              {optionsOf(yesNoOptions)}
            </Select>
          </Field>
          <Field
            label="Internet available at the site"
            htmlFor="fc-internet"
            required
          >
            <Select {...select('internet', 'fc-internet')} className={sq}>
              {optionsOf(yesNoOptions)}
            </Select>
          </Field>
        </div>

        <Field label="Notes" htmlFor="fc-notes">
          <Textarea
            className={sq}
            id="fc-notes"
            rows={4}
            maxLength={NOTES_MAX_CHARS}
            value={form.notes}
            onChange={(e) => update('notes', e.target.value)}
          />
        </Field>

        {error && (
          <p
            role="alert"
            className="mb-0 border-l-2 border-live bg-live-glow px-3 py-2.5 text-sm font-medium text-text"
          >
            {error}
          </p>
        )}

        <Button
          text={submitting ? 'Sending...' : 'Apply for a camera'}
          type="submit"
          size="marketing"
          block
          disabled={submitting}
          className={sharp}
        />

        <p className="mb-0 text-center text-xs text-subtext1">
          Your information is kept private and never shared with third parties.
        </p>
      </form>
    </div>
  )
}
