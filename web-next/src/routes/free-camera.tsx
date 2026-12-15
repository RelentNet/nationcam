import { Link, createFileRoute } from '@tanstack/react-router'
import { useState } from 'react'
import { ArrowDown, ArrowRight, Check, CheckCircle } from 'lucide-react'
import StartNow from '@/components/billing/StartNow'
import Button, { buttonClasses } from '@/components/Button'
import Field, { Input, Select, Textarea } from '@/components/ui/Field'
import Panel from '@/components/ui/Panel'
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
  id: 7,
  name: 'Venice Marina',
  place: 'Venice, Louisiana',
  state: 'louisiana',
  sublocation: 'venice-marina',
}

const specs = [
  { k: 'Hardware', v: '$0' },
  { k: 'Monthly', v: '$0' },
  { k: 'Live', v: '24/7' },
]

const cards = [
  {
    id: 'fc-get',
    title: 'What you get',
    kind: 'list' as const,
    items: [
      'A live camera on NationCam, at no charge.',
      'Your own page with your logo, a description and a link to your business.',
      'Live weather and conditions beside the camera, and a photo archive viewers can scrub through.',
      'An embed to put the camera on your own website.',
      'A share of revenue if your camera becomes popular, on terms agreed with you.',
    ],
  },
  {
    id: 'fc-need',
    title: 'What you provide',
    kind: 'list' as const,
    items: [
      'A site worth viewing.',
      'Power at the mounting spot.',
      'An internet connection at the site.',
      'A place to mount the camera.',
    ],
  },
  {
    id: 'fc-flow',
    title: 'How it works',
    kind: 'steps' as const,
    items: [
      'Tell us about your site below: where it is and what the camera would look at.',
      'We review it. We choose which sites get a camera, and which camera fits.',
      'The camera goes up. Depending on where you are, we install it or you do, with our help.',
    ],
  },
]

const goodToKnow = [
  'The camera is owned by NationCam and stays NationCam’s property.',
  'The camera may not be new, and we choose the model. We do not guarantee a resolution.',
  'The view is public. Anyone can watch it on NationCam.',
  'We choose which sites get a camera, so applying does not guarantee one.',
]

function FreeCameraPage() {
  const [still, setStill] = useState(true)
  return (
    <div className="wide pb-(--section-y)">
      {/* Hero: the offer and the action, beside a live camera hosted this way. */}
      <section
        aria-labelledby="fc-h1"
        className="measure grid grid-cols-1 items-center gap-x-14 gap-y-10 pt-10 sm:pt-14 lg:grid-cols-[minmax(0,5fr)_minmax(0,6fr)]"
      >
        <div className="min-w-0">
          <h1
            id="fc-h1"
            className="mb-5 max-w-[16ch] text-[clamp(36px,4.4vw,60px)] leading-[1.05]"
          >
            Get a free live camera for your waterfront, marina or landmark.
          </h1>
          <p className="mb-8 max-w-[50ch] text-lg text-pretty text-subtext1">
            NationCam installs one of its cameras at a place worth watching, at
            no charge. In return, the live view is public on NationCam.
          </p>
          <div className="flex flex-wrap gap-3">
            <a
              href="#apply"
              className={buttonClasses({
                variant: 'primary',
                size: 'lg',
                className: 'max-sm:w-full',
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
                className: 'max-sm:w-full',
              })}
            >
              Need a private camera?
            </Link>
          </div>
        </div>

        <figure className="m-0 min-w-0">
          <div className="overflow-hidden rounded-xl border border-border-strong bg-surface0">
            <Link
              to="/locations/$slug/$sublocationSlug"
              params={{
                slug: EXAMPLE.state,
                sublocationSlug: EXAMPLE.sublocation,
              }}
              className="group relative block aspect-video overflow-hidden bg-crust"
            >
              {still && (
                <img
                  src={`/api/hls/${EXAMPLE.id}/poster.jpg`}
                  alt={`Live view at ${EXAMPLE.name}`}
                  width={640}
                  height={360}
                  decoding="async"
                  onError={() => setStill(false)}
                  className="absolute inset-0 h-full w-full object-cover transition-transform duration-200 group-hover:scale-[1.02]"
                />
              )}
              <span
                aria-hidden="true"
                className="absolute inset-0 bg-linear-to-t from-[rgba(7,8,11,0.9)] to-transparent to-50%"
              />
              <span className="absolute right-4 bottom-3 left-4 flex items-end justify-between gap-4 text-[#f4f5f7]">
                <span className="min-w-0">
                  <span className="flex items-center gap-2 font-semibold">
                    <span className="wall-live-dot" aria-hidden="true" />
                    <span className="truncate">{EXAMPLE.name}</span>
                  </span>
                  <span className="block truncate pl-4 text-sm text-[#c3c9d4]">
                    {EXAMPLE.place}
                  </span>
                </span>
                <span className="inline-flex shrink-0 items-center gap-1.5 text-sm font-semibold">
                  Watch live
                  <ArrowRight size={16} aria-hidden="true" />
                </span>
              </span>
            </Link>
            <dl className="m-0 grid grid-cols-3 border-t border-border">
              {specs.map((x) => (
                <div
                  key={x.k}
                  className="border-r border-border px-4 py-3 last:border-r-0 sm:px-5 sm:py-4"
                >
                  <dt className="text-sm text-subtext1">{x.k}</dt>
                  <dd className="num m-0 text-2xl leading-tight font-medium text-text sm:text-3xl">
                    {x.v}
                  </dd>
                </div>
              ))}
            </dl>
          </div>
          <figcaption className="mt-4 text-sm leading-snug text-subtext1">
            Venice Marina hosts a NationCam camera this way: a public page, live
            weather and an embed on the marina&rsquo;s own site.
          </figcaption>
        </figure>
      </section>

      {/* The offer in three cards. */}
      <section
        aria-label="The offer"
        className="measure section-y grid grid-cols-1 gap-4 md:grid-cols-2 lg:grid-cols-3"
      >
        {cards.map((c) => (
          <article
            key={c.id}
            aria-labelledby={c.id}
            className={`rounded-xl border border-border bg-surface0 p-6 ${
              c.id === 'fc-get' ? 'md:col-span-2 lg:col-span-1' : ''
            }`}
          >
            <h2 id={c.id} className="mb-4 text-xl">
              {c.title}
            </h2>
            {c.kind === 'list' ? (
              <ul className="m-0 grid list-none gap-3 p-0">
                {c.items.map((item) => (
                  <li key={item} className="flex gap-3 text-sm text-text">
                    <Check
                      size={16}
                      className="mt-1 shrink-0 text-accent-ink"
                      aria-hidden="true"
                    />
                    <span>{item}</span>
                  </li>
                ))}
              </ul>
            ) : (
              <ol className="m-0 grid list-none gap-3 p-0">
                {c.items.map((item, n) => (
                  <li key={item} className="flex gap-3 text-sm text-text">
                    <span className="num flex h-6 w-6 shrink-0 items-center justify-center rounded-md border border-border-strong text-sm text-accent-ink">
                      {n + 1}
                    </span>
                    <span className="pt-0.5">{item}</span>
                  </li>
                ))}
              </ol>
            )}
          </article>
        ))}
      </section>

      {/* Apply */}
      <section
        id="apply"
        aria-labelledby="fc-app"
        className="measure section-y scroll-mt-16"
      >
        <div className="grid grid-cols-1 gap-x-16 gap-y-10 lg:grid-cols-[minmax(0,4fr)_minmax(0,7fr)]">
          <div className="min-w-0 self-start lg:sticky lg:top-24">
            <h2 id="fc-app" className="mb-3">
              Apply for a camera
            </h2>
            <p className="mb-6 text-subtext1">
              Tell us about your site. We review every application and get back
              to you.
            </p>
            <h3 className="mb-3">Good to know</h3>
            <ul className="m-0 list-none border-t border-border p-0">
              {goodToKnow.map((g) => (
                <li
                  key={g}
                  className="border-b border-border py-3 text-sm text-text"
                >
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
      <Panel
        accentTop
        padding="lg"
        className="flex flex-col items-center py-12 text-center"
      >
        <CheckCircle size={48} className="mb-4 text-accent-fg" />
        <h3>Thank you!</h3>
        <p className="mb-0 max-w-sm">
          We have received your application. Our team will review it and get
          back to you soon.
        </p>
      </Panel>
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
    <Panel accentTop padding="lg">
      <form onSubmit={handleSubmit} noValidate className="grid gap-5">
        <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
          <Field label="Name" htmlFor="fc-name" required>
            <Input
              {...text('name', 'fc-name')}
              maxLength={100}
              autoComplete="name"
            />
          </Field>
          <Field label="Business or organisation" htmlFor="fc-company" required>
            <Input
              {...text('company', 'fc-company')}
              maxLength={120}
              autoComplete="organization"
            />
          </Field>
          <Field label="Email" htmlFor="fc-email" required>
            <Input
              {...text('email', 'fc-email')}
              type="email"
              maxLength={200}
              autoComplete="email"
            />
          </Field>
          <Field label="Phone" htmlFor="fc-phone">
            <Input
              {...text('phone', 'fc-phone')}
              type="tel"
              maxLength={40}
              autoComplete="tel"
            />
          </Field>
          <Field label="Site city" htmlFor="fc-city" required>
            <Input {...text('city', 'fc-city')} maxLength={100} />
          </Field>
          <Field label="Site state" htmlFor="fc-state" required>
            <Input {...text('state', 'fc-state')} maxLength={60} />
          </Field>
        </div>

        <Field
          label="What the camera would look at"
          htmlFor="fc-views"
          required
        >
          <Input {...text('views', 'fc-views')} maxLength={300} />
        </Field>

        <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
          <Field label="Site type" htmlFor="fc-type" required>
            <Select {...select('siteType', 'fc-type')}>
              {optionsOf(siteTypeOptions)}
            </Select>
          </Field>
          <Field label="Who would install" htmlFor="fc-install" required>
            <Select {...select('install', 'fc-install')}>
              {optionsOf(installOptions)}
            </Select>
          </Field>
          <Field
            label="Power available at the mounting spot"
            htmlFor="fc-power"
            required
          >
            <Select {...select('power', 'fc-power')}>
              {optionsOf(yesNoOptions)}
            </Select>
          </Field>
          <Field
            label="Internet available at the site"
            htmlFor="fc-internet"
            required
          >
            <Select {...select('internet', 'fc-internet')}>
              {optionsOf(yesNoOptions)}
            </Select>
          </Field>
        </div>

        <Field label="Notes" htmlFor="fc-notes">
          <Textarea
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
            className="mb-0 rounded-r-md border-l-2 border-live bg-live-glow px-3 py-2.5 text-sm font-medium text-text"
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
        />

        <p className="mb-0 text-center text-xs text-subtext1">
          Your information is kept private and never shared with third parties.
        </p>
      </form>
    </Panel>
  )
}
