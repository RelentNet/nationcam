-- NationCam — App Database Schema

-- ────────────────────────────────────────────────
-- Functions
-- ────────────────────────────────────────────────

CREATE OR REPLACE FUNCTION generate_slug(input TEXT) RETURNS TEXT AS $$
BEGIN
  RETURN lower(regexp_replace(regexp_replace(trim(input), '[^a-zA-Z0-9\s-]', '', 'g'), '\s+', '-', 'g'));
END;
$$ LANGUAGE plpgsql IMMUTABLE;

CREATE OR REPLACE FUNCTION set_slug_from_name() RETURNS TRIGGER AS $$
BEGIN
  IF NEW.slug IS NULL OR NEW.slug = '' THEN
    NEW.slug := generate_slug(NEW.name);
  END IF;
  RETURN NEW;
END;
$$ LANGUAGE plpgsql;

-- Videos use `title` rather than `name`, and their slugs must be unique within
-- (state_id, sublocation_id) so /locations/{state}/{sublocation}/{camera} resolves
-- to exactly one row. Duplicate titles get a -2, -3, … suffix instead of erroring.
-- ponytail: the EXISTS loop is not concurrency-safe — two simultaneous inserts of the
-- same title in the same sublocation can pick the same suffix, and the unique index
-- below rejects the loser. Writes are admin-only and rare; add an advisory lock if
-- camera creation ever becomes automated/bulk.
CREATE OR REPLACE FUNCTION set_video_slug() RETURNS TRIGGER AS $$
DECLARE
  base TEXT;
  n    INT := 1;
BEGIN
  IF NEW.slug IS NULL OR NEW.slug = '' THEN
    base := generate_slug(NEW.title);
    IF base = '' THEN
      base := 'camera';
    END IF;
    NEW.slug := base;
    WHILE EXISTS (
      SELECT 1 FROM videos
      WHERE slug = NEW.slug
        AND state_id = NEW.state_id
        AND sublocation_id IS NOT DISTINCT FROM NEW.sublocation_id
        AND video_id IS DISTINCT FROM NEW.video_id
    ) LOOP
      n := n + 1;
      NEW.slug := base || '-' || n;
    END LOOP;
  END IF;
  RETURN NEW;
END;
$$ LANGUAGE plpgsql;

CREATE OR REPLACE FUNCTION set_updated_at() RETURNS TRIGGER AS $$
BEGIN
  NEW.updated_at := now();
  RETURN NEW;
END;
$$ LANGUAGE plpgsql;

-- ────────────────────────────────────────────────
-- Tables
-- ────────────────────────────────────────────────

CREATE TABLE IF NOT EXISTS states (
  state_id    SERIAL PRIMARY KEY,
  name        TEXT NOT NULL UNIQUE,
  description TEXT NOT NULL DEFAULT '',
  slug        TEXT NOT NULL DEFAULT '',
  created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS sublocations (
  sublocation_id SERIAL PRIMARY KEY,
  name           TEXT NOT NULL,
  description    TEXT NOT NULL DEFAULT '',
  state_id       INTEGER NOT NULL REFERENCES states(state_id) ON DELETE CASCADE,
  slug           TEXT NOT NULL DEFAULT '',
  created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
  UNIQUE(state_id, slug)
);

CREATE TABLE IF NOT EXISTS videos (
  video_id       SERIAL PRIMARY KEY,
  title          TEXT NOT NULL,
  src            TEXT NOT NULL,
  type           TEXT NOT NULL DEFAULT 'application/x-mpegURL',
  state_id       INTEGER NOT NULL REFERENCES states(state_id) ON DELETE CASCADE,
  sublocation_id INTEGER REFERENCES sublocations(sublocation_id) ON DELETE SET NULL,
  status         TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('pending', 'active', 'inactive', 'paused', 'rejected')),
  created_by     TEXT NOT NULL DEFAULT '',
  created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at     TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- ────────────────────────────────────────────────
-- Column additions
--
-- CREATE TABLE IF NOT EXISTS is a no-op against an existing table, so columns
-- added after the first production deploy live here instead. Every statement is
-- idempotent and non-destructive — nothing is ever dropped or recreated.
-- ────────────────────────────────────────────────

ALTER TABLE videos ADD COLUMN IF NOT EXISTS slug TEXT NOT NULL DEFAULT '';
ALTER TABLE videos ADD COLUMN IF NOT EXISTS view_count BIGINT NOT NULL DEFAULT 0;

-- Per-location branding (hero banner, round logo, sponsor button). Both states
-- and sublocations carry the same five fields; empty means "use the site default"
-- (the frontend falls back to /videos/nc_default_hero.webm and
-- /logos/nc_default_logo.webp). hero_kind is 'image' (uploaded) or 'video' (a
-- pasted 3rd-party URL). URLs are validated in the API before write.
ALTER TABLE states ADD COLUMN IF NOT EXISTS hero_url     TEXT NOT NULL DEFAULT '';
ALTER TABLE states ADD COLUMN IF NOT EXISTS hero_kind    TEXT NOT NULL DEFAULT 'video';
ALTER TABLE states ADD COLUMN IF NOT EXISTS logo_url     TEXT NOT NULL DEFAULT '';
ALTER TABLE states ADD COLUMN IF NOT EXISTS sponsor_url  TEXT NOT NULL DEFAULT '';
ALTER TABLE states ADD COLUMN IF NOT EXISTS sponsor_link TEXT NOT NULL DEFAULT '';

ALTER TABLE sublocations ADD COLUMN IF NOT EXISTS hero_url     TEXT NOT NULL DEFAULT '';
ALTER TABLE sublocations ADD COLUMN IF NOT EXISTS hero_kind    TEXT NOT NULL DEFAULT 'video';
ALTER TABLE sublocations ADD COLUMN IF NOT EXISTS logo_url     TEXT NOT NULL DEFAULT '';
ALTER TABLE sublocations ADD COLUMN IF NOT EXISTS sponsor_url  TEXT NOT NULL DEFAULT '';
ALTER TABLE sublocations ADD COLUMN IF NOT EXISTS sponsor_link TEXT NOT NULL DEFAULT '';

-- Editorial "About this location / camera" copy, written in the dashboard and
-- rendered on the public state, sublocation and camera pages. Light markdown:
-- '## ' headings, blank-line-separated paragraphs, '- ' bullets. Empty means the
-- page renders no About section at all. Length-capped in the API before write.
ALTER TABLE states ADD COLUMN IF NOT EXISTS about TEXT NOT NULL DEFAULT '';
ALTER TABLE sublocations ADD COLUMN IF NOT EXISTS about TEXT NOT NULL DEFAULT '';
ALTER TABLE videos ADD COLUMN IF NOT EXISTS about TEXT NOT NULL DEFAULT '';

-- A state with a camera confirmed but not yet live. Set in the dashboard; it only
-- promotes the state on /locations (a prominent card instead of a coming-soon
-- pill) and softens the state page's empty-state copy.
ALTER TABLE states ADD COLUMN IF NOT EXISTS upcoming BOOLEAN NOT NULL DEFAULT FALSE;

-- A wordmark that replaces the hero's text title when set (the sponsor image
-- is a separate, optional "Sponsored by" credit).
ALTER TABLE states ADD COLUMN IF NOT EXISTS title_url TEXT NOT NULL DEFAULT '';
ALTER TABLE sublocations ADD COLUMN IF NOT EXISTS title_url TEXT NOT NULL DEFAULT '';

-- Official tourism site for the area, shown as a pill at the top of the hero.
-- A sublocation with an empty tourism_url inherits its state's.
ALTER TABLE states       ADD COLUMN IF NOT EXISTS tourism_name TEXT NOT NULL DEFAULT '';
ALTER TABLE states       ADD COLUMN IF NOT EXISTS tourism_url  TEXT NOT NULL DEFAULT '';
ALTER TABLE sublocations ADD COLUMN IF NOT EXISTS tourism_name TEXT NOT NULL DEFAULT '';
ALTER TABLE sublocations ADD COLUMN IF NOT EXISTS tourism_url  TEXT NOT NULL DEFAULT '';

-- Host and visit details for a sublocation. lat/lng drive the "Right now"
-- weather panel (fetched server-side from Open-Meteo, which also supplies the
-- timezone, so none is stored). host_* and address feed the "Plan a visit" card
-- and the hosted-by row; empty / NULL means the page renders neither.
ALTER TABLE sublocations ADD COLUMN IF NOT EXISTS lat        DOUBLE PRECISION;
ALTER TABLE sublocations ADD COLUMN IF NOT EXISTS lng        DOUBLE PRECISION;
ALTER TABLE sublocations ADD COLUMN IF NOT EXISTS host_name  TEXT NOT NULL DEFAULT '';
ALTER TABLE sublocations ADD COLUMN IF NOT EXISTS host_url   TEXT NOT NULL DEFAULT '';
ALTER TABLE sublocations ADD COLUMN IF NOT EXISTS host_since DATE;
ALTER TABLE sublocations ADD COLUMN IF NOT EXISTS address    TEXT NOT NULL DEFAULT '';

-- Per-sublocation override for which NOAA tide station and USGS river gauge the
-- conditions page uses, instead of always taking the nearest one — the nearest
-- pick can be on the wrong body of water (DAN-28: a Mississippi River levee
-- camera picking up a lake tide station and a lake river gauge, both merely
-- within the distance limits). NULL/empty means "no opinion, use the nearest
-- lookup"; the sentinel value 'none' disables that source for the sublocation
-- entirely rather than pinning it to a station/gauge.
ALTER TABLE sublocations ADD COLUMN IF NOT EXISTS noaa_station_id TEXT;
ALTER TABLE sublocations ADD COLUMN IF NOT EXISTS usgs_site_id    TEXT;

-- Owner accounts and review (DAN-39). Any signed-in user can add their own
-- sublocations and cameras; both enter review and stay invisible to public
-- endpoints until an admin approves them.
--
--   videos.status:       pending → active ⇄ paused; pending/active/paused → rejected
--                        ('inactive' is the pre-existing admin-only switch-off)
--   sublocations.status: pending → approved | rejected
--
-- owner_id is the Logto `sub` of the account that created the row; '' marks
-- the admin-owned legacy rows. stream_id is the Restreamer process UUID when
-- the API created the ingest itself (NULL for externally hosted HLS), so
-- pause/resume/reject/delete can drive the process. review_note is the
-- admin's reason on reject, shown to the owner. Existing rows stay valid:
-- videos keep their status and sublocations default to 'approved'.
--
-- Postgres has no ADD CONSTRAINT IF NOT EXISTS, so the widened status CHECK
-- is re-asserted with drop-then-add (same pattern as ads_type_check). Both
-- tables are small; the re-validation on every startup is free.
ALTER TABLE videos ADD COLUMN IF NOT EXISTS owner_id    TEXT NOT NULL DEFAULT '';
ALTER TABLE videos ADD COLUMN IF NOT EXISTS stream_id   TEXT;
ALTER TABLE videos ADD COLUMN IF NOT EXISTS review_note TEXT NOT NULL DEFAULT '';
ALTER TABLE videos DROP CONSTRAINT IF EXISTS videos_status_check;
ALTER TABLE videos ADD CONSTRAINT videos_status_check
  CHECK (status IN ('pending', 'active', 'inactive', 'paused', 'rejected'));

ALTER TABLE sublocations ADD COLUMN IF NOT EXISTS status      TEXT NOT NULL DEFAULT 'approved';
ALTER TABLE sublocations ADD COLUMN IF NOT EXISTS owner_id    TEXT NOT NULL DEFAULT '';
ALTER TABLE sublocations ADD COLUMN IF NOT EXISTS review_note TEXT NOT NULL DEFAULT '';
ALTER TABLE sublocations DROP CONSTRAINT IF EXISTS sublocations_status_check;
ALTER TABLE sublocations ADD CONSTRAINT sublocations_status_check
  CHECK (status IN ('pending', 'approved', 'rejected'));

-- Private cameras (DAN-205). visibility is 'public' (the default, so every
-- existing row stays public) or 'private'. A camera is publicly visible only
-- when its own visibility AND its sublocation's (if any) are 'public': a
-- private location hides itself and every camera in it. Private cameras are
-- watchable only through the authenticated routes (CanViewCamera). Only
-- NationCam admins change it. Same drop-then-add CHECK pattern as above.
ALTER TABLE videos       ADD COLUMN IF NOT EXISTS visibility TEXT NOT NULL DEFAULT 'public';
ALTER TABLE sublocations ADD COLUMN IF NOT EXISTS visibility TEXT NOT NULL DEFAULT 'public';
ALTER TABLE videos DROP CONSTRAINT IF EXISTS videos_visibility_check;
ALTER TABLE videos ADD CONSTRAINT videos_visibility_check
  CHECK (visibility IN ('public', 'private'));
ALTER TABLE sublocations DROP CONSTRAINT IF EXISTS sublocations_visibility_check;
ALTER TABLE sublocations ADD CONSTRAINT sublocations_visibility_check
  CHECK (visibility IN ('public', 'private'));

-- Camera projection (DAN-567): how a multi-sensor camera's frame is dewarped,
-- e.g. {"profile":"axis-p3807-pve","tilt":-45}. NULL = no dewarp (every
-- existing row). The shape is validated by internal/dewarp, not by Postgres.
ALTER TABLE videos ADD COLUMN IF NOT EXISTS projection JSONB;

-- Still source: where a still picture is read from for a camera that is not
-- on the streaming server (an external HLS stream has no still beside it).
-- An https address of a JPEG the camera's publisher refreshes. '' = none
-- (every existing row). A camera on the streaming server ignores it.
ALTER TABLE videos ADD COLUMN IF NOT EXISTS still_src TEXT NOT NULL DEFAULT '';

-- ────────────────────────────────────────────────
-- Indexes
-- ────────────────────────────────────────────────

CREATE UNIQUE INDEX IF NOT EXISTS idx_states_slug ON states(slug);
CREATE INDEX IF NOT EXISTS idx_sublocations_state_id ON sublocations(state_id);
CREATE INDEX IF NOT EXISTS idx_videos_state_id ON videos(state_id);
CREATE INDEX IF NOT EXISTS idx_videos_sublocation_id ON videos(sublocation_id);
CREATE INDEX IF NOT EXISTS idx_videos_status ON videos(status);
CREATE INDEX IF NOT EXISTS idx_videos_owner_id ON videos(owner_id);
CREATE INDEX IF NOT EXISTS idx_sublocations_status ON sublocations(status);
CREATE INDEX IF NOT EXISTS idx_sublocations_owner_id ON sublocations(owner_id);

-- ────────────────────────────────────────────────
-- Ads
--
-- Self-contained section (tables + indexes + trigger together) so it drops in
-- without interleaving with the sections above, which other in-flight schema
-- work is editing. Everything here is CREATE ... IF NOT EXISTS / OR REPLACE, so
-- a restart against a database that already has these tables is a no-op.
-- ────────────────────────────────────────────────

-- Ad inventory. Scope is whichever of the three nullable FKs is set:
--   video_id       → this one camera
--   sublocation_id → every camera in that sublocation
--   state_id       → every camera in that state
--   all NULL       → global / house ad
-- At most one may be set. The resolver takes the most specific scope that has
-- any eligible ad and picks among that scope's ads by weight.
CREATE TABLE IF NOT EXISTS ads (
  ad_id          SERIAL PRIMARY KEY,
  name           TEXT NOT NULL,
  video_url      TEXT NOT NULL,
  click_url      TEXT NOT NULL DEFAULT '',
  weight         INTEGER NOT NULL DEFAULT 1 CHECK (weight > 0),
  starts_at      TIMESTAMPTZ,
  ends_at        TIMESTAMPTZ,
  enabled        BOOLEAN NOT NULL DEFAULT TRUE,
  state_id       INTEGER REFERENCES states(state_id) ON DELETE CASCADE,
  sublocation_id INTEGER REFERENCES sublocations(sublocation_id) ON DELETE CASCADE,
  video_id       INTEGER REFERENCES videos(video_id) ON DELETE CASCADE,
  created_by     TEXT NOT NULL DEFAULT '',
  created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
  CONSTRAINT ads_single_scope CHECK (num_nonnulls(state_id, sublocation_id, video_id) <= 1)
);

-- One durable row per delivered impression or click — never buffered, never
-- sampled. These counts bill advertisers, unlike videos.view_count which is a
-- deliberately approximate Redis-buffered page counter. video_id records which
-- camera the ad ran on, so "how many times did ad X run on camera Y last month"
-- is a single indexed query.
--
-- ad_id is ON DELETE RESTRICT on purpose: deleting an ad must not silently erase
-- what an advertiser was billed for. Ads that have run can only be disabled.
CREATE TABLE IF NOT EXISTS ad_impressions (
  impression_id BIGSERIAL PRIMARY KEY,
  ad_id         INTEGER NOT NULL REFERENCES ads(ad_id) ON DELETE RESTRICT,
  video_id      INTEGER REFERENCES videos(video_id) ON DELETE SET NULL,
  kind          TEXT NOT NULL DEFAULT 'impression' CHECK (kind IN ('impression', 'click')),
  created_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_ads_video_id ON ads(video_id);
CREATE INDEX IF NOT EXISTS idx_ads_sublocation_id ON ads(sublocation_id);
CREATE INDEX IF NOT EXISTS idx_ads_state_id ON ads(state_id);
CREATE INDEX IF NOT EXISTS idx_ad_impressions_report ON ad_impressions(ad_id, video_id, created_at);

CREATE OR REPLACE TRIGGER trg_ads_updated
  BEFORE UPDATE ON ads
  FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- P3b: one ads table, two creative types. `type` discriminates a video pre-roll
-- from a banner whose creative is an admin-authored HTML/JS snippet (AdSense-style
-- paste). Banners share the same scope columns and most-specific-wins ladder as
-- video. `is_override` is the top rung: an enabled, in-window override beats the
-- whole ladder for its type (someone renting all inventory).
--
-- Idempotent + non-destructive against the live table: type defaults to
-- 'preroll_video', so every existing (all-video) row is classified correctly with
-- no backfill. video_url keeps NOT NULL but gains a '' default so banner rows —
-- which have no video — satisfy it; the ads_type_fields CHECK then guarantees a
-- pre-roll row actually carries a video_url and a banner row carries html_code and
-- a real placement slot.
ALTER TABLE ads ADD COLUMN IF NOT EXISTS type        TEXT NOT NULL DEFAULT 'preroll_video';
ALTER TABLE ads ADD COLUMN IF NOT EXISTS html_code   TEXT NOT NULL DEFAULT '';
ALTER TABLE ads ADD COLUMN IF NOT EXISTS placement   TEXT NOT NULL DEFAULT '';
ALTER TABLE ads ADD COLUMN IF NOT EXISTS is_override BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE ads ALTER COLUMN video_url SET DEFAULT '';

-- Postgres has no ADD CONSTRAINT IF NOT EXISTS, so re-assert with drop-then-add.
-- ponytail: this re-validates the ads table on every startup; ads is tiny and
-- write-rare so a full scan is free. If ads ever grows large, gate each ADD behind
-- a pg_constraint lookup so it runs once.
ALTER TABLE ads DROP CONSTRAINT IF EXISTS ads_type_check;
ALTER TABLE ads ADD CONSTRAINT ads_type_check CHECK (type IN ('preroll_video', 'banner_html'));
ALTER TABLE ads DROP CONSTRAINT IF EXISTS ads_type_fields;
ALTER TABLE ads ADD CONSTRAINT ads_type_fields CHECK (
  (type = 'preroll_video' AND video_url <> '')
  OR (type = 'banner_html' AND html_code <> '' AND placement IN ('left', 'right', 'mobile'))
);

CREATE INDEX IF NOT EXISTS idx_ads_type ON ads(type);
CREATE INDEX IF NOT EXISTS idx_ads_override ON ads(is_override) WHERE is_override;

-- ────────────────────────────────────────────────
-- Submissions
--
-- Contact / "Add Your Camera" form submissions. Self-contained (table + index)
-- and CREATE ... IF NOT EXISTS, so a restart against a database that already has
-- it is a no-op. The public POST /submissions endpoint writes here; the dashboard
-- reads it. `message` is the free-text body — the camera-application form packs
-- its structured fields (cameras, internet, address, timeline) into it client-side
-- so this stays one generic contact table. Stored as data only and rendered as
-- plain text; nothing here is ever executed.
-- ────────────────────────────────────────────────

CREATE TABLE IF NOT EXISTS submissions (
  submission_id BIGSERIAL PRIMARY KEY,
  name          TEXT NOT NULL,
  email         TEXT NOT NULL,
  message       TEXT NOT NULL,
  kind          TEXT NOT NULL DEFAULT 'contact',
  handled       BOOLEAN NOT NULL DEFAULT FALSE,
  created_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_submissions_created_at ON submissions(created_at DESC);

-- DAN-226: every answer from the three public forms (construction quote, free
-- camera, contact) is stored as its own field. The common ones are typed
-- columns; the per-form answers live in `details`, a flat JSON object of
-- human-readable labels. `message` still carries the readable summary. Old rows
-- keep the empty defaults. (These sit here rather than in "Column additions"
-- because that section runs before this table exists on a fresh database.)
ALTER TABLE submissions ADD COLUMN IF NOT EXISTS company    TEXT NOT NULL DEFAULT '';
ALTER TABLE submissions ADD COLUMN IF NOT EXISTS phone      TEXT NOT NULL DEFAULT '';
ALTER TABLE submissions ADD COLUMN IF NOT EXISTS site_city  TEXT NOT NULL DEFAULT '';
ALTER TABLE submissions ADD COLUMN IF NOT EXISTS site_state TEXT NOT NULL DEFAULT '';
ALTER TABLE submissions ADD COLUMN IF NOT EXISTS details    JSONB NOT NULL DEFAULT '{}'::jsonb;

CREATE INDEX IF NOT EXISTS idx_submissions_kind_created_at ON submissions(kind, created_at DESC);

-- ────────────────────────────────────────────────
-- Field notes (posts) — DAN-25
--
-- A lightweight blog written in the dashboard, published at /notes. Each post
-- is optionally attached to one state, sublocation, or camera (the same
-- "at most one of three" scope CHECK as ads) so a related-notes block can show
-- it on that page; all three NULL is an unscoped post, visible only at /notes.
-- Self-contained (function + table + index + trigger) so it drops in without
-- interleaving with the sections above; everything here is
-- CREATE ... IF NOT EXISTS / OR REPLACE, so a restart against a database that
-- already has it is a no-op.
-- ────────────────────────────────────────────────

-- Posts use `title` rather than `name`, and the slug is unique across the
-- whole table (there is no per-scope partitioning the way videos have). Same
-- dedup-by-suffix approach and the same concurrency caveat as set_video_slug:
-- writes are admin-only and rare.
CREATE OR REPLACE FUNCTION set_post_slug() RETURNS TRIGGER AS $$
DECLARE
  base TEXT;
  n    INT := 1;
BEGIN
  IF NEW.slug IS NULL OR NEW.slug = '' THEN
    base := generate_slug(NEW.title);
    IF base = '' THEN
      base := 'post';
    END IF;
    NEW.slug := base;
    WHILE EXISTS (
      SELECT 1 FROM posts
      WHERE slug = NEW.slug
        AND post_id IS DISTINCT FROM NEW.post_id
    ) LOOP
      n := n + 1;
      NEW.slug := base || '-' || n;
    END LOOP;
  END IF;
  RETURN NEW;
END;
$$ LANGUAGE plpgsql;

CREATE TABLE IF NOT EXISTS posts (
  post_id        SERIAL PRIMARY KEY,
  title          TEXT NOT NULL,
  slug           TEXT NOT NULL DEFAULT '',
  body_md        TEXT NOT NULL DEFAULT '',
  excerpt        TEXT NOT NULL DEFAULT '',
  cover_url      TEXT NOT NULL DEFAULT '',
  state_id       INTEGER REFERENCES states(state_id) ON DELETE SET NULL,
  sublocation_id INTEGER REFERENCES sublocations(sublocation_id) ON DELETE SET NULL,
  video_id       INTEGER REFERENCES videos(video_id) ON DELETE SET NULL,
  status         TEXT NOT NULL DEFAULT 'draft' CHECK (status IN ('draft', 'published')),
  published_at   TIMESTAMPTZ,
  created_by     TEXT NOT NULL DEFAULT '',
  created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
  CONSTRAINT posts_single_scope CHECK (num_nonnulls(state_id, sublocation_id, video_id) <= 1)
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_posts_slug ON posts(slug);
CREATE INDEX IF NOT EXISTS idx_posts_state_id ON posts(state_id);
CREATE INDEX IF NOT EXISTS idx_posts_sublocation_id ON posts(sublocation_id);
CREATE INDEX IF NOT EXISTS idx_posts_video_id ON posts(video_id);
-- Backs both "published, newest first" (the public list) and "is this post
-- live" checks in one shape.
CREATE INDEX IF NOT EXISTS idx_posts_status_published ON posts(status, published_at DESC);

CREATE OR REPLACE TRIGGER trg_posts_slug
  BEFORE INSERT OR UPDATE ON posts
  FOR EACH ROW EXECUTE FUNCTION set_post_slug();

CREATE OR REPLACE TRIGGER trg_posts_updated
  BEFORE UPDATE ON posts
  FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- ────────────────────────────────────────────────
-- Events — DAN-27
--
-- Hosts' events (tournaments, rodeos, festivals) shown on the cameras that
-- can watch them and on the sitewide /events page. Unlike ads/posts, the
-- attachment is not "at most one of three": sublocation_id is required (an
-- event always belongs to one place) and video_id is an optional, additional
-- "watch here" pointer to a specific camera in that sublocation — the API
-- rejects a video_id that doesn't belong to the chosen sublocation_id rather
-- than enforcing it here, since that check needs a join. Times are stored as
-- timestamptz and rendered in the viewer's local time by the frontend.
-- Self-contained (table + indexes + trigger) so it drops in without
-- interleaving with the sections above; everything here is
-- CREATE ... IF NOT EXISTS / OR REPLACE, so a restart against a database that
-- already has it is a no-op.
-- ────────────────────────────────────────────────

CREATE TABLE IF NOT EXISTS events (
  event_id       SERIAL PRIMARY KEY,
  title          TEXT NOT NULL,
  description_md TEXT NOT NULL DEFAULT '',
  starts_at      TIMESTAMPTZ NOT NULL,
  ends_at        TIMESTAMPTZ,
  url            TEXT,
  sublocation_id INTEGER NOT NULL REFERENCES sublocations(sublocation_id) ON DELETE CASCADE,
  video_id       INTEGER REFERENCES videos(video_id) ON DELETE SET NULL,
  created_by     TEXT NOT NULL DEFAULT '',
  created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at     TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_events_sublocation_id ON events(sublocation_id);
CREATE INDEX IF NOT EXISTS idx_events_video_id ON events(video_id);
-- Backs "upcoming, soonest first" on all three listings (sitewide, by
-- sublocation, by camera) and "newest first" on the admin listing.
CREATE INDEX IF NOT EXISTS idx_events_starts_at ON events(starts_at);

CREATE OR REPLACE TRIGGER trg_events_updated
  BEFORE UPDATE ON events
  FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- ────────────────────────────────────────────────
-- Audio stations — DAN-47
--
-- Admin-managed radio stations for the player's Audio picker, merged with the
-- AzuraCast station list (DB rows first, then AzuraCast) at GET /audio/stations.
-- Unlike AzuraCast stations, any http(s) stream URL is allowed. Scope is
-- optional and single-level (state OR sublocation, never a specific camera) —
-- NULL/NULL is sitewide. sort_order is admin-controlled manual ordering within
-- a scope. Self-contained (table + index + trigger) so it drops in without
-- interleaving with the sections above; everything here is
-- CREATE ... IF NOT EXISTS / OR REPLACE, so a restart against a database that
-- already has it is a no-op.
-- ────────────────────────────────────────────────

CREATE TABLE IF NOT EXISTS audio_stations (
  audio_station_id SERIAL PRIMARY KEY,
  name              TEXT NOT NULL,
  stream_url        TEXT NOT NULL,
  enabled           BOOLEAN NOT NULL DEFAULT TRUE,
  sort_order        INTEGER NOT NULL DEFAULT 0,
  state_id          INTEGER REFERENCES states(state_id) ON DELETE CASCADE,
  sublocation_id    INTEGER REFERENCES sublocations(sublocation_id) ON DELETE CASCADE,
  created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
  CONSTRAINT audio_stations_single_scope CHECK (num_nonnulls(state_id, sublocation_id) <= 1)
);

CREATE INDEX IF NOT EXISTS idx_audio_stations_state_id ON audio_stations(state_id);
CREATE INDEX IF NOT EXISTS idx_audio_stations_sublocation_id ON audio_stations(sublocation_id);

CREATE OR REPLACE TRIGGER trg_audio_stations_updated
  BEFORE UPDATE ON audio_stations
  FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- ────────────────────────────────────────────────
-- Triggers
-- ────────────────────────────────────────────────

CREATE OR REPLACE TRIGGER trg_states_slug
  BEFORE INSERT OR UPDATE ON states
  FOR EACH ROW EXECUTE FUNCTION set_slug_from_name();

CREATE OR REPLACE TRIGGER trg_states_updated
  BEFORE UPDATE ON states
  FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE OR REPLACE TRIGGER trg_sublocations_slug
  BEFORE INSERT OR UPDATE ON sublocations
  FOR EACH ROW EXECUTE FUNCTION set_slug_from_name();

CREATE OR REPLACE TRIGGER trg_sublocations_updated
  BEFORE UPDATE ON sublocations
  FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE OR REPLACE TRIGGER trg_videos_slug
  BEFORE INSERT OR UPDATE ON videos
  FOR EACH ROW EXECUTE FUNCTION set_video_slug();

CREATE OR REPLACE TRIGGER trg_videos_updated
  BEFORE UPDATE ON videos
  FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- ────────────────────────────────────────────────
-- Backfills
--
-- Runs after the triggers exist so the UPDATE below fires trg_videos_slug and
-- reuses its dedup logic. Matches no rows once every video has a slug, so it is
-- a no-op on subsequent startups.
-- ────────────────────────────────────────────────

UPDATE videos SET slug = '' WHERE slug = '';

-- Unique per (state_id, sublocation_id, slug). NULLS NOT DISTINCT (PG 15+) makes
-- the sublocation-less rows of a state compare equal instead of always-unique.
-- Created after the backfill so it never sees duplicate slugs.
CREATE UNIQUE INDEX IF NOT EXISTS idx_videos_slug_scope
  ON videos (state_id, sublocation_id, slug) NULLS NOT DISTINCT;

-- ────────────────────────────────────────────────
-- Accounts and members — DAN-381
--
-- A location (sublocation) and a camera (video) belong to an account, not to
-- a single Logto user. An account has members: 'admin' (manages the account's
-- locations, cameras, members and invites; always sees every camera) or
-- 'viewer'. A viewer with all_cameras sees every camera of the account,
-- including ones added later; a restricted viewer (all_cameras = FALSE) sees
-- only the cameras picked for them in account_member_videos. Members join
-- through single-use invite links (account_invites) that carry the role and
-- the camera selection; only a SHA-256 hash of the token is stored.
--
-- Migration from single owners: every distinct non-empty owner_id gets one
-- personal account (personal_owner_id = that sub) with an admin membership,
-- and its rows get that account_id. owner_id is never dropped or rewritten,
-- so rolling back is redeploying the previous image; admin-owned rows
-- (owner_id '') get no account. Self-contained and idempotent — it runs on
-- every API boot: tables/columns/indexes are IF NOT EXISTS, the account
-- insert is ON CONFLICT DO NOTHING (and only a freshly created personal
-- account gets its admin membership, so a removed member is never
-- resurrected), and the account_id backfill only touches rows still NULL —
-- which also picks up rows the previous image wrote after a rollback.
-- ────────────────────────────────────────────────

CREATE TABLE IF NOT EXISTS accounts (
  account_id        SERIAL PRIMARY KEY,
  name              TEXT NOT NULL,
  -- The Logto sub whose personal account this is; NULL for a shared account.
  personal_owner_id TEXT UNIQUE CHECK (personal_owner_id <> ''),
  created_by        TEXT NOT NULL DEFAULT '',
  created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at        TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS account_members (
  account_id  INTEGER NOT NULL REFERENCES accounts(account_id) ON DELETE CASCADE,
  user_id     TEXT NOT NULL CHECK (user_id <> ''),
  role        TEXT NOT NULL CHECK (role IN ('admin', 'viewer')),
  all_cameras BOOLEAN NOT NULL DEFAULT TRUE,
  created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
  PRIMARY KEY (account_id, user_id),
  -- Admins always see every camera; only a viewer can be restricted.
  CONSTRAINT account_members_admin_all CHECK (role <> 'admin' OR all_cameras)
);

CREATE INDEX IF NOT EXISTS idx_account_members_user_id ON account_members(user_id);

-- The picked cameras of a restricted viewer. Removing the member or the
-- camera removes the pick.
CREATE TABLE IF NOT EXISTS account_member_videos (
  account_id INTEGER NOT NULL,
  user_id    TEXT NOT NULL,
  video_id   INTEGER NOT NULL REFERENCES videos(video_id) ON DELETE CASCADE,
  PRIMARY KEY (account_id, user_id, video_id),
  FOREIGN KEY (account_id, user_id) REFERENCES account_members(account_id, user_id) ON DELETE CASCADE
);

CREATE INDEX IF NOT EXISTS idx_account_member_videos_video_id ON account_member_videos(video_id);

CREATE TABLE IF NOT EXISTS account_invites (
  invite_id   SERIAL PRIMARY KEY,
  account_id  INTEGER NOT NULL REFERENCES accounts(account_id) ON DELETE CASCADE,
  -- Hex SHA-256 of the token; the token itself is shown once and never stored.
  token_hash  TEXT NOT NULL UNIQUE,
  role        TEXT NOT NULL CHECK (role IN ('admin', 'viewer')),
  all_cameras BOOLEAN NOT NULL DEFAULT TRUE,
  video_ids   INTEGER[] NOT NULL DEFAULT '{}',
  created_by  TEXT NOT NULL DEFAULT '',
  expires_at  TIMESTAMPTZ NOT NULL,
  accepted_by TEXT,
  accepted_at TIMESTAMPTZ,
  created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
  CONSTRAINT account_invites_admin_all CHECK (role <> 'admin' OR all_cameras)
);

CREATE INDEX IF NOT EXISTS idx_account_invites_account_id ON account_invites(account_id);

ALTER TABLE sublocations ADD COLUMN IF NOT EXISTS account_id INTEGER REFERENCES accounts(account_id) ON DELETE SET NULL;
ALTER TABLE videos       ADD COLUMN IF NOT EXISTS account_id INTEGER REFERENCES accounts(account_id) ON DELETE SET NULL;
CREATE INDEX IF NOT EXISTS idx_sublocations_account_id ON sublocations(account_id);
CREATE INDEX IF NOT EXISTS idx_videos_account_id ON videos(account_id);

CREATE OR REPLACE TRIGGER trg_accounts_updated
  BEFORE UPDATE ON accounts
  FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE OR REPLACE TRIGGER trg_account_members_updated
  BEFORE UPDATE ON account_members
  FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- Backfill: one personal account (+ admin membership) per distinct owner.
WITH owners AS (
  SELECT owner_id FROM sublocations WHERE owner_id <> ''
  UNION
  SELECT owner_id FROM videos WHERE owner_id <> ''
), created AS (
  INSERT INTO accounts (name, personal_owner_id, created_by)
  SELECT 'Personal account', owner_id, owner_id FROM owners
  ON CONFLICT (personal_owner_id) DO NOTHING
  RETURNING account_id, personal_owner_id
)
INSERT INTO account_members (account_id, user_id, role, all_cameras)
SELECT account_id, personal_owner_id, 'admin', TRUE FROM created
ON CONFLICT DO NOTHING;

UPDATE sublocations sub SET account_id = a.account_id
FROM accounts a
WHERE sub.account_id IS NULL AND sub.owner_id <> '' AND a.personal_owner_id = sub.owner_id;

UPDATE videos v SET account_id = a.account_id
FROM accounts a
WHERE v.account_id IS NULL AND v.owner_id <> '' AND a.personal_owner_id = v.owner_id;

-- ── API tokens (DAN-584) ────────────────────────────────────
-- API access is a paid feature: an account can hold tokens only while
-- api_access is on. NationCam staff set it.
ALTER TABLE accounts ADD COLUMN IF NOT EXISTS api_access BOOLEAN NOT NULL DEFAULT FALSE;

-- One row per token an account admin created. The token itself is shown once
-- and never stored: token_hash is the hex SHA-256 of it. A token belongs to
-- the account, not to the person who made it; created_by is a record.
CREATE TABLE IF NOT EXISTS api_tokens (
  token_id     SERIAL PRIMARY KEY,
  account_id   INTEGER NOT NULL REFERENCES accounts(account_id) ON DELETE CASCADE,
  name         TEXT NOT NULL CHECK (name <> ''),
  token_hash   TEXT NOT NULL UNIQUE,
  -- The first characters of the token, kept so a person can tell tokens apart.
  hint         TEXT NOT NULL,
  scopes       TEXT[] NOT NULL DEFAULT '{}',
  created_by   TEXT NOT NULL DEFAULT '',
  created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
  expires_at   TIMESTAMPTZ,
  last_used_at TIMESTAMPTZ,
  revoked_at   TIMESTAMPTZ,
  revoked_by   TEXT
);

CREATE INDEX IF NOT EXISTS idx_api_tokens_account_id ON api_tokens(account_id);

-- ── Webhooks (DAN-584) ──────────────────────────────────────
-- An account's subscription: when one of `events` happens in the account, a
-- signed POST goes to `url`. The secret signs each delivery, so it has to be
-- stored as it is; it is shown to its creator once and never returned again.
CREATE TABLE IF NOT EXISTS webhooks (
  webhook_id  SERIAL PRIMARY KEY,
  account_id  INTEGER NOT NULL REFERENCES accounts(account_id) ON DELETE CASCADE,
  url         TEXT NOT NULL,
  events      TEXT[] NOT NULL DEFAULT '{}',
  secret      TEXT NOT NULL,
  description TEXT NOT NULL DEFAULT '',
  created_by  TEXT NOT NULL DEFAULT '',
  created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_webhooks_account_id ON webhooks(account_id);

-- One row per event per webhook: the delivery queue and its record. A row is
-- finished when delivered_at or failed_at is set. next_attempt_at is when the
-- sender may try it (again); attempts counts tries made.
CREATE TABLE IF NOT EXISTS webhook_deliveries (
  delivery_id     BIGSERIAL PRIMARY KEY,
  webhook_id      INTEGER NOT NULL REFERENCES webhooks(webhook_id) ON DELETE CASCADE,
  event           TEXT NOT NULL,
  payload         JSONB NOT NULL,
  attempts        INTEGER NOT NULL DEFAULT 0,
  next_attempt_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  last_status     INTEGER,
  last_error      TEXT NOT NULL DEFAULT '',
  delivered_at    TIMESTAMPTZ,
  failed_at       TIMESTAMPTZ,
  created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_webhook_deliveries_due ON webhook_deliveries(next_attempt_at)
  WHERE delivered_at IS NULL AND failed_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_webhook_deliveries_webhook ON webhook_deliveries(webhook_id, delivery_id DESC);

-- ── Plans and photo retention (DAN-586) ─────────────────────
-- What a customer's plan gives lives in api/internal/plans; these columns
-- only say which plan an account is on. Every column is nullable, and NULL
-- means what the previous image did, so that image runs unchanged against
-- this schema.
--   plan              NULL = no plan (today's 14-day / noon-to-365-day rule).
--   photo_retention   an override, normally NULL = what the plan says.
--   project_end_date  NULL = the project is still running. On a location it
--                     wins over the account's date for the cameras there.
ALTER TABLE accounts     ADD COLUMN IF NOT EXISTS plan             TEXT;
ALTER TABLE accounts     ADD COLUMN IF NOT EXISTS photo_retention  TEXT;
ALTER TABLE accounts     ADD COLUMN IF NOT EXISTS project_end_date DATE;
ALTER TABLE sublocations ADD COLUMN IF NOT EXISTS project_end_date DATE;

ALTER TABLE accounts DROP CONSTRAINT IF EXISTS accounts_plan_check;
ALTER TABLE accounts ADD CONSTRAINT accounts_plan_check
  CHECK (plan IN ('essential', 'pro', 'premium'));
ALTER TABLE accounts DROP CONSTRAINT IF EXISTS accounts_photo_retention_check;
ALTER TABLE accounts ADD CONSTRAINT accounts_photo_retention_check
  CHECK (photo_retention IN ('standard', 'project_plus_1y', '3y', 'permanent'));

-- ── Capture interval per camera (DAN-208) ───────────────────
-- How often the snapshot archive photographs a camera, in minutes. 15 is
-- what every camera got before and what the previous image does whatever is
-- stored here. A value faster than the account's plan allows is kept as it
-- is: the job captures at the slower of the two (api/internal/plans), so a
-- downgrade never rewrites the row and an upgrade restores the setting.
ALTER TABLE videos ADD COLUMN IF NOT EXISTS capture_interval_minutes SMALLINT NOT NULL DEFAULT 15;

ALTER TABLE videos DROP CONSTRAINT IF EXISTS videos_capture_interval_check;
ALTER TABLE videos ADD CONSTRAINT videos_capture_interval_check
  CHECK (capture_interval_minutes IN (1, 5, 15));

-- ── Billing state (DAN-627) ─────────────────────────────────
-- Where an account stands with its payments. What each state gives is one
-- function, plans.Resolve in api/internal/plans; nothing here decides it.
-- Every column is nullable or defaulted and every existing account is
-- 'exempt' (the plan alone decides, as before), so the previous image runs
-- unchanged against this schema. accounts.plan is never cleared by billing:
-- a lapse changes the status, not the plan.
--   billing_status    exempt | unpaid | active | past_due | frozen | ended
--   billing_source    NULL | 'stripe' | 'invoice': who drives the status
--   camera_seats      cameras paid for; NULL = the fixed limit
--   paid_through      end of the paid period; NULL = open-ended
--   grace_ends_at     set on entering past_due; service stops then
--   frozen_at, hold_ends_at   set on entering frozen; photos are kept whole until the hold ends
--   service_override  NULL | 'active' | 'frozen': staff's word over the status,
--                     until service_override_until (NULL = until cleared)
ALTER TABLE accounts ADD COLUMN IF NOT EXISTS billing_status TEXT NOT NULL DEFAULT 'exempt';
ALTER TABLE accounts ADD COLUMN IF NOT EXISTS billing_source TEXT;
ALTER TABLE accounts ADD COLUMN IF NOT EXISTS camera_seats   INTEGER;
ALTER TABLE accounts ADD COLUMN IF NOT EXISTS paid_through   TIMESTAMPTZ;
ALTER TABLE accounts ADD COLUMN IF NOT EXISTS grace_ends_at  TIMESTAMPTZ;
ALTER TABLE accounts ADD COLUMN IF NOT EXISTS frozen_at      TIMESTAMPTZ;
ALTER TABLE accounts ADD COLUMN IF NOT EXISTS hold_ends_at   TIMESTAMPTZ;
ALTER TABLE accounts ADD COLUMN IF NOT EXISTS cancel_at_period_end BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE accounts ADD COLUMN IF NOT EXISTS service_override       TEXT;
ALTER TABLE accounts ADD COLUMN IF NOT EXISTS service_override_until TIMESTAMPTZ;
ALTER TABLE accounts ADD COLUMN IF NOT EXISTS service_override_note  TEXT NOT NULL DEFAULT '';
ALTER TABLE accounts ADD COLUMN IF NOT EXISTS stripe_customer_id     TEXT;
ALTER TABLE accounts ADD COLUMN IF NOT EXISTS stripe_subscription_id TEXT;

ALTER TABLE accounts DROP CONSTRAINT IF EXISTS accounts_billing_status_check;
ALTER TABLE accounts ADD CONSTRAINT accounts_billing_status_check
  CHECK (billing_status IN ('exempt', 'unpaid', 'active', 'past_due', 'frozen', 'ended'));
ALTER TABLE accounts DROP CONSTRAINT IF EXISTS accounts_billing_source_check;
ALTER TABLE accounts ADD CONSTRAINT accounts_billing_source_check
  CHECK (billing_source IN ('stripe', 'invoice'));
-- A billed status needs someone to drive it.
ALTER TABLE accounts DROP CONSTRAINT IF EXISTS accounts_billing_managed_check;
ALTER TABLE accounts ADD CONSTRAINT accounts_billing_managed_check
  CHECK (billing_status IN ('exempt', 'unpaid') OR billing_source IS NOT NULL);
ALTER TABLE accounts DROP CONSTRAINT IF EXISTS accounts_billing_grace_check;
ALTER TABLE accounts ADD CONSTRAINT accounts_billing_grace_check
  CHECK (billing_status <> 'past_due' OR grace_ends_at IS NOT NULL);
ALTER TABLE accounts DROP CONSTRAINT IF EXISTS accounts_billing_hold_check;
ALTER TABLE accounts ADD CONSTRAINT accounts_billing_hold_check
  CHECK (billing_status <> 'frozen' OR hold_ends_at IS NOT NULL);
ALTER TABLE accounts DROP CONSTRAINT IF EXISTS accounts_service_override_check;
ALTER TABLE accounts ADD CONSTRAINT accounts_service_override_check
  CHECK (service_override IN ('active', 'frozen'));
ALTER TABLE accounts DROP CONSTRAINT IF EXISTS accounts_camera_seats_check;
ALTER TABLE accounts ADD CONSTRAINT accounts_camera_seats_check
  CHECK (camera_seats BETWEEN 1 AND 500);

CREATE UNIQUE INDEX IF NOT EXISTS idx_accounts_stripe_customer
  ON accounts(stripe_customer_id) WHERE stripe_customer_id IS NOT NULL;

-- The ledger of everything billing did to an account, and the idempotency
-- table: a provider's event id (or a once-only notice's key) can be recorded
-- only once. detail holds ids, plan, seats and dates; never card data and
-- never a raw provider payload. A deleted account's rows stay, unowned.
CREATE TABLE IF NOT EXISTS billing_events (
  event_id          BIGSERIAL PRIMARY KEY,
  account_id        INTEGER REFERENCES accounts(account_id) ON DELETE SET NULL,
  provider          TEXT NOT NULL CHECK (provider IN ('stripe', 'staff', 'job')),
  provider_event_id TEXT,
  kind              TEXT NOT NULL,
  from_status       TEXT,
  to_status         TEXT,
  detail            JSONB NOT NULL DEFAULT '{}',
  actor             TEXT NOT NULL DEFAULT '',
  created_at        TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_billing_events_provider
  ON billing_events(provider, provider_event_id) WHERE provider_event_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_billing_events_account ON billing_events(account_id, event_id DESC);

-- A camera whose process on the streaming server a freeze stopped. Set when
-- the stop is sent, cleared when the camera is started again (or found
-- paused, rejected or gone). On the camera, not the account, so a camera
-- moved to another account, or made public, while stopped is still found and
-- started. NULL for every existing camera.
ALTER TABLE videos ADD COLUMN IF NOT EXISTS billing_stopped_at TIMESTAMPTZ;
CREATE INDEX IF NOT EXISTS idx_videos_billing_stopped
  ON videos(video_id) WHERE billing_stopped_at IS NOT NULL;

-- A private location or camera of a paying account that went live without a
-- review (DAN-627): it was inserted approved/active and private. Review
-- exists to keep unvetted video off the public pages, and every public query
-- needs visibility = 'public', so such a row reaches none of them. The flag
-- is what makes going public the review: staff setting an auto_approved row
-- public must confirm it, and that clears the flag. FALSE for every existing
-- row; never set after insert.
ALTER TABLE videos       ADD COLUMN IF NOT EXISTS auto_approved BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE sublocations ADD COLUMN IF NOT EXISTS auto_approved BOOLEAN NOT NULL DEFAULT FALSE;
CREATE INDEX IF NOT EXISTS idx_videos_auto_approved
  ON videos(video_id) WHERE auto_approved;
-- Who made a company account, for the per-person limits on making them.
CREATE INDEX IF NOT EXISTS idx_accounts_created_by
  ON accounts(created_by) WHERE personal_owner_id IS NULL;

-- ── Billing review findings (DAN-627) ───────────────────────
-- Seats. An account billed for a number of cameras (camera_seats) that has
-- more private cameras in service than that is "over its seats". The first
-- time the hourly job sees it over, it writes over_seats_since; when the
-- account is back within its seats (cameras removed, or seats added) the
-- column is cleared. plans.SeatGraceDays after it, the newest private
-- cameras beyond the seat count are stopped through billing.Syncer
-- (videos.billing_stopped_at) and started again when the seats cover them.
-- NULL for every existing account.
ALTER TABLE accounts ADD COLUMN IF NOT EXISTS over_seats_since TIMESTAMPTZ;

-- The cameras that count against an account's seats: private (the camera's
-- own setting or its location's) and in service (active or paused). A public
-- camera never counts; nor does one that is pending, rejected or switched
-- off. The one place this is written.
CREATE OR REPLACE FUNCTION account_seat_cameras(acct INTEGER) RETURNS INTEGER
LANGUAGE sql STABLE AS $$
  SELECT COUNT(*)::int FROM videos v
  LEFT JOIN sublocations sl ON sl.sublocation_id = v.sublocation_id
  WHERE v.account_id = acct AND v.status IN ('active', 'paused')
    AND (v.visibility = 'private' OR COALESCE(sl.visibility, 'public') = 'private')
$$;

-- Review. always_review turns off, for one account, the rule that lets a
-- paying account's private cameras and locations go live without a review:
-- everything it adds is stored pending. Staff set it; FALSE for every
-- existing account.
ALTER TABLE accounts ADD COLUMN IF NOT EXISTS always_review BOOLEAN NOT NULL DEFAULT FALSE;

-- The address a camera's video is read from, normalised (plans.SourceKey:
-- host, port and path, never the user name or password), kept so that a
-- camera staff turned down is recognised when the account adds it again. ''
-- for every existing camera and for one staff added.
ALTER TABLE videos ADD COLUMN IF NOT EXISTS source_key TEXT NOT NULL DEFAULT '';
-- Why a row that would have gone live without a review was held for one: the
-- account's always_review switch, or a block. For staff, in the review queue;
-- never shown to the account. '' otherwise.
ALTER TABLE videos       ADD COLUMN IF NOT EXISTS review_reason TEXT NOT NULL DEFAULT '';
ALTER TABLE sublocations ADD COLUMN IF NOT EXISTS review_reason TEXT NOT NULL DEFAULT '';

-- What staff turned down on an account without ever having approved it: a
-- camera by its source address, a location by its name (both normalised, see
-- plans.SourceKey and plans.LocationKey). The account adding the same thing
-- again gets it stored pending, for a normal review, instead of live.
CREATE TABLE IF NOT EXISTS account_review_blocks (
  block_id   BIGSERIAL PRIMARY KEY,
  account_id INTEGER NOT NULL REFERENCES accounts(account_id) ON DELETE CASCADE,
  kind       TEXT NOT NULL CHECK (kind IN ('camera', 'location')),
  match_key  TEXT NOT NULL CHECK (match_key <> ''),
  note       TEXT NOT NULL DEFAULT '',
  created_by TEXT NOT NULL DEFAULT '',
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  UNIQUE (account_id, kind, match_key)
);

-- ── Weather recording (DAN-587, Overwatch phase 3 step 1) ───
-- What the weather was at a paying account's location, kept by location and
-- time so a photo is linked to its conditions by when it was taken. All
-- additive and idempotent; the five tables are created now so the later
-- steps of the phase add no migration.
--
-- None of the five tables has a foreign key, and no job deletes from them:
-- the record outlives the longest-kept photo, a deleted camera, a deleted
-- location and a deleted account.

-- What the recorder found out about a location: its IANA timezone and its
-- nearest NWS observation station. Filled by the recorder from the upstream,
-- never by a person; no row until it has. This is a table of its own, not
-- columns on sublocations, so the recorder never writes a location's row:
-- sublocations.updated_at (which public responses carry) is not moved by it.
CREATE TABLE IF NOT EXISTS site_weather_meta (
  sublocation_id INTEGER PRIMARY KEY,
  timezone       TEXT,                     -- IANA
  nws_station_id TEXT,                     -- nearest NWS observation station
  nws_station_mi REAL,                     -- its distance from the location
  looked_up_at   TIMESTAMPTZ,              -- when the station was last found
  alerts_checked_at TIMESTAMPTZ,           -- when the NWS alerts were last fetched for it (a fetch that found none counts)
  updated_at     TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- An account's own rules for what counts as a weather day. NULL = defaults.
-- Read and written by the weather-day operations (DAN-577 step 4).
ALTER TABLE accounts ADD COLUMN IF NOT EXISTS weather_day_rules JSONB;

-- One row per location, per source, per sample. A failed sample is a row
-- too (status 'failed', every value NULL, error = a short fixed reason and
-- never upstream text), so no row at all means the recorder was not running.
-- A stored value is never changed: a later write of the same key only turns
-- a failed row into a reading or fills columns that are NULL
-- (InsertSiteObservation).
CREATE TABLE IF NOT EXISTS site_observations (
  sublocation_id INTEGER NOT NULL,
  account_id     INTEGER,                  -- the owner at the time
  source         TEXT NOT NULL,            -- 'open-meteo' | 'nws:KMSY' | 'goes-glm' | 'station:{id}' | 'backfill:…'
  kind           TEXT NOT NULL CHECK (kind IN ('observed', 'model', 'reanalysis')),
  observed_at    TIMESTAMPTZ NOT NULL,     -- the upstream's own valid time
  recorded_at    TIMESTAMPTZ NOT NULL DEFAULT now(),  -- when a gap row became a reading, that time
  status         TEXT NOT NULL DEFAULT 'ok' CHECK (status IN ('ok', 'failed')),
  error          TEXT NOT NULL DEFAULT '',
  backfilled     BOOLEAN NOT NULL DEFAULT FALSE,
  lat            REAL,                     -- where the reading is for: the site, or the station
  lng            REAL,
  distance_mi    REAL,                     -- station to site; NULL for a reading at the site
  temp_f         REAL,
  feels_f        REAL,
  humidity_pct   REAL,
  wind_mph       REAL,
  gust_mph       REAL,
  wind_dir_deg   REAL,
  precip_in      REAL,                     -- the amount over precip_interval_s
  precip_interval_s INTEGER,
  visibility_mi  REAL,
  cloud_cover_pct REAL,
  weather_code   SMALLINT,                 -- WMO
  lightning_status TEXT CHECK (lightning_status IN ('clear', 'caution', 'alert')),
  lightning_nearest_mi REAL,
  strikes_10mi   INTEGER,
  strikes_30mi   INTEGER,
  lightning_alert_min   SMALLINT,          -- minutes in that state in the 15 minutes up to observed_at
  lightning_caution_min SMALLINT,
  PRIMARY KEY (sublocation_id, source, observed_at),
  CHECK (status = 'ok' OR error <> '')
);
CREATE INDEX IF NOT EXISTS site_observations_time ON site_observations (sublocation_id, observed_at);

-- NWS products seen in force at a location: the alert history.
CREATE TABLE IF NOT EXISTS site_alerts (
  sublocation_id INTEGER NOT NULL,
  source         TEXT NOT NULL DEFAULT 'nws',
  alert_id       TEXT NOT NULL,
  event          TEXT NOT NULL,
  severity       TEXT NOT NULL,
  headline       TEXT NOT NULL DEFAULT '',
  onset          TIMESTAMPTZ,
  ends           TIMESTAMPTZ,
  first_seen_at  TIMESTAMPTZ NOT NULL,
  last_seen_at   TIMESTAMPTZ NOT NULL,
  PRIMARY KEY (sublocation_id, source, alert_id)
);
CREATE INDEX IF NOT EXISTS site_alerts_time ON site_alerts (sublocation_id, first_seen_at);
-- The alerts that could have been in force in a span (ListSiteAlertsBetween,
-- ListSiteAlertHistory) are those begun by its end and still seen at its
-- start. Each half is a range on one of these two indexes, so the planner
-- bounds the read by whichever is narrower (or both): the first is on
-- exactly the expression the queries compare, when the alert began (its
-- onset, or when it was first seen if that was earlier).
CREATE INDEX IF NOT EXISTS site_alerts_began ON site_alerts (sublocation_id, (LEAST(first_seen_at, COALESCE(onset, first_seen_at))));
CREATE INDEX IF NOT EXISTS site_alerts_seen ON site_alerts (sublocation_id, last_seen_at);

-- Which recorded location a camera stood at, and when. to_at NULL = still there.
CREATE TABLE IF NOT EXISTS camera_placements (
  video_id       INTEGER NOT NULL,
  sublocation_id INTEGER NOT NULL,
  from_at        TIMESTAMPTZ NOT NULL,
  to_at          TIMESTAMPTZ,
  PRIMARY KEY (video_id, from_at)
);
-- One open row per camera at most: two servers running at once during a
-- deploy cannot both open one.
CREATE UNIQUE INDEX IF NOT EXISTS camera_placements_open ON camera_placements (video_id) WHERE to_at IS NULL;
-- The gap fill (DAN-577 step 5) reads when a location was recorded from the
-- stays of the cameras at it (ListLocationPlacements).
CREATE INDEX IF NOT EXISTS camera_placements_location ON camera_placements (sublocation_id, from_at);

-- One closed local day per location per source, written by the recorder's
-- day-close pass (DAN-577 step 4); never deleted, never made poorer.
CREATE TABLE IF NOT EXISTS site_days (
  sublocation_id INTEGER NOT NULL,
  day            DATE NOT NULL,
  source         TEXT NOT NULL,
  timezone       TEXT NOT NULL,
  rain_in        REAL,
  rain_hours     REAL,
  max_wind_mph   REAL,
  max_gust_mph   REAL,
  min_temp_f     REAL,
  max_temp_f     REAL,
  lightning_alert_min   INTEGER,
  lightning_caution_min INTEGER,
  samples          INTEGER NOT NULL,
  expected_samples INTEGER NOT NULL,
  alerts         JSONB NOT NULL DEFAULT '[]',
  computed_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
  PRIMARY KEY (sublocation_id, day, source)
);
-- Rain coverage (DAN-577 review): how many of the day's rain steps had a rain
-- figure, apart from the samples (an NWS station often reports no
-- precipitation). The rain rule is judged on these. A row stored before
-- them reads 0 of 0: rain unknown, never "dry", until the day is closed again.
ALTER TABLE site_days ADD COLUMN IF NOT EXISTS rain_samples INTEGER NOT NULL DEFAULT 0;
ALTER TABLE site_days ADD COLUMN IF NOT EXISTS rain_expected INTEGER NOT NULL DEFAULT 0;
