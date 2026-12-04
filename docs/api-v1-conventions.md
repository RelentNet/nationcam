# NationCam API v1: conventions

Status: agreed 2026-12-03/04 unless a line says **proposed**. Proposed lines are
defaults chosen by the implementer and can still change before the first customer
token is issued. After that, anything here is a promise.

Background: `docs/api-audit.md`. Tracking: DAN-575, DAN-584.

## Decisions made by the owner

| Topic | Decision |
| --- | --- |
| Principle | Everything the interface does is done through the API. The interface is a wrapper. The whole API is documented, and the documentation is generated from the code. |
| Spec layer | Huma v2 (`github.com/danielgtaylor/huma/v2`) on the existing chi router. Operations are registered as typed values; the OpenAPI 3.1 document, request checking and errors come from those values. |
| Resource name | **camera**, not video. `/api/v1/cameras`. The database keeps its `videos` table. |
| Tokens | **Per account.** API access is a premium feature: only an account on a plan that includes it can create tokens. |
| Anonymous access | **None in v1.** Every `/api/v1` operation needs a credential. The only exception is the spec itself. |

## What "no anonymous access" means in practice

- A caller presents either an **API token** (integrations) or a **sign-in session**
  (the web app acting for a signed-in person).
- The public website still shows public cameras to visitors who are not signed in.
  It does that through the web server, which calls the API with a first-party
  credential and is rate-limited per visitor. Visitors' browsers never hold a token.
- This stops anonymous use of the documented API. It does not stop someone reading
  what the public website shows; rate limits are what bound that.
- The existing unversioned routes stay as they are until the web app has moved to
  v1, then the JSON ones are retired (audit, section 10.1 step 10).

## Shape of the API

| Topic | Rule |
| --- | --- |
| Base path | `/api/v1` (the API process serves `/v1`; the web proxy adds `/api`). |
| Spec | `GET /api/v1/openapi.json`, OpenAPI 3.1, no credential needed. |
| Bodies | JSON only. A request with a body and another content type gets 415. Bodies are size-limited. |
| Times | ISO 8601 in UTC (`2026-12-04T15:04:05Z`). Where a local time matters (archive days, weather), the UTC instant is given next to it. |
| Request id | Every response carries `X-Request-Id`. Errors repeat it in the body. |
| Ids | **proposed:** numeric ids, as today. Slugs are returned as fields and accepted as filters, not as path keys. |
| Names | **proposed:** `cameras` (was videos), `locations` (was sublocations), `states`, `accounts`, `members`, `invites`, `tokens`, `webhooks`. Fields are `snake_case`. |
| Media | Streams, stills, uploads and embed pages keep their current unversioned addresses. They are not JSON operations, and third parties have stored those links. |

## Errors

One envelope for every error (**proposed** shape):

```json
{
  "error": {
    "code": "not_found",
    "message": "camera 42 not found",
    "request_id": "req_5f2c…",
    "fields": [{ "field": "body.name", "message": "is required" }]
  }
}
```

- `code` is a stable machine name: `bad_request`, `unauthorized`, `forbidden`,
  `not_found`, `conflict`, `unsupported_media_type`, `validation_failed`,
  `rate_limited`, `internal`.
- `fields` appears only for `validation_failed`.
- A 500 never carries the internal error text.
- 401 means no valid credential; 403 means a valid credential without the scope
  or the membership.

## Lists

**proposed:** cursor paging on every list.

- Request: `?limit=` (default 50, maximum 200) and `?cursor=`.
- Response: `{ "data": [...], "next_cursor": "…" }`; `next_cursor` is absent on the last page.

## Tokens and scopes

- Created by an account admin in the interface, shown once, stored hashed.
  Listed and revoked there too. Each records who made it and when it was last used.
- Bound to one account. A token never reaches another account's data.
- Sent as `Authorization: Bearer <token>`. Never in a URL. A token is a server-side
  secret, not something for a browser.
- **proposed:** NationCam staff actions stay sign-in only at first; no admin tokens.
- Creating and revoking tokens needs a signed-in admin of the account. A token
  cannot create or revoke tokens, so a leaked token cannot mint more. There is
  therefore no `write:tokens` scope.
- An account holds at most 25 working tokens.
- **API access is a per-account switch** (`accounts.api_access`), set by NationCam
  staff with `PUT /api/v1/accounts/{id}/api-access`. While it is off the account
  cannot create tokens and its existing tokens do not work; turning it back on
  restores the ones that were not revoked. Plans will set this switch once they
  exist (DAN-586).
- Tokens start with `nc_live_`. They work only on `/api/v1`; the unversioned
  routes ignore them.
- Built as the API's own mechanism, independent of the sign-in provider, so the
  move from Logto to Authentik does not touch it.

**proposed** first scopes (audit, section 9, with the admin split collapsed):

| Scope | Covers |
| --- | --- |
| `read:cameras` | The account's cameras, including private ones; status; playback address |
| `write:cameras` | Create, edit, pause, resume, delete the account's cameras |
| `read:locations` / `write:locations` | The account's locations |
| `read:archive` | Stills and archived frames |
| `read:members` / `write:members` | Members and invites |
| `read:tokens` | See the account's API tokens (never the secrets) |
| `read:webhooks` / `write:webhooks` | Webhook subscriptions |
| `admin` | NationCam staff; sign-in only |

A token's scopes can never exceed what its creator could do.

## Rate limits

**proposed:** per token and, for the web server's first-party calls, per visitor
address. Counted in Redis so they hold across restarts and instances. Limits and
the response headers are documented on the developers page. Numbers are not set yet.

## Working rule for new features

Endpoint first, then its documentation (which is the registration itself), then
the screen. The screen calls only that endpoint.

## Still open

- Which events webhooks carry first.
- How a token holder watches a private camera outside a browser (signed playback
  addresses exist but last about an hour).
- Which plan or plans include API access.
- The rate-limit numbers.
