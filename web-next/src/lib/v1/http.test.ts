import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import {
  ApiV1Error,
  catalogue,
  catalogueAll,
  cataloguePost,
  followCursor,
  pagePath,
  v1,
  v1All,
  v1Error,
} from '@/lib/v1/http'
import {
  serverApiBase,
  siteServerFetch,
  siteUpstream,
  visitorFromHeaders,
} from '@/lib/v1/siteServer'

// Unit tests run as the server (vitest's `import.meta.env.SSR` is true), so
// the catalogue calls here take the server branch: straight to the API with
// the website's credential.
vi.hoisted(() => {
  process.env.API_URL = 'http://api.test'
  process.env.SITE_API_KEY = 'test-site-key'
})

const requestHeaders = vi.hoisted(() => ({ value: new Headers() }))
vi.mock('@tanstack/react-start/server', () => ({
  getRequestHeaders: () => requestHeaders.value,
}))

function json(body: unknown, status = 200, headers: HeadersInit = {}) {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'content-type': 'application/json', ...headers },
  })
}

const fetchMock = vi.fn<typeof fetch>()

function call(n = 0): { url: string; init: RequestInit; headers: Headers } {
  const [url, init] = fetchMock.mock.calls[n]
  return {
    url: String(url),
    init: init ?? {},
    headers: new Headers(init?.headers),
  }
}

beforeEach(() => {
  fetchMock.mockReset()
  vi.stubGlobal('fetch', fetchMock)
  requestHeaders.value = new Headers()
})
afterEach(() => {
  vi.unstubAllGlobals()
  vi.unstubAllEnvs()
})

describe('v1Error', () => {
  it("reads v1's envelope and keeps the API's own message", async () => {
    const err = await v1Error(
      json(
        {
          error: {
            code: 'conflict',
            message: 'the account still owns 2 cameras',
          },
        },
        409,
        { 'X-Request-Id': 'req_1' },
      ),
    )
    expect(err).toBeInstanceOf(ApiV1Error)
    expect(err.status).toBe(409)
    expect(err.code).toBe('conflict')
    expect(err.message).toBe('the account still owns 2 cameras')
    expect(err.requestId).toBe('req_1')
  })

  it('shows the first field problem of a validation failure', async () => {
    const err = await v1Error(
      json(
        {
          error: {
            code: 'validation_failed',
            message: 'validation failed',
            fields: [{ field: 'body.name', message: 'is required' }],
          },
        },
        422,
      ),
    )
    expect(err.message).toBe('name: is required')
    expect(err.field).toBe('body.name')
    const whole = await v1Error(
      json(
        {
          error: {
            code: 'validation_failed',
            message: 'validation failed',
            fields: [{ field: 'body', message: 'expected an object' }],
          },
        },
        422,
      ),
    )
    expect(whole.message).toBe('expected an object')
  })

  it('adds the reference to a server error', async () => {
    const err = await v1Error(
      json(
        { error: { code: 'internal', message: 'something went wrong' } },
        500,
        {
          'X-Request-Id': 'req_9',
        },
      ),
    )
    expect(err.message).toBe('something went wrong (reference req_9)')
  })

  it('still reads an unversioned { error, detail } body and a non-JSON one', async () => {
    expect(
      (
        await v1Error(
          json({ error: 'forbidden', detail: 'missing admin' }, 403),
        )
      ).message,
    ).toBe('missing admin')
    const plain = await v1Error(
      new Response('<html>', { status: 502, statusText: 'Bad Gateway' }),
    )
    expect(plain.message).toBe('Bad Gateway')
    expect(plain.code).toBe('unknown')
  })
})

describe('signed-in calls', () => {
  it('go to /v1 with the bearer token and a JSON body', async () => {
    fetchMock.mockResolvedValue(json({ id: 1 }))
    await v1('PATCH', '/cameras/1', 'tok', { name: 'x' })
    const c = call()
    expect(c.url).toBe('http://api.test/v1/cameras/1')
    expect(c.init.method).toBe('PATCH')
    expect(c.headers.get('authorization')).toBe('Bearer tok')
    expect(c.headers.get('content-type')).toBe('application/json')
    expect(c.init.body).toBe('{"name":"x"}')
  })

  it('never carry the website credential', async () => {
    fetchMock.mockResolvedValue(json({ data: [] }))
    await v1('GET', '/accounts', null)
    const c = call()
    expect(c.headers.get('authorization')).toBeNull()
    expect(c.headers.get('x-site-visitor')).toBeNull()
  })

  it('resolve a 204 to undefined and throw the API message otherwise', async () => {
    fetchMock.mockResolvedValueOnce(new Response(null, { status: 204 }))
    expect(await v1('DELETE', '/cameras/1', 'tok')).toBeUndefined()
    fetchMock.mockResolvedValueOnce(
      json(
        {
          error: {
            code: 'forbidden',
            message: 'account viewers cannot change this camera',
          },
        },
        403,
      ),
    )
    await expect(v1('DELETE', '/cameras/1', 'tok')).rejects.toThrow(
      'account viewers cannot change this camera',
    )
  })
})

describe('catalogue calls from the server', () => {
  it('go to the API as the website, for the visitor of the page', async () => {
    // The proxy appended 203.0.113.9; the hop before it came from the client.
    requestHeaders.value = new Headers({
      'x-forwarded-for': '10.66.66.66, 203.0.113.9',
    })
    fetchMock.mockResolvedValue(json({ data: [] }))
    await catalogue('/catalogue/states')
    const c = call()
    expect(c.url).toBe('http://api.test/v1/catalogue/states')
    expect(c.headers.get('authorization')).toBe('Bearer nc_site_test-site-key')
    expect(c.headers.get('x-site-visitor')).toBe('203.0.113.9')
  })

  it('name no visitor when the request has no forwarded address', async () => {
    fetchMock.mockResolvedValue(json({ data: [] }))
    await catalogue('/catalogue/states')
    expect(call().headers.get('x-site-visitor')).toBeNull()
  })

  it('post JSON', async () => {
    fetchMock.mockResolvedValue(json({ ok: true }, 201))
    expect(
      await cataloguePost('/catalogue/submissions', { name: 'n' }),
    ).toEqual({ ok: true })
    const c = call()
    expect(c.init.method).toBe('POST')
    expect(c.headers.get('content-type')).toBe('application/json')
    expect(c.init.body).toBe('{"name":"n"}')
  })

  it('take the visitor /_site gives instead of the rendering request', async () => {
    requestHeaders.value = new Headers({ 'x-forwarded-for': '198.51.100.1' })
    fetchMock.mockResolvedValue(json({}))
    await siteServerFetch('/catalogue/events', {}, '203.0.113.77')
    expect(call().headers.get('x-site-visitor')).toBe('203.0.113.77')
    await siteServerFetch('/catalogue/events', {}, null)
    expect(call(1).headers.get('x-site-visitor')).toBeNull()
  })
})

describe('the website credential', () => {
  it('accepts the key with or without its prefix', () => {
    vi.stubEnv('SITE_API_KEY', 'nc_site_abc')
    expect(siteUpstream()).toEqual({
      base: 'http://api.test/v1',
      authorization: 'Bearer nc_site_abc',
    })
  })

  it('fails loudly when the API is configured and the key is not', () => {
    vi.stubEnv('SITE_API_KEY', '')
    expect(() => siteUpstream()).toThrow(/SITE_API_KEY is not set/)
  })

  it('in production refuses to start without API_URL or the key', () => {
    vi.stubEnv('PROD', true)
    vi.stubEnv('SITE_API_KEY', '')
    expect(() => serverApiBase()).toThrow(/SITE_API_KEY is not set/)
    vi.stubEnv('SITE_API_KEY', 'k')
    expect(serverApiBase()).toBe('http://api.test')
    vi.stubEnv('API_URL', '')
    expect(() => serverApiBase()).toThrow(/API_URL is not set/)
    expect(() => siteUpstream()).toThrow(/API_URL is not set/)
  })

  it("in dev without API_URL reads production's /_site, with no credential", async () => {
    vi.stubEnv('API_URL', '')
    expect(serverApiBase()).toBe('https://nationcam.com/api')
    expect(siteUpstream()).toEqual({
      base: 'https://nationcam.com/_site',
      authorization: null,
    })
    fetchMock.mockResolvedValue(json({ data: [] }))
    await siteServerFetch('/catalogue/states', {}, '203.0.113.9')
    const c = call()
    expect(c.url).toBe('https://nationcam.com/_site/catalogue/states')
    expect(c.headers.get('authorization')).toBeNull()
    expect(c.headers.get('x-site-visitor')).toBeNull()
    // ...and never writes to it.
    const res = await siteServerFetch('/catalogue/submissions', {
      method: 'POST',
    })
    expect(res.status).toBe(503)
    expect(fetchMock).toHaveBeenCalledTimes(1)
  })

  it('with two proxies in front, names what the outer one saw', () => {
    // client-sent, real visitor (added by the outer proxy), outer proxy
    // (added by the inner one).
    const chain = new Headers({
      'x-forwarded-for': '10.9.9.9, 203.0.113.7, 172.18.0.2',
      'x-real-ip': '172.18.0.2',
    })
    expect(visitorFromHeaders(chain, 2)).toBe('203.0.113.7')
    // One proxy configured: the nearest proxy's own header, as before.
    expect(visitorFromHeaders(chain, 1)).toBe('172.18.0.2')
    // Fewer hops than configured: the first one, never nothing.
    expect(
      visitorFromHeaders(new Headers({ 'x-forwarded-for': '203.0.113.7' }), 2),
    ).toBe('203.0.113.7')
    expect(
      visitorFromHeaders(new Headers({ 'x-real-ip': '172.18.0.2' }), 2),
    ).toBeNull()
  })

  it('names the visitor the proxy in front saw, not one the client claims', () => {
    // The last hop is the one the proxy added; earlier ones can be forged.
    expect(
      visitorFromHeaders(
        new Headers({ 'x-forwarded-for': ' 10.0.0.1 , 2001:db8::1 ' }),
      ),
    ).toBe('2001:db8::1')
    expect(
      visitorFromHeaders(new Headers({ 'x-forwarded-for': '198.51.100.4' })),
    ).toBe('198.51.100.4')
    // X-Real-IP is the proxy's own and wins over the chain.
    expect(
      visitorFromHeaders(new Headers({ 'x-real-ip': '203.0.113.5' })),
    ).toBe('203.0.113.5')
    expect(
      visitorFromHeaders(
        new Headers({
          'x-real-ip': ' 203.0.113.5 ',
          'x-forwarded-for': '1.2.3.4, 198.51.100.4',
        }),
      ),
    ).toBe('203.0.113.5')
    // A forged chain cannot mint a new allowance per request.
    const forged = (claimed: string) =>
      visitorFromHeaders(
        new Headers({ 'x-forwarded-for': `${claimed}, 198.51.100.4` }),
      )
    expect(forged('1.1.1.1')).toBe(forged('2.2.2.2'))
    expect(
      visitorFromHeaders(new Headers({ 'x-forwarded-for': ' , ' })),
    ).toBeNull()
    expect(visitorFromHeaders(new Headers())).toBeNull()
    expect(
      visitorFromHeaders(new Headers({ 'x-forwarded-for': 'x'.repeat(200) })),
    ).toHaveLength(64)
  })
})

describe('cursor following', () => {
  it('builds the page address', () => {
    expect(pagePath('/staff/cameras', 200)).toBe('/staff/cameras?limit=200')
    expect(pagePath('/catalogue/cameras?sort=popular', 200, 'c 1')).toBe(
      '/catalogue/cameras?sort=popular&limit=200&cursor=c+1',
    )
  })

  it('follows next_cursor until it is absent', async () => {
    fetchMock
      .mockResolvedValueOnce(json({ data: [1, 2], next_cursor: 'a' }))
      .mockResolvedValueOnce(json({ data: [3], next_cursor: 'b' }))
      .mockResolvedValueOnce(json({ data: null }))
    expect(await v1All<number>('/staff/cameras', 'tok')).toEqual([1, 2, 3])
    expect(fetchMock.mock.calls.map((c) => String(c[0]))).toEqual([
      'http://api.test/v1/staff/cameras?limit=200',
      'http://api.test/v1/staff/cameras?limit=200&cursor=a',
      'http://api.test/v1/staff/cameras?limit=200&cursor=b',
    ])
    expect(call(2).headers.get('authorization')).toBe('Bearer tok')
  })

  it('follows a catalogue list with its filters kept', async () => {
    fetchMock
      .mockResolvedValueOnce(json({ data: ['x'], next_cursor: 'n' }))
      .mockResolvedValueOnce(json({ data: ['y'] }))
    expect(await catalogueAll('/catalogue/cameras?state_id=3')).toEqual([
      'x',
      'y',
    ])
    expect(String(fetchMock.mock.calls[1][0])).toBe(
      'http://api.test/v1/catalogue/cameras?state_id=3&limit=200&cursor=n',
    )
  })

  it('stops early when asked, and says more remain', async () => {
    const pages = [
      { data: [1, 2], next_cursor: 'a' },
      { data: [3, 4], next_cursor: 'b' },
      { data: [5] },
    ]
    const fetchPage = vi.fn(() => Promise.resolve(pages.shift()!))
    const res = await followCursor<number>(fetchPage, {
      stop: (rows) => rows.length >= 3,
    })
    expect(res).toEqual({ rows: [1, 2, 3, 4], more: true })
    expect(fetchPage).toHaveBeenCalledTimes(2)
  })

  it('does not loop on a cursor that repeats, and honours maxPages', async () => {
    const same = vi.fn(() => Promise.resolve({ data: [1], next_cursor: 'a' }))
    expect((await followCursor<number>(same)).rows).toEqual([1, 1])
    let n = 0
    const endless = vi.fn(() =>
      Promise.resolve({ data: [n], next_cursor: `c${n++}` }),
    )
    const res = await followCursor<number>(endless, { maxPages: 3 })
    expect(res.rows).toHaveLength(3)
    expect(res.more).toBe(true)
  })

  it('stops with the API message when a page fails', async () => {
    fetchMock
      .mockResolvedValueOnce(json({ data: [1], next_cursor: 'a' }))
      .mockResolvedValueOnce(
        json(
          { error: { code: 'bad_request', message: 'unknown cursor' } },
          400,
        ),
      )
    await expect(v1All('/staff/cameras', 'tok')).rejects.toThrow(
      'unknown cursor',
    )
  })
})
