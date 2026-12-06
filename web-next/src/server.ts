import {
  createStartHandler,
  defaultStreamHandler,
} from '@tanstack/react-start/server'
import { createServerEntry } from '@tanstack/react-start/server-entry'
import { pageFailure, withPageFailure } from '@/lib/v1/pageData'

/* The server entry. It is the framework's default with one addition: when a
   page's primary data could not be read (`PageDataError`, lib/v1/pageData.ts)
   the rendered error page goes out as 429 (with Retry-After) or 503. The
   router alone would answer 500 for any loader error. */
const fetch = createStartHandler(async (ctx) => {
  const result = await defaultStreamHandler(ctx)
  const failure = pageFailure(ctx.router.state.matches)
  if (!failure) return result
  // The handler answers with a Response, or with one plus its stream cleanup.
  return result instanceof Response
    ? withPageFailure(result, failure)
    : { ...result, response: withPageFailure(result.response, failure) }
})

export default createServerEntry({ fetch })
