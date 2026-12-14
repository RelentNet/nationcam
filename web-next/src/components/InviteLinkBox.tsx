import { useId, useState } from 'react'
import { Check, Copy } from 'lucide-react'
import { inviteLink } from '@/lib/inviteToken'

/**
 * A new invite link with its copy button: `${origin}/invite#t=<token>`, the
 * token in the URL fragment. The token lives only in the caller's state;
 * nothing here writes it to storage. Used by the Members panel and by the
 * staff "New customer" dialog.
 */
export default function InviteLinkBox({ token }: { token: string }) {
  const id = useId()
  const [copied, setCopied] = useState(false)
  const link = inviteLink(window.location.origin, token)

  const copy = () => {
    navigator.clipboard.writeText(link).catch(() => {})
    setCopied(true)
    setTimeout(() => setCopied(false), 2000)
  }

  return (
    <>
      <label htmlFor={id} className="sr-only">
        Invite link
      </label>
      <div className="flex items-start gap-2 rounded-xl border border-border bg-base p-3">
        <code
          id={id}
          className="min-w-0 flex-1 font-mono text-xs break-all whitespace-pre-wrap text-text"
        >
          {link}
        </code>
        <button
          type="button"
          onClick={copy}
          className="flex h-7 w-7 shrink-0 items-center justify-center rounded-md border border-border-input text-subtext1 transition-colors duration-150 hover:border-accent hover:text-accent-ink"
          title={copied ? 'Copied!' : 'Copy invite link'}
          aria-label="Copy invite link"
        >
          {copied ? <Check size={14} /> : <Copy size={14} />}
        </button>
      </div>
    </>
  )
}
