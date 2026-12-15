import { Link, createFileRoute } from '@tanstack/react-router'
import { useState } from 'react'
import { ArrowRight, CheckCircle, Mail } from 'lucide-react'
import type { ReactNode } from 'react'
import Button from '@/components/Button'
import { caps, kicker, pageShell, sharp } from '@/components/PageHead'
import Field, { Input, Select, Textarea } from '@/components/ui/Field'
import { seo } from '@/lib/seo'
import { submitContact } from '@/lib/api'
import { formatUSD } from '@/lib/constructionPricing'
import {
  SPONSOR_EXCLUSIVE_MONTHLY,
  SPONSOR_SHARED_MONTHLY,
} from '@/lib/homeWall'

export const Route = createFileRoute('/contact')({
  // `?topic=sponsor` swaps the host application for the sponsor inquiry;
  // `camera` names the camera the visitor came from. Anything else is ignored.
  validateSearch: (
    search: Record<string, unknown>,
  ): { topic?: 'sponsor'; camera?: string } => ({
    topic: search.topic === 'sponsor' ? 'sponsor' : undefined,
    camera:
      typeof search.camera === 'string'
        ? search.camera.slice(0, 120)
        : undefined,
  }),
  head: () =>
    seo({
      title: 'Add Your Camera | NationCam',
      description:
        'Get your live camera on NationCam. Free to join, quick setup, and full support — tell us about your camera and our team will get it live.',
      path: '/contact',
    }),
  component: ContactPage,
})

const perks = [
  {
    title: 'Free to join',
    body: 'No fees or hidden costs for camera hosts.',
  },
  {
    title: 'We handle the streaming',
    body: 'The technical setup, the page and the audience are ours to run.',
  },
  {
    title: 'Full support',
    body: 'A real person answers your questions.',
  },
]

/** Mechanical switch keys: square, mono caps, an orange LED and underline
 *  on the live one. Fixed widths, so switching moves nothing. */
const tabBase =
  'inline-flex h-12 min-w-0 items-center justify-center gap-2 px-3 font-mono text-xs font-semibold tracking-[0.1em] whitespace-nowrap uppercase transition-colors duration-150 before:h-1.5 before:w-1.5 before:shrink-0 before:content-[""] sm:px-5'
const tabOn =
  'bg-surface1 text-text shadow-[inset_0_-3px_0_var(--color-accent)] before:bg-accent'
const tabOff =
  'text-subtext1 before:bg-overlay1 hover:bg-base hover:text-accent-ink'

/** Host / Sponsor switch, plus a way out to the business pricing page. Both
 *  tabs keep the camera the visitor came from, so switching back and forth
 *  never loses it. */
function ContactTabs({ sponsor }: { sponsor: boolean }) {
  return (
    <nav
      aria-label="What you are contacting us about"
      className="mb-10 grid w-full grid-cols-3 divide-x divide-border border border-border bg-surface0 sm:inline-grid sm:w-auto sm:grid-cols-[repeat(3,minmax(12rem,auto))]"
    >
      {/* Each tab's search is the current one with only `topic` changed, so
          `camera`, `utm_*` and anything else survive a switch, and with
          `exact` the active tab's link equals the address while the other
          differs in `topic`: exactly one tab is active and gets the router's
          aria-current, whatever else is in the address. */}
      <Link
        to="/contact"
        search={(prev) => ({ ...prev, topic: undefined })}
        activeOptions={{ exact: true }}
        className={`${tabBase} ${sponsor ? tabOff : tabOn}`}
      >
        <span className="sm:hidden">Host</span>
        <span className="max-sm:hidden">Host a camera</span>
      </Link>
      <Link
        to="/contact"
        search={(prev) => ({ ...prev, topic: 'sponsor' as const })}
        activeOptions={{ exact: true }}
        className={`${tabBase} ${sponsor ? tabOn : tabOff}`}
      >
        <span className="sm:hidden">Sponsor</span>
        <span className="max-sm:hidden">Sponsor a feed</span>
      </Link>
      <Link to="/pricing" className={`${tabBase} ${tabOff} before:hidden`}>
        <span className="sm:hidden">Business</span>
        <span className="max-sm:hidden">Private cameras</span>
        <ArrowRight size={16} aria-hidden="true" />
      </Link>
    </nav>
  )
}

/** The shared split: the pitch on the left, the form card on the right. */
function ContactLayout({
  sponsor,
  aside,
  form,
}: {
  sponsor: boolean
  aside: ReactNode
  form: ReactNode
}) {
  return (
    <div className={pageShell}>
      <ContactTabs sponsor={sponsor} />
      <div className="grid grid-cols-1 items-start gap-x-16 gap-y-10 lg:grid-cols-[minmax(0,5fr)_minmax(0,7fr)]">
        <div className="min-w-0">{aside}</div>
        <div className="min-w-0">{form}</div>
      </div>
    </div>
  )
}

function ContactPage() {
  const { topic, camera } = Route.useSearch()
  if (topic === 'sponsor') return <SponsorPage camera={camera} />
  return (
    <ContactLayout
      sponsor={false}
      form={<ContactForm />}
      aside={
        <>
          <p className={`mb-4 ${kicker}`}>Camera hosts · intake</p>
          <h1
            className={`mb-5 max-w-[16ch] text-[clamp(36px,4.4vw,56px)] leading-[0.95] ${caps}`}
          >
            Put your camera on NationCam.
          </h1>
          <p className="mb-8 max-w-[48ch] text-lg text-pretty text-subtext1">
            Already have a camera with a view worth sharing? Tell us about it
            and our team will get back to you about getting it live.
          </p>
          <ul className="m-0 list-none border-y border-border p-0">
            {perks.map((p, n) => (
              <li
                key={p.title}
                className="grid grid-cols-[48px_minmax(0,1fr)] border-b border-border last:border-b-0"
              >
                <span className="flex items-center justify-center border-r border-border font-mono text-[11px] font-semibold text-accent-ink">
                  {String(n + 1).padStart(2, '0')}
                </span>
                <div className="px-4 py-3.5">
                  <p
                    className={`mb-1 text-[15px] leading-tight text-text ${caps}`}
                  >
                    {p.title}
                  </p>
                  <p className="mb-0 text-sm text-subtext1">{p.body}</p>
                </div>
              </li>
            ))}
          </ul>
          <p className="mt-6 mb-0 text-body text-subtext1">
            No camera yet?{' '}
            <Link
              to="/free-camera"
              className="font-medium text-accent-ink underline underline-offset-2"
            >
              Apply for a free one.
            </Link>
          </p>
          <p className="mt-4 mb-0 flex items-center gap-2 text-subtext1">
            <Mail size={16} aria-hidden="true" />
            <a
              href="mailto:support@nationcam.com"
              className="font-mono text-sm hover:text-accent-ink"
            >
              support@nationcam.com
            </a>
          </p>
        </>
      }
    />
  )
}

/** A form's ledger surface: hairline box, orange top bar. */
const sheet =
  'border border-border bg-surface0 shadow-[inset_0_3px_0_var(--color-accent)]'

/** Square corners on the shared controls. */
const sq = 'rounded-[2px]!'

const sponsorPrices = [
  {
    name: 'Shared',
    monthly: SPONSOR_SHARED_MONTHLY,
    body: 'Your video shares the camera with one other local sponsor.',
  },
  {
    name: 'Exclusive',
    monthly: SPONSOR_EXCLUSIVE_MONTHLY,
    body: 'You are the only sponsor on that camera.',
  },
]

/** /contact?topic=sponsor: a business asking to sponsor a public camera. */
function SponsorPage({ camera }: { camera?: string }) {
  return (
    <ContactLayout
      sponsor
      form={<SponsorForm camera={camera} />}
      aside={
        <>
          <p className={`mb-4 ${kicker}`}>Commercial slot · local sponsors</p>
          <h1
            className={`mb-5 max-w-[16ch] text-[clamp(36px,4.4vw,56px)] leading-[0.95] ${caps}`}
          >
            Sponsor a camera.
          </h1>
          <p className="mb-8 max-w-[48ch] text-lg text-pretty text-subtext1">
            Your 10-second video plays before the live feed on a camera local
            people already watch, with a link to your business.
          </p>
          {/* Rate card: one ruled box, the two slots side by side. */}
          <div className="border border-border bg-surface0">
            <div className="flex h-10 items-center justify-between gap-4 border-b border-border px-4">
              <span className={kicker}>Slot rate card</span>
              <span className={kicker}>Per camera · monthly</span>
            </div>
            <ul className="m-0 grid list-none grid-cols-1 p-0 sm:grid-cols-2 sm:divide-x sm:divide-border max-sm:divide-y max-sm:divide-border">
              {sponsorPrices.map((o) => (
                <li key={o.name} className="min-w-0 p-5">
                  <p className={`mb-3 ${kicker} text-text`}>{o.name}</p>
                  <p className="mb-3 flex items-baseline gap-2">
                    <span className="num text-[48px] leading-[0.85] font-bold text-text">
                      {formatUSD(o.monthly)}
                    </span>
                    <span className="font-mono text-xs text-subtext1">
                      / mo
                    </span>
                  </p>
                  <p className="mb-0 text-sm text-subtext1">{o.body}</p>
                </li>
              ))}
            </ul>
            <p className="mb-0 flex items-start gap-3 border-t border-border px-4 py-3 text-sm text-subtext1 shadow-[inset_3px_0_0_var(--color-accent)]">
              <span className={`shrink-0 pt-0.5 ${kicker} text-accent-ink`}>
                Counted
              </span>
              Counted, not guessed: we count every play of your video and every
              click on your link.
            </p>
          </div>
        </>
      }
    />
  )
}

function SponsorForm({ camera }: { camera?: string }) {
  const [status, setStatus] = useState<'idle' | 'sending' | 'sent'>('idle')
  const [error, setError] = useState('')

  const handleSubmit = async (e: React.FormEvent<HTMLFormElement>) => {
    e.preventDefault()
    const data = new FormData(e.currentTarget)
    const get = (key: string) => String(data.get(key) ?? '').trim()
    const note = get('note')
    setStatus('sending')
    setError('')
    try {
      // Lands in the dashboard's Contact inbox; the message says what it is.
      await submitContact({
        name: get('name'),
        email: get('email'),
        kind: 'contact',
        company: get('business'),
        message: [
          'Sponsorship inquiry',
          `Business: ${get('business')}`,
          `Camera or location: ${get('camera')}`,
          `Option: ${get('option')}`,
          get('website') && `Website: ${get('website')}`,
          note && `\n${note}`,
        ]
          .filter(Boolean)
          .join('\n'),
        details: {
          topic: 'sponsorship',
          camera: get('camera'),
          option: get('option'),
          website: get('website'),
        },
      })
      setStatus('sent')
    } catch {
      setStatus('idle')
      setError('Something went wrong sending your request. Please try again.')
    }
  }

  if (status === 'sent') {
    return (
      <div
        className={`${sheet} flex flex-col items-center px-6 py-10 text-center`}
      >
        <CheckCircle size={48} className="mb-4 text-accent-fg" />
        <h2 className={`mb-2 text-[24px] ${caps}`}>Thank you</h2>
        <p className="mb-0 max-w-sm text-subtext1">
          We have your request and will get back to you about the camera and a
          start date.
        </p>
      </div>
    )
  }

  return (
    <div className={`${sheet} p-4 sm:p-7`}>
      <form onSubmit={handleSubmit} className="grid gap-5">
        <div className="border-b border-border pb-3">
          <span className={kicker}>Sponsorship inquiry</span>
        </div>
        <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
          <Field label="Your name" htmlFor="sp-name" required>
            <Input
              className={sq}
              id="sp-name"
              name="name"
              required
              maxLength={200}
            />
          </Field>
          <Field label="Email" htmlFor="sp-email" required>
            <Input
              className={sq}
              id="sp-email"
              name="email"
              type="email"
              required
              maxLength={320}
            />
          </Field>
        </div>
        <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
          <Field label="Business" htmlFor="sp-business" required>
            <Input
              className={sq}
              id="sp-business"
              name="business"
              required
              maxLength={200}
            />
          </Field>
          <Field label="Website" htmlFor="sp-website">
            <Input
              className={sq}
              id="sp-website"
              name="website"
              maxLength={300}
            />
          </Field>
        </div>
        <Field label="Camera or location" htmlFor="sp-camera" required>
          <Input
            className={sq}
            id="sp-camera"
            name="camera"
            required
            maxLength={200}
            defaultValue={camera}
          />
        </Field>
        <Field label="Option" htmlFor="sp-option" required>
          <Select
            className={sq}
            id="sp-option"
            name="option"
            required
            defaultValue=""
          >
            <option value="" disabled>
              Select…
            </option>
            <option>Shared, {formatUSD(SPONSOR_SHARED_MONTHLY)} a month</option>
            <option>
              Exclusive, {formatUSD(SPONSOR_EXCLUSIVE_MONTHLY)} a month
            </option>
            <option>Not sure yet</option>
          </Select>
        </Field>
        <Field label="Anything else" htmlFor="sp-note">
          <Textarea className={sq} id="sp-note" name="note" maxLength={2000} />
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
          text={status === 'sending' ? 'Sending...' : 'Send request'}
          type="submit"
          block
          size="lg"
          disabled={status === 'sending'}
          className={sharp}
        />
      </form>
    </div>
  )
}

const internetOptions = [
  { value: 'yes', label: 'Yes' },
  { value: 'no', label: 'No' },
  { value: 'unsure', label: 'Unsure' },
]

const timelineOptions = [
  { value: 'asap', label: 'As soon as possible' },
  { value: '1-3months', label: '1-3 months' },
  { value: '3-6months', label: '3-6 months' },
  { value: '6months+', label: '6+ months' },
]

interface FormData {
  firstName: string
  lastName: string
  email: string
  cameras: string
  internet: string
  street: string
  street2: string
  city: string
  state: string
  postalCode: string
  country: string
  timeline: string
}

const labelFor = (
  options: Array<{ value: string; label: string }>,
  value: string,
) => options.find((o) => o.value === value)?.label ?? value

// Pack the structured application fields into one readable message body so the
// backend stays a generic name/email/message contact store. Rendered as plain
// text in the dashboard.
function buildMessage(form: FormData): string {
  const address = [
    form.street,
    form.street2,
    `${form.city}, ${form.state} ${form.postalCode}`,
    form.country,
  ]
    .filter((line) => line.trim())
    .join('\n')

  return [
    `Number of cameras: ${form.cameras}`,
    `Internet access: ${labelFor(internetOptions, form.internet)}`,
    `Timeline: ${labelFor(timelineOptions, form.timeline)}`,
    '',
    'Address:',
    address,
  ].join('\n')
}

function ContactForm() {
  const [form, setForm] = useState<FormData>({
    firstName: '',
    lastName: '',
    email: '',
    cameras: '',
    internet: '',
    street: '',
    street2: '',
    city: '',
    state: '',
    postalCode: '',
    country: '',
    timeline: '',
  })
  const [submitted, setSubmitted] = useState(false)
  const [submitting, setSubmitting] = useState(false)
  const [error, setError] = useState('')

  const update = (field: keyof FormData, value: string) => {
    setForm((prev) => ({ ...prev, [field]: value }))
  }

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault()

    const required: Array<keyof FormData> = [
      'firstName',
      'lastName',
      'email',
      'cameras',
      'internet',
      'street',
      'city',
      'state',
      'postalCode',
      'country',
      'timeline',
    ]
    const missing = required.filter((f) => !form[f])
    if (missing.length > 0) {
      setError('Please fill out all required fields.')
      return
    }

    setSubmitting(true)
    setError('')
    try {
      await submitContact({
        name: `${form.firstName} ${form.lastName}`.trim(),
        email: form.email,
        message: buildMessage(form),
        kind: 'camera',
        // Structured copies of the answers; trimmed to the API's caps so a long
        // entry can never turn a submission that used to work into a 400.
        site_city: form.city.trim().slice(0, 100),
        site_state: form.state.trim().slice(0, 60),
        details: {
          cameras: Number.isFinite(Number(form.cameras))
            ? Number(form.cameras)
            : form.cameras.trim().slice(0, 500),
          internet: labelFor(internetOptions, form.internet),
          timeline: labelFor(timelineOptions, form.timeline),
          street: form.street.trim().slice(0, 500),
          street2: form.street2.trim().slice(0, 500),
          postal_code: form.postalCode.trim().slice(0, 500),
          country: form.country.trim().slice(0, 500),
        },
      })
      setSubmitted(true)
    } catch {
      setError(
        'Something went wrong submitting your application. Please try again.',
      )
    } finally {
      setSubmitting(false)
    }
  }

  if (submitted) {
    return (
      <div
        className={`${sheet} flex flex-col items-center px-6 py-10 text-center`}
      >
        <CheckCircle size={48} className="mb-4 text-accent-fg" />
        <h3 className={`mb-2 text-[24px] ${caps}`}>Thank you!</h3>
        <p className="mb-0 max-w-sm text-subtext1">
          We have received your submission. Our team will review it and get back
          to you soon.
        </p>
      </div>
    )
  }

  const text = (
    id: keyof FormData,
    label: string,
    opts: { required?: boolean; type?: string } = {},
  ) => (
    <Field label={label} htmlFor={id} required={opts.required}>
      <Input
        className={sq}
        id={id}
        type={opts.type ?? 'text'}
        value={form[id]}
        onChange={(e) => update(id, e.target.value)}
      />
    </Field>
  )

  const choice = (
    id: keyof FormData,
    label: string,
    options: Array<{ value: string; label: string }>,
  ) => (
    <Field label={label} htmlFor={id} required>
      <Select
        className={sq}
        id={id}
        value={form[id]}
        onChange={(e) => update(id, e.target.value)}
      >
        <option value="">Select…</option>
        {options.map((o) => (
          <option key={o.value} value={o.value}>
            {o.label}
          </option>
        ))}
      </Select>
    </Field>
  )

  return (
    <div className={`${sheet} p-4 sm:p-7`}>
      <form onSubmit={handleSubmit} className="grid gap-5">
        <div className="border-b border-border pb-3">
          <span className={kicker}>Camera host application</span>
        </div>
        <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
          {text('firstName', 'First Name', { required: true })}
          {text('lastName', 'Last Name', { required: true })}
        </div>
        {text('email', 'Email', { required: true, type: 'email' })}
        {text('cameras', 'Number of Cameras', {
          required: true,
          type: 'number',
        })}
        {choice('internet', 'Do you have internet access?', internetOptions)}
        {text('street', 'Street Address', { required: true })}
        {text('street2', 'Address Line 2')}
        <div className="grid grid-cols-1 gap-4 sm:grid-cols-3">
          {text('city', 'City', { required: true })}
          {text('state', 'State', { required: true })}
          {text('postalCode', 'Postal Code', { required: true })}
        </div>
        {text('country', 'Country', { required: true })}
        {choice('timeline', 'When are you looking to start?', timelineOptions)}

        {error && (
          <p
            role="alert"
            className="mb-0 border-l-2 border-live bg-live-glow px-3 py-2.5 text-sm font-medium text-text"
          >
            {error}
          </p>
        )}

        <Button
          text={submitting ? 'Submitting...' : 'Submit Application'}
          type="submit"
          block
          size="lg"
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
