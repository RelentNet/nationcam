import { describe, expect, it } from 'vitest'
import { embedSnippetCode } from '@/components/EmbedSnippet'

describe('embedSnippetCode', () => {
  it('escapes the camera title inside the title attribute', () => {
    const code = embedSnippetCode({
      stateSlug: 'la',
      sublocationSlug: 'dock',
      cameraSlug: 'cam',
      title: 'Tom & "Jerry" <b>',
    })
    expect(code).toContain(
      'title="Tom &amp; &quot;Jerry&quot; &lt;b&gt; — NationCam"',
    )
    expect(code.match(/<iframe/g)).toHaveLength(1)
  })
})
