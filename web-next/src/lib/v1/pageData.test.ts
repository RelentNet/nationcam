import { isNotFound } from '@tanstack/react-router'
import { describe, expect, it } from 'vitest'

import { ApiV1Error, v1Error } from '@/lib/v1/http'
import {
  PageDataError,
  pageData,
  pageDataOrNull,
  pageFailure,
  toPageDataError,
  withPageFailure,
} from '@/lib/v1/pageData'

const apiError = (status: number, retryAfter: number | null = null) =>
  new ApiV1Error(status, 'x', 'x', 'req_1', retryAfter)

async function thrownBy(read: Promise<unknown>): Promise<unknown> {
  try {
    await read
  } catch (err) {
    return err
  }
  throw new Error('did not throw')
}

describe('primary page data', () => {
  it('loads', async () => {
    expect(await pageData(Promise.resolve(7))).toBe(7)
    expect(await pageDataOrNull(Promise.resolve(7))).toBe(7)
  })

  it('treats a 404 as not found', async () => {
    expect(
      isNotFound(await thrownBy(pageData(Promise.reject(apiError(404))))),
    ).toBe(true)
    expect(await pageDataOrNull(Promise.reject(apiError(404)))).toBeNull()
  })

  it('never turns a rate limit into a 404 or an empty page', async () => {
    for (const read of [pageData, pageDataOrNull]) {
      const err = await thrownBy(read(Promise.reject(apiError(429, 40))))
      expect(isNotFound(err)).toBe(false)
      expect(err).toBeInstanceOf(PageDataError)
      expect(err).toMatchObject({ status: 429, retryAfter: 40 })
    }
  })

  it('answers 503 for a failing or unreachable API', async () => {
    for (const cause of [
      apiError(500),
      apiError(502),
      apiError(401),
      new TypeError('fetch failed'),
    ]) {
      const err = await thrownBy(pageData(Promise.reject(cause)))
      expect(err).toMatchObject({ name: 'PageDataError', status: 503 })
    }
  })

  it('reads Retry-After off the API answer', async () => {
    const err = await v1Error(
      new Response('{"error":{"code":"rate_limited","message":"slow down"}}', {
        status: 429,
        headers: { 'Retry-After': '37' },
      }),
    )
    expect(err.retryAfter).toBe(37)
    expect(toPageDataError(err)).toMatchObject({ status: 429, retryAfter: 37 })
    expect(
      (await v1Error(new Response('{}', { status: 500 }))).retryAfter,
    ).toBeNull()
  })
})

describe('the server-rendered answer', () => {
  it('finds the page failure among the matches', () => {
    expect(pageFailure([{ status: 'success' }])).toBeNull()
    expect(
      pageFailure([{ status: 'error', error: new Error('a bug') }]),
    ).toBeNull()
    expect(
      pageFailure([
        { status: 'success' },
        { status: 'error', error: new PageDataError(429, 12.2) },
      ]),
    ).toEqual({ status: 429, retryAfter: 13 })
    expect(
      pageFailure([{ status: 'error', error: new PageDataError(503) }]),
    ).toEqual({ status: 503, retryAfter: null })
  })

  it('carries the status and Retry-After, and is not cached', async () => {
    const page = new Response('<html>error page</html>', {
      status: 500,
      headers: { 'content-type': 'text/html', 'cache-control': 'public' },
    })
    const res = withPageFailure(page, { status: 429, retryAfter: 40 })
    expect(res.status).toBe(429)
    expect(res.headers.get('Retry-After')).toBe('40')
    expect(res.headers.get('Cache-Control')).toBe('no-store')
    expect(res.headers.get('content-type')).toBe('text/html')
    expect(await res.text()).toBe('<html>error page</html>')

    const down = withPageFailure(new Response('x'), {
      status: 503,
      retryAfter: null,
    })
    expect(down.status).toBe(503)
    expect(down.headers.has('Retry-After')).toBe(false)
  })
})
