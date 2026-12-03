# Overwatch vs EarthCam Control Center

A competitive teardown of EarthCam's Control Center against NationCam's Overwatch
(the private camera wall, DAN-207; still named "command center" on `main` until
the rename in PR #117 merges), ending in a prioritised gap list.

Researched 3 December 2026. EarthCam side: public material only, nothing signed
in to, no account created, no demo requested. NationCam side: read from the code
on `main` at `f7ab6f1`; nothing was run.

## 1. Short version

1. **Control Center is far wider than Overwatch, but most of the width is not
   what its customers say they use.** In EarthCam's own case studies customers
   name five things: look in remotely every day, scroll back through dated
   photos (with the weather attached) to settle delay disputes, give owners and
   lenders a link, get a time-lapse at the end, and push a photo into Procore or
   Autodesk. AI dashboards, Jobsite Health scores and BIM overlays do not appear
   in customers' own words in the pieces we could read (section 4).
2. **Our biggest gaps are against our own price list, not against EarthCam.**
   The construction page sells recorded video (7, 30 or 90 days), a photo every
   minute on Pro, photos kept one year, three years or permanently, and PTZ
   preset views. On `main` the archive captures every 15 minutes for every
   camera, deletes everything older than 14 days except one noon frame per day
   (kept 365 days), there is no video recording anywhere in the repo, and there
   is no PTZ control (section 5.3). These come first.
3. **The cheap, high-value work all sits on the still archive we already
   have**: keep the photos, make them scrubbable, turn them into time-lapse,
   stamp them with the weather we already fetch, compare two dates, and let a
   customer send a view-only link. Each is days to two weeks (section 7).
4. **Where we are already level or ahead**: a live multi-camera wall as the
   first screen, published prices, unlimited team users, any RTSP camera
   (EarthCam only works with EarthCam hardware), satellite lightning, and
   browser dewarp of multi-sensor cameras.
5. **Park**: AI detection, Jobsite Health scores, gigapixel panoramas, BIM/4D,
   360° interior tours, drones, licence-plate recognition, 24/7 human
   monitoring, a native mobile app. They need hardware, a third party or a
   data-science effort, and no customer evidence says they win small and
   mid-size jobs.

Items 1, 3, 4 and 5 are judgement built on the evidence in sections 3 to 6;
item 2 is read directly from the code and the pricing file.

## 2. Method and limits

### EarthCam

Three passes over public sources: product and feature pages, press releases
(the only reliable timeline: nearly every earthcam.net page was re-dated in
2026), partner marketplace listings (Procore, Autodesk), app store listings,
spec sheets, case studies, a federal procurement notice, competitor price pages.

The best source turned out to be EarthCam's own **Control Center User Manual**
(90 pages, version 8.95, revised 5 November 2024) and **Quick Guide** (9 pages,
8.95, 18 April 2024). Both are served without a login from EarthCam's
application host and are indexed by search engines:

- <https://cc8.earthcam.net/documents/EarthCam_ControlCenter_UserManual.pdf>
- <https://cc8.earthcam.net/documents/EarthCam_ControlCenter_QuickGuide.pdf>

Two cautions about them:

- **They describe 8.95, not Control Center 9** (announced 27 March 2025,
  released 9 April 2025). No version 9 manual was read. Where version 9
  marketing confirms a feature survives, that is said.
- **Every page is stamped confidential and proprietary** although the files
  are public. This document paraphrases them and does not reproduce them. A
  version 9 manual also answers without a login at a guessed address on
  `cc9.earthcam.net`; it was **not** opened, because nothing public links to
  it. Whether to read it is the owner's decision (section 8).

Confidence labels used below:

| Label | Meaning |
| --- | --- |
| **Doc** | Seen in the manual, quick guide, a spec sheet, or a partner's own listing |
| **PR** | Specific detail in an EarthCam press release or trade write-up of one |
| **Mkt** | Marketing claim only; no mechanism shown anywhere |

Not obtained: any demo or tutorial video content (YouTube returned no
metadata or transcripts), G2 review text (blocked), the Google Play
description, App Store screenshots, the GSA price list (the file returned
404), and the Procore support article (behind a Procore login). EarthCam has
**no public help centre**; support is by phone and an in-app bell icon, and
training is "EarthCam University", 20 to 30 minute instructor-led classes whose
lesson titles are public and whose content is not.

### NationCam

Read in code on `main`: the wall route
(`web-next/src/routes/dashboard_.command-center.tsx`), `lib/wall.ts`, the
member camera page (`routes/dashboard_.cameras.$videoId.tsx`), the zoom code in
`StreamPlayer.tsx`, the archive job and retention constants
(`api/internal/archive/job.go`, `retention.go`), the construction price list
(`web-next/src/lib/constructionPricing.ts`), and the sections of `AGENTS.md`
on accounts, the dashboard, private cameras, the HLS proxy, the embed widget
and the snapshot archive. `WallTile.tsx`, the accounts handlers and the private
routes were taken from `AGENTS.md` rather than read line by line.

**Not observed running.** Overwatch was not opened signed in, so nothing here
says how it feels with real cameras, how the wall performs with sixteen tiles,
or whether anything described is broken in production.

In flight and not on `main` when this was written: the Overwatch rename (PR
#117), admin rename and delete of accounts (PR #116), dewarp profiles (PR #113),
and uncommitted work in the main checkout that moves the public page's
scrubbable still viewer onto the member camera page.

## 3. What Control Center does

### 3.1 Landing view, organisation and access

| Capability | What the user gets and how it appears to work | Conf. |
| --- | --- | --- |
| All Access Dashboard | One page of every project and camera the user can reach: favourites, tag and filter, search by project or camera name, a map of all camera locations, pending and completed projects. A bell icon on each camera opens a support ticket. Described as tiles and thumbnails, not simultaneous live video. | Doc |
| Security Monitor | A second dashboard tab showing several live feeds at once, the nearest thing to our wall. Known only from a manual mention and an EarthCam University lesson title; layout, tile count and limits are not public. | Doc (title only) |
| Per-camera navigation | Eleven items: project dashboard, live video, image archives, panorama, AI media dashboard, data dashboard, weather dashboard, map/aerial view, time-lapse, share, full screen. | Doc |
| Roles and scopes | Admin (everything), User (controls the camera, cannot edit presets or reach admin areas), Guest (watch and post notes only). Each granted at client, project or single-camera scope. New users are emailed credentials. A visitor without access can request it from an admin. | Doc |
| Single sign-on | Azure and Okta, self-service setup; sign-in with Procore, Autodesk, Bentley or Amazon accounts. No SAML/OIDC detail, MFA or provisioning documented. | Doc / PR |
| Alerts | Categories: daily log, camera online/offline and tampering, weather thresholds, AI equipment, safety, security. Delivered by email or to the AI dashboard, on schedules (always, office hours, outside office hours, custom). | Doc |

### 3.2 Photo archive, comparison and sharing

| Capability | What the user gets and how it appears to work | Conf. |
| --- | --- | --- |
| Archive timeline player | Drag along a project timeline to any day and hour, step a day at a time, play through, jump to first or latest. Digital pan and zoom on the still. **Timeline lock** holds the time of day and changes only the date. Each image carries the **local weather at the time it was taken**. Robotic cameras keep a separate archive per preset view. | Doc |
| Image comparison | An inset square showing another date, with two playheads on the timeline ("x-ray"), not a side-by-side or a slider. Side-by-side and swipe exist only against 3D models. | Doc |
| Markup and overlays | In the share dialog: brightness, contrast, filters, drawing tools, and overlays for project name, date and time, the customer's logo and weather. | Doc |
| Share dialog | Email, download, direct link, print, embed code, social networks, Zoom background, Procore, Autodesk and other partner tools; the customer chooses and orders the destinations. A "Hall of Fame" gallery collects the best images. | Doc |
| Public player | An admin builds a public page per project: choose cameras, switch on live video, archive, panoramas, time-lapse, likes, email subscription to progress images. Published as an EarthCam-hosted page, an embed script, or a custom address; an obscured "private" address is still public. Allowed domains, an image delay, start and end dates, the customer's logo, and pre-roll and mid-roll adverts. **Public live video needs a paid "Hosted Streaming" upgrade.** | Doc |
| Reports and export | Weather report as PDF or CSV; AI progress reports; hourly images pushed to Procore daily logs and Autodesk folders. | Doc |
| Vault | The end-of-project deliverable: a Windows/Mac program and a key that downloads the whole project and replays it offline. Cloud access is tied to the paid term. | Doc |
| Capture interval, cloud retention | **Not published anywhere found.** One federal notice names a "Time-Lapse Service Platinum" tier at one image every five minutes. | Not found / official record |

### 3.3 Time-lapse

| Capability | What the user gets and how it appears to work | Conf. |
| --- | --- | --- |
| Automatic time-lapse | Always current, no editing: title card with logo, music, date stamp, speed control, chapters by month. Output stated as 1920x1280. "AI-edited" means dropping badly exposed, weather-spoiled or obstructed frames. | Doc (existence), Mkt (frame filtering) |
| Clip and share | Pick start and end dates, preview, then download, embed, or post to YouTube and others. | Doc |
| Professionally edited film | Ordered from inside the product ("Order a Time-Lapse"); price and turnaround unpublished. | Doc (order path) |
| Not found | Scheduled delivery of a time-lapse video, a frame-level editor, 8K. | — |

### 3.4 Live video, PTZ and recording

| Capability | What the user gets and how it appears to work | Conf. |
| --- | --- | --- |
| Live view | In the browser; 4K, H.265/H.264/MJPEG, up to 60 fps per spec sheets. Protocol and latency unpublished. | Doc |
| PTZ control (robotic cameras) | Draw a box to zoom, pan/tilt pad with home, fine sensitivity, zoom slider, compass, a field-of-view strip showing presets and current aim, thumbnail presets (admins only edit), "Auto Pilot" preset rotation, wiper and washer. No documented queueing between simultaneous users. | Doc |
| Edge video recording | Continuous recording **on the camera's encrypted SD card**, not in the cloud. Browsed remotely on an hourly timeline; trim a clip and download. Retention is stated as 120 days in the manual, "120 days, up to one year available" on a 2026 spec sheet, "more than a year" in marketing. | Doc |
| Restreaming to social | Appears to be a managed service through EarthCam's marketing team, not a self-serve button. | Mkt |

### 3.5 Weather, camera health and "Jobsite Health"

| Capability | What the user gets and how it appears to work | Conf. |
| --- | --- | --- |
| Weather dashboard | Daily, weekly, monthly conditions; 7-day forecast; advisories; lightning to 25 miles; downloadable history. Hourly from forecast data, finer with EarthCam's on-site weather station. Sold as evidence for delay claims. | Doc |
| Data dashboard (camera health) | Power source, solar and battery percentages against expected output, network type, speed, signal, carrier, data plan and usage, a speed-test button, status lights. Shown to the customer. | Doc |
| Solar predictive analytics | Expected against actual solar output from location and a 72-hour forecast, with plain-language warnings. | PR |
| Jobsite Health | **Not camera health.** Three AI scores for the project (readiness, activity, stress) recomputed hourly from imagery. Formula unpublished. | PR |
| Proactive monitoring by EarthCam staff, an uptime commitment | Not found. | — |

### 3.6 AI

EarthCam says its detection is built in-house and trained on its own archive;
it publishes no accuracy figures for any model. Real-time alerts run on the
camera and need specific AI camera models; reports and material analysis run
server-side.

| Capability | What the user gets and how it appears to work | Conf. |
| --- | --- | --- |
| Object detection | Counts of equipment, vehicles, people and materials (85+ types claimed) charted by hour, day, week, month; searchable. | Doc (dashboard), PR (counts) |
| Safety alerts | Missing hard hat or vest (the only two PPE classes ever named), people at height, user-drawn exclusion zones, proximity to equipment. Can write a safety violation into Procore. | PR / Doc via Procore listing |
| Natural-language search | Version 9. Appears to search detection metadata, not the images themselves. | PR |
| Schedule overlay | Procore schedule tasks drawn over live and archive views; a photo auto-filed on each task's finish date. The "on time or late" AI verdict is unexplained. | Doc (overlay), Mkt (verdict) |
| AI connectors | From October 2026: an MCP server that hands detections, weather, alerts and image references to ChatGPT, Claude, Gemini and Copilot. EarthCam ships no chat assistant of its own. | PR |

### 3.7 Integrations

| Capability | What the user gets and how it appears to work | Conf. |
| --- | --- | --- |
| Procore | The deepest. Two marketplace apps read directly: a data connector (5,794 installs) that fills ten daily-log areas, overlays the schedule and files milestone photos; and an embedded player (557 installs). From the share dialog: RFIs, observations, change events, photos. Free with an EarthCam subscription. | Doc |
| Autodesk Build / Docs | View cameras inside Autodesk, upload images, create RFIs and issues, daily AI reports, overlay imagery on models. | Doc (short) |
| App Marketplace | Launched 19 November 2026, "50+ apps". The public page shows about 35 logos; many are file-share targets (Drive, Dropbox, SharePoint) or AI assistants over the same connector, and several are a logo with no description. | PR |
| API | Said to exist and be documented; no public documentation. | PR |
| Not found | Microsoft Teams, Slack, Oracle (Aconex, Primavera). | — |

### 3.8 Panoramas, models, 360° and security

| Capability | What the user gets and how it appears to work | Conf. |
| --- | --- | --- |
| Auto-stitched panoramas | A robotic camera sweeps the site and stitches 500 MP to 80,000 MP images, browsed on the same timeline as the archive. | Doc |
| BIM and 4D | Upload a model, align it to the camera by hand, compare image against model with transparency or a swipe. | Doc |
| VR Site Tour | A phone app and a 360° camera: place markers on a floor plan and shoot each one by hand. No walk-through video capture. | Doc |
| Drone service | A flown service delivering maps and imagery into Control Center. | Mkt |
| Security | Zone intrusion alerts on AI cameras, arm and disarm from the phone, escalation lists, strobe, siren and talk-down, thermal, licence-plate logging with gate control, trailers, and "Command Watch24" human verification with police dispatch. | PR |

### 3.9 Mobile app

One app, renamed in place from Control Center 8 to 9
([App Store](https://apps.apple.com/us/app/earthcam/id1080149848): 4.4 from 121
ratings; iPhone, iPad, Mac, Vision Pro; no TV or watch app. Google Play: 4.1,
10K+ downloads, from a search snapshot). 25 iOS releases between July and
December 2026, most labelled bug fixes; the informative ones add installer
tools, detection-zone setup and MCP support. The same app is the field
installer's tool. Reviews praise having every camera in one place, looking
back through photos and time-lapses for clients; Android complaints mention
navigation and connection problems.

### 3.10 Price and packaging

EarthCam publishes **no price**, and no price structure, for anything. What
could be established:

| Evidence | Figure | Standing |
| --- | --- | --- |
| B&H listing, Control Center 8 "Photography Documentation Software" | $1,188 a year, $594 for six months | Reseller, read from a search snapshot; old; probably the 360° tour software, not a camera plan |
| B&H listing, ConstructionCam HD with install and one month of service | $9,870 | Same standing |
| "$500–823+ a month", repeated by competitors | — | Looks like a misreading: $823 is B&H's financing instalment on the $9,870 bundle |
| US Army Corps sole-source notice, June 2026 | No amount | Official record. Renewal lines: cellular data, a software support package, "Time-Lapse Service Platinum" (an image every five minutes). Justification: only EarthCam can support EarthCam cameras |
| Boulder City, NV release, June 2026 | Camera valued at $4,500, hosting at $750 a month | EarthCam's own valuation of a tourism webcam, not construction |
| Procore marketplace | Integrations free with a subscription | Official listing |

How it is packaged, from the manual: the customer buys hardware, then buys
service per project for a fixed number of months (a self-service "reactivate
camera" form re-enrols an owned camera on a new job); upgrades, time-lapse
films, the Vault and hardware are ordered from tiles inside the product.

Competitors for calibration:

| Vendor | Published price per camera per month |
| --- | --- |
| TrueLook | $129 / $359 / $599 (hardware separate) |
| Evercam | $395 / $595 |
| OxBlue | None; its own blog gives $200–450 at the low end |
| Sensera | None current; $278 all-in quoted in 2021 |
| **NationCam** | **$79 / $229 / $349** plus hardware and optional $60 a site internet |

On this evidence live view, a stills archive with a timeline, automatic
time-lapse, share links, a mobile app, Procore and Autodesk integration, user
roles, image comparison and recorded video are **table stakes**: all four
competitors list them. AI detection and single sign-on are now mid-tier
features at TrueLook and Evercam.

## 4. What EarthCam's customers say they use

From EarthCam's own, vendor-selected case studies (Hunt Midwest, October 2026;
Fifth Third Bank, December 2025; T. Scott Construction, February 2024):

- Managers look at the imagery **daily from their desks** in place of a phone
  call or a visit; remote sites are otherwise seen every two to four weeks.
- **Looking back through the archive to check weather-delay claims** against
  the contractor's report, and for insurance and force majeure.
- The **finance chief, lenders at draw reviews, tenants and partners** are
  given a link and look for themselves.
- Recordings reviewed after **after-hours incidents**.
- A **time-lapse at completion**.
- Autodesk integration for RFIs (one customer).

Hunt Midwest describes AI search as something it is interested in for the
future. None of the three names an AI dashboard, Jobsite Health or a model
overlay as something it uses. This is weak evidence in one direction only:
three case studies chosen by the vendor, and independent reviews could not be
read.

## 5. What Overwatch does today

### 5.1 Read in code

| Area | What it does |
| --- | --- |
| Wall | Every camera the signed-in member can view in one account, sorted by location then title, paged at 1, 4, 9 or 16 tiles. An account picker appears with more than one account. Layout and account are remembered in the browser. |
| Tiles | A 320-pixel still refreshed every 60 seconds while the tab is visible. Live video starts after 400 ms of hover or from a play button, muted, at most four at once (the oldest stops when a fifth starts). A status badge (live, offline, paused, pending) polled every 30 seconds. Each tile links to the camera page. |
| Wall mode | A fixed full-viewport grid, using the browser's fullscreen when granted. |
| Member camera page | Live player with controls, fullscreen and digital zoom from 1x to 4x with pan; dewarp for multi-sensor cameras; the latest still with a refresh button; the archive as a day dropdown and a grid of thumbnails, each opening full size, each downloadable. |
| Archive | One still per active camera every 15 minutes, watermarked, in Central time. **Everything older than 14 days is deleted except the frame nearest noon each day, which is kept 365 days.** No database table; the folder tree is the index. |
| Accounts | Locations and cameras belong to an account. Members are admin or viewer; a viewer sees all cameras or a picked set. Invites are single-use links valid 7 days; no email is sent. Members are listed by an opaque user id, not a name. |
| Private cameras | A camera or a whole location can be private (set by NationCam staff only). Stream, still and archive then need a signed-in member; the public page, embed and sitemap entries disappear. |
| Elsewhere in the product | The **public** camera page has what the member page lacks: a scrubbable 24-hour strip that plays as a time-lapse at 2, 4 or 8 frames a second, current weather, forecast, satellite lightning and weather-service alerts, and an embed widget restricted to the host's licensed domain. For a private location the weather, lightning and alert endpoints answer 404, so a private customer sees none of it. |

### 5.2 Not there

Searched for on `main` and absent from both the API and the web app: video
recording of any kind, PTZ or any camera control, an email or notification
sender, a map, markup, comparison of two dates, a time-lapse file a customer
can download, share links for people without an account, a per-camera capture
interval, reports, an outbound API for customers, any third-party construction
integration, any image analysis. There is a web app manifest but no native
mobile app.

The camera-side agent in the separate `ncstreamer` repository lists SD-card
recording, camera email alerts and a home portal in its README. That was not
examined, and none of it surfaces in Overwatch.

### 5.3 What we sell against what is built

From `web-next/src/lib/constructionPricing.ts`, the live construction page:

| Sold | Plan | State on `main` |
| --- | --- | --- |
| Private live view and command center | All | Built |
| Unlimited team users | All | Built (invite links; no email, no names) |
| Site conditions: weather, lightning, alerts | All | Built for public locations only; a private location gets 404 |
| Time-lapse photo every 15 minutes | Essential | Built |
| Time-lapse photo every minute | Pro, Premium | **Not built**; the interval is one fixed 15 minutes for every camera |
| Photos kept 1 year after the project / 3 years / permanently | By plan | **Not built**; 14 days in full, then one frame a day for a year |
| 7 / 30 / 90 days of recorded video, and "forever video" at $99 | By plan | **Not built** |
| PTZ camera "moving between preset views" | Camera style | No control in the product; presets would have to be driven on the camera itself |
| Edited time-lapse film at project end | Premium | A manual service; it needs frames that current retention deletes |
| Ultra-high-resolution photo camera, a photo a minute | Camera style | The archive only reads stills from the streaming server; no upload path was found |

Whether any customer has yet been sold these plans was not established here.

## 6. Capability by capability

**Have**, **partly**, or **no**. Sizes are rough estimates for one developer
working the way this repository is normally worked, and are judgement, not
measurement. "Hardware" and "third party" mean the work cannot be finished in
code alone.

| # | Capability | EarthCam (conf.) | Overwatch | Gap size | Builds on |
| --- | --- | --- | --- | --- | --- |
| 1 | Multi-camera live wall | Security Monitor (title only); main dashboard is a project list (Doc) | **Have** | — | — |
| 2 | Projects, favourites, search across cameras | Yes (Doc) | Partly: grouped by location, account picker | Days | `lib/wall.ts` grouping |
| 3 | Map of cameras | Yes (Doc) | No | Days | `lat`/`lng` on locations; needs a map library |
| 4 | Roles and per-camera access | Admin/User/Guest at three scopes (Doc) | **Have** (admin/viewer, picked cameras) | — | — |
| 5 | Member names, emailed invitations | Yes (Doc) | Partly: links only, members shown by id | Days, plus a mail provider | Invites; the optional Logto management connection |
| 6 | Single sign-on | Azure, Okta, partner logins (Doc/PR) | No | Days when a customer asks | Logto supports enterprise connectors; not verified here |
| 7 | Archive timeline, day stepping | Yes (Doc) | Partly: day dropdown and grid; scrubber in flight | Days | `SnapshotStrip`, the uncommitted member-mode work |
| 8 | Same-time-every-day lock | Yes (Doc) | No | Days | The noon frame is already the one kept longest |
| 9 | Photos kept for the project and after | Implied project-long; period unpublished | **No: 14 days, then a frame a day** | Days of code; storage is the cost | `retention.go`; needs per-plan or per-account settings |
| 10 | Capture interval by plan | A five-minute tier exists (official record) | No: fixed 15 minutes | Days | `archive/job.go`; DAN-208 |
| 11 | Weather stamped on every photo | Yes (Doc) | No | About a week | Weather already fetched per location; needs a table of conditions per capture |
| 12 | Site conditions for private customers | Weather dashboard (Doc) | Partly: public locations only | Days | Existing weather, lightning and alert endpoints, behind the member check |
| 13 | Compare two dates | Inset "x-ray" (Doc) | No | Days | Archive frames; a slider is simpler than theirs |
| 14 | Automatic time-lapse, clip by dates, download | Yes (Doc) | Partly: in-browser playback of 24 hours on the public page only | 1–2 weeks | Archive frames; ffmpeg already runs beside the streaming server |
| 15 | Edited film at project end | Ordered in product (Doc) | Sold, manual | Process, not code | Depends on row 9 |
| 16 | Markup, logo and date overlays on a shared image | Yes (Doc) | No (download only; watermark is ours) | About a week | Lightbox and download |
| 17 | Share link for a non-member | Direct, embed, obscured public link (Doc) | No for private cameras; public cameras have the page and embed | About a week | Invite tokens and private-scope stream tokens |
| 18 | Customer-built public page with logo, delay, domains | Broadway and Glass players (Doc) | Partly: embed widget with a licensed-domain rule, for public cameras | 1–2 weeks | The embed route |
| 19 | Offline and weather alerts by email | Yes (Doc) | No | About a week, plus a mail provider | Status is already polled; alerts endpoint exists |
| 20 | Weekly progress email | Image subscription on the public player (Doc) | No | Days after row 19 | Archive |
| 21 | Recorded video with timeline and clip download | On the camera's SD card, 120 days to a year (Doc) | **No, and sold** | Weeks; storage or hardware decides it | Streaming server segments, or SD recording in `ncstreamer` |
| 22 | PTZ control and presets | Full (Doc) | **No, and sold** | Weeks per camera family; needs a path back to the camera | The `ncstreamer` portal connection for AXIS cameras |
| 23 | Camera health shown to the customer | Power, solar, signal, data use (Doc) | Partly: live/offline badge | Weeks; needs telemetry from the camera or modem | Status endpoint; `ncstreamer` |
| 24 | Reports (weather PDF/CSV, progress) | Yes (Doc) | No | 1–2 weeks after row 11 | Archive plus stored conditions |
| 25 | End-of-project export | Vault desktop program (Doc) | Per-frame download only | Days | A zip of the archive folder |
| 26 | Procore | Deep (Doc) | No | Weeks, plus Procore's partner review | Archive; daily photo push first |
| 27 | Autodesk Build | Yes (Doc) | No | Weeks, plus partner review | Same |
| 28 | Customer API and AI connectors | Claimed; MCP since October 2026 (PR) | No | 1–2 weeks for a read-only API | Member endpoints already exist |
| 29 | Native mobile app | Yes (Doc) | No; responsive web with a manifest | Weeks, plus store accounts | The web app |
| 30 | AI detection, safety alerts, search | Yes (PR), accuracy unpublished | No | Months, or a third-party model | Archive stills |
| 31 | Jobsite Health scores | Yes (PR) | No | Depends on row 30 | — |
| 32 | Gigapixel panoramas | Yes (Doc) | No; dewarp of multi-sensor cameras is a different thing | Hardware and row 22 | — |
| 33 | BIM/4D overlay, 360° tours, drone | Yes (Doc/Mkt) | No | Months, hardware, services | — |
| 34 | Security: zones, arm/disarm, plates, human monitoring | Yes (PR) | No | Hardware and a monitoring partner | — |
| 35 | Any RTSP camera, bring your own | No: EarthCam hardware only (official record) | **Have** | — | — |
| 36 | Published prices, unlimited users | No | **Have** | — | — |

## 7. Recommended order

Everything in this section is judgement. The evidence it leans on: what
customers say they use (section 4), what every competitor lists (section 3.10),
what we already sell (section 5.3), and what already exists to build on
(section 6).

### First: keep the promises already on the price list

1. **Stop deleting photos (row 9).** Until retention matches the plan, every
   day costs customers frames that cannot be recovered, and the end-of-project
   film and every archive feature below depend on them. Days of code. Storage
   needs a real number first: at an assumed 300 KB a frame, 15-minute capture
   is about 10 GB per camera per year and one-minute capture about 150 GB; the
   actual frame size was not measured.
2. **Capture interval per camera (row 10)**, so Pro's photo-a-minute is true.
   Days, once the storage question in item 1 is answered.
3. **Site conditions for private customers (row 12).** Sold on every plan and
   already built; it only needs serving to members. Days.
4. **Decide recorded video (row 21).** It is on every plan and nothing exists.
   EarthCam itself does not store video in the cloud; it records on the camera
   and fetches clips on demand. The two routes are server-side recording (ours
   to build, weeks, with storage in the order of 20 GB per camera per day at an
   assumed 2 Mbit/s) or recording on the camera with remote retrieval (depends
   on the camera and on `ncstreamer`). Until one is chosen, the honest options
   are to build the shortest version or change the page.
5. **PTZ presets (row 22).** Either a minimal "go to preset" control for the
   one camera family we sell, or wording on the page that presets are fixed at
   install. Weeks for the first; minutes for the second.

### Next: the things customers name, cheap on what we have

6. **Archive scrubber on the member page, with day stepping and a
   same-time-each-day lock (rows 7, 8).** The scrubber is already in flight.
7. **Time-lapse from the archive (row 14):** play any date range in the
   browser, then a downloadable file. This is the feature construction
   customers expect by name, every competitor has it, and it needs nothing but
   the frames.
8. **View-only share link for a private camera (row 17).** Lenders, owners and
   tenants looking for themselves is the use customers describe most
   concretely, and today they would each need an account.
9. **Weather stamped on each photo and a downloadable weather history (rows
   11, 24).** This is the delay-dispute evidence. Recording conditions at
   capture time has to start early because it cannot be backfilled from our
   own data.
10. **Email: camera offline, weather alerts, weekly progress photo, and
    invitations sent by email (rows 5, 19, 20).** One mail provider unlocks all
    four. Needs a third party chosen.
11. **Compare two dates, and an end-of-project zip (rows 13, 25).** Days each.
    The zip is also the answer to EarthCam's lock-in: their exit is a
    proprietary desktop viewer.

### Then, when a customer asks

12. **Procore photo and daily-log push (row 26).** Table stakes among the
    competitors and EarthCam's deepest integration, but it needs Procore's
    partner process and is only worth it once the archive behind it is sound.
    Autodesk after it.
13. **Markup and logo overlays (row 16), a customer-configurable public page
    (row 18), a map (row 3), single sign-on (row 6), a read-only API (row 28).**
    Each is small; none is named by customers as a reason to buy.
14. **Camera health for the customer (row 23)**, once there is telemetry to
    show.

### Park

| Item | Why |
| --- | --- |
| AI detection, safety alerts, natural-language search, Jobsite Health (rows 30, 31) | Months of work or a bought-in model; EarthCam publishes no accuracy; not named by customers in what could be read; alerts need specific cameras |
| Gigapixel panoramas (row 32) | Robotic hardware plus PTZ control we do not have |
| BIM/4D, 360° tours, drone (row 33) | Each is a separate product with hardware or field services |
| Security services (row 34) | Needs a licensed monitoring centre and security hardware |
| Native mobile app (row 29) | The web app already works on a phone; revisit when push notifications matter (after item 10) |
| AI connectors over MCP | Cheap once a read-only API exists, but there is nothing analysed to serve yet |

### What not to copy

EarthCam's first screen is a list of projects; ours is the wall. Their
comparison tool is an inset square; a plain slider is easier to use and to
build. Their pricing is by quotation, their hardware is locked to their
service, and the way out is a proprietary desktop viewer. Published prices,
any RTSP camera, unlimited users and a plain export are differences worth
keeping and saying out loud.

## 8. Open questions

- **The version 9 manual.** It appears to be reachable without a login at an
  unlinked address. It was not opened. If the owner is comfortable using it,
  it would replace the 8.95 manual as the documented source and settle what
  changed in version 9.
- **A real EarthCam quote.** No monthly service fee for a construction camera
  was found from any official source. The GSA price list exists (contract
  47QTCA24D00AC) and can probably be opened by a person in a browser from the
  [GSA eLibrary page](https://www.gsaelibrary.gsa.gov/ElibMain/contractorInfo.do?contractNumber=47QTCA24D00AC&contractorName=EARTHCAM+INC.&executeQuery=YES).
- **A demo.** The demo and tutorial videos could not be read by any tool
  used here. Someone watching "Introducing EarthCam's Control Center 9" and
  the Control Center tutorial playlist would settle what the Security Monitor
  wall and Jobsite Health look like.
- **Overwatch signed in.** Not walked through. Anything above about how it
  behaves is from code.
- **Whether any customer is on a paid construction plan today**, which
  decides how urgent section 7's first group is.
- **Frame size and stream bitrate**, to turn the storage estimates into
  numbers.

## 9. Sources

EarthCam documents and pages:

- Control Center User Manual 8.95 and Quick Guide 8.95 (links in section 2)
- [Control Center landing page](https://www.earthcam.net/visual-intelligence/control-center/)
- Press releases: [Control Center 9, 27 Mar 2025](https://www.earthcam.net/press-release/earthcam-introduces-control-center-9-saas-platform/);
  [50 new features, 7 Nov 2022](https://www.earthcam.net/press-release/earthcam-premieres-50-new-software-features-for-construction/);
  [visual asset management, 17 Feb 2022](https://www.earthcam.net/press-release/earthcam-premieres-automated-visual-asset-management-for-enterprise-clients/);
  [AI material analysis, 21 Nov 2024](https://www.earthcam.net/press-release/earthcam-debuts-worlds-first-ai-material-analysis-for-cameras/);
  [solar predictive analytics, 5 Nov 2025](https://www.earthcam.net/press-release/earthcam-launches-solar-predictive-analytics-for-continuous-camera-uptime/);
  [AI connectors, 20 Oct 2026](https://www.earthcam.net/press-release/earthcam-launches-construction-ai-connectors-delivering-pre-analyzed-jobsite-intelligence-to-chatgpt-claude-gemini-and-other-ai-platforms/);
  [App Marketplace, 19 Nov 2026](https://www.earthcam.net/press-release/earthcam-launches-app-marketplace-integrating-with-50-apps-for-construction-owners-and-contractors/);
  [Command Watch24, 19 Nov 2025](https://www.earthcam.net/press-release/earthcam-unveils-command-watch24-elevating-security-for-construction-jobsites/)
- Feature pages: [Jobsite Health](https://www.earthcam.net/visual-intelligence/jobsite-health/),
  [AI](https://www.earthcam.net/visual-intelligence/artificial-intelligence-ai/),
  [safety](https://www.earthcam.net/visual-intelligence/safety-solutions/),
  [security](https://www.earthcam.net/visual-intelligence/security/),
  [App Marketplace](https://www.earthcam.net/visual-intelligence/app-marketplace/),
  [time-lapse](https://www.earthcam.net/timelapse/),
  [panoramas](https://www.earthcam.net/panoramas/),
  [edge recording station](https://www.earthcam.net/products-solutions/evr-station/),
  [VR Site Tour FAQ](https://www.earthcam.net/faq/vr-site-tour/),
  [support](https://www.earthcam.net/support/),
  [FAQ](https://www.earthcam.net/faq/),
  [EarthCam University](https://www.earthcam.net/about-us/earthcam-university/),
  [security lessons](https://www.earthcam.net/about-us/earthcam-university/earthcam-for-security-teams/),
  [trust and security](https://www.earthcam.net/about-us/trust-and-security/)
- Spec sheets: [StreamCam 4K Robotic](https://www.earthcam.net/wp-content/uploads/2026/02/Technical-Specifications-StreamCam-4K-Robotic.pdf),
  [ConstructionCam 4K](https://www.earthcam.net/wp-content/uploads/2025/12/Technical-Specifications-ConstructionCam-4K.pdf),
  [Work Zone Cam Solstice](https://www.earthcam.net/wp-content/uploads/2026/10/Technical-Specifications-Work-Zone-Cam-Solstice.pdf)
- Case studies: [Hunt Midwest](https://www.earthcam.net/resources/articles/more-than-a-live-feed-how-construction-cameras-create-a-visual-record-of-the-jobsite/),
  [Fifth Third Bank](https://www.earthcam.net/resources/success-stories/how-jobsite-cameras-help-fifth-third-bank-improve-oversight-and-efficiency/),
  [T. Scott Construction](https://www.earthcam.net/resources/articles/5-tips-from-a-contractor-how-to-get-the-right-construction-camera-for-every-jobsite.php)

Third parties:

- Procore marketplace: [EarthCam](https://marketplace.procore.com/apps/earthcam),
  [EarthCam Embedded](https://marketplace.procore.com/apps/earthcam-embedded)
- [Autodesk partner listing](https://www.autodesk.com/integrations/partner/earthcam)
- [App Store listing](https://apps.apple.com/us/app/earthcam/id1080149848),
  [Google Play listing](https://play.google.com/store/apps/details?id=com.earthcam.controlcentereight)
- [ENR, 22 May 2025](https://www.enr.com/articles/60784-earthcam-boosts-ai-collects-data-in-user-dashboards)
- [US Army Corps sole-source notice](https://sam.gov/workspace/contract/opp/a95f67ba5c1a4cf885dc40d4284a1fb9/view), read through a mirror
- [Boulder City release](https://www.bcnv.org/m/newsflash/Home/Detail/515)
- B&H listings ([software](https://www.bhphotovideo.com/c/product/1366800-REG/earthcam_ecss99109_photography_documentation_software_12.html),
  [camera bundle](https://www.bhphotovideo.com/c/product/1366795-REG/earthcam_eccs01133_constructioncam_hd_with_1.html)), read from search snapshots only
- Competitor pricing: [TrueLook](https://www.truelook.com/pricing),
  [Evercam](https://www.evercam.com/pricing-calculator),
  [OxBlue](https://www.oxblue.com/pricing)

NationCam: `AGENTS.md` and the files named in section 2, at `f7ab6f1`.
