package handler

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/brandon-relentnet/nationcam/api/internal/cache"
	"github.com/brandon-relentnet/nationcam/api/internal/db"
	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/sync/singleflight"
)

// HLS proxy (DAN-241). Restreamer-backed cameras are played through
//
//	GET /hls/{video_id}/index.m3u8   the camera's manifest
//	GET /hls/{video_id}/{segment}    variant playlists, segments, init maps
//
// instead of the public Restreamer URL, so the stream can only be fetched by a
// page on nationcam.com or on a licensed embed host (a sublocation's host_url
// domain). The check is on the Referer / Origin header, which a determined
// client can forge; it stops casual hotlinking, not a scripted scraper.
//
// DAN-242 puts an HMAC signature in front of that (see hlssign.go): every
// manifest and segment request needs a valid, unexpired player token or signed
// URL, so a spoofed Referer alone no longer fetches anything.
//
// The upstream URL always comes from the database (videos.src), never from the
// request, and the segment name is a strict filename, so the handler cannot be
// steered to another host or path.

const (
	hlsManifestMaxBytes = 1 << 20 // a playlist is a few KB; 1 MB is generous
	hlsTimeout          = 15 * time.Second
	hlsPathPrefix       = "/api/hls"
	posterTTL           = 60 * time.Second
	posterStaleTTL      = 24 * time.Hour
	posterRetryTTL      = 30 * time.Second
	// hlsSrcTTL caches id -> upstream src in memory so a segment request (one
	// every few seconds per viewer) does not cost a Postgres round trip. A
	// camera rejected or paused stops being served within this window.
	hlsSrcTTL = 10 * time.Second
	// hlsCopyBufSize is the relay buffer for segments (pooled, see hlsCopy).
	hlsCopyBufSize = 32 << 10
)

// hlsSegmentName is the only shape accepted for {segment}: a plain filename
// with a media extension. No slashes, no "..", no query.
var hlsSegmentName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*\.(m3u8|ts|m4s|mp4|aac|mp3|vtt|webvtt)$`)

// hlsSessionParam is the query parameter Restreamer uses to tie a viewer's
// requests together. A media playlist asked for without it is answered with a
// one-line stub that points back at the same playlist plus ?session=..., so
// the proxy has to carry it both ways or the player loops on the stub forever.
const hlsSessionParam = "session"

// hlsSessionID is the only shape of session value the proxy passes on.
var hlsSessionID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

// withHLSSession copies the viewer's Restreamer session, if it sent a valid
// one, onto the upstream URL.
func withHLSSession(upstream *url.URL, r *http.Request) *url.URL {
	sess := r.URL.Query().Get(hlsSessionParam)
	if !hlsSessionID.MatchString(sess) {
		return upstream
	}
	u := *upstream
	u.RawQuery = url.Values{hlsSessionParam: {sess}}.Encode()
	return &u
}

// hlsStore is the slice of the database the proxy needs, so tests can run on a
// fake.
type hlsStore interface {
	// PublicVideoSource returns the stored src of a publicly visible camera
	// (never a private one) and its projection (DAN-567), or pgx.ErrNoRows.
	// Backs the public poster.
	PublicVideoSource(ctx context.Context, videoID int32) (db.GetPublicVideoSourceRow, error)
	// PlayableVideoSource returns the stored src of a live camera whatever
	// its visibility, and whether it is private (DAN-205), or pgx.ErrNoRows.
	// Backs the proxy, the stream token and the private routes, which gate a
	// private one themselves.
	PlayableVideoSource(ctx context.Context, videoID int32) (db.GetPlayableVideoSourceRow, error)
	// LicensedHostURLs returns the host_url of every approved sublocation
	// that has one.
	LicensedHostURLs(ctx context.Context) ([]string, error)
	// GetMemberVideoAccess backs CanViewCamera for private cameras.
	CameraAccessQuerier
}

type pgHLSStore struct{ pool *pgxpool.Pool }

func (s pgHLSStore) PublicVideoSource(ctx context.Context, id int32) (db.GetPublicVideoSourceRow, error) {
	return db.New(s.pool).GetPublicVideoSource(ctx, id)
}

func (s pgHLSStore) PlayableVideoSource(ctx context.Context, id int32) (db.GetPlayableVideoSourceRow, error) {
	return db.New(s.pool).GetPlayableVideoSource(ctx, id)
}

func (s pgHLSStore) ArchiveOwner(ctx context.Context, id int32) (db.GetVideoArchiveOwnerRow, error) {
	return db.New(s.pool).GetVideoArchiveOwner(ctx, id)
}

func (s pgHLSStore) GetMemberVideoAccess(ctx context.Context, arg db.GetMemberVideoAccessParams) (db.GetMemberVideoAccessRow, error) {
	return db.New(s.pool).GetMemberVideoAccess(ctx, arg)
}

func (s pgHLSStore) LicensedHostURLs(ctx context.Context) ([]string, error) {
	return db.New(s.pool).ListLicensedHostURLs(ctx)
}

// hlsPublicSrc is the browser-facing src for a camera: the proxy manifest for a
// Restreamer-backed one, the stored src untouched for an external HLS/MP4
// source. Used by every public video response.
func hlsPublicSrc(videoID int32, src string) string {
	if memfsHLS.MatchString(src) {
		return fmt.Sprintf("%s/%d/index.m3u8", hlsPathPrefix, videoID)
	}
	return src
}

// hlsProxySrc matches the proxy form of a src, so an admin edit that sends it
// back unchanged keeps the stored Restreamer URL.
var hlsProxySrc = regexp.MustCompile(`^/api/hls/\d+/index\.m3u8$`)

// hlsHostAllowlist decides which Referer/Origin hosts may fetch HLS. Static
// hosts (nationcam.com, localhost) are always allowed; licensed embed hosts
// come from sublocations.host_url and are cached for allowlistCacheTTL (the
// same 5-minute pattern as the stream-proxy allow-list), falling back to the
// stale set when a refresh fails.
type hlsHostAllowlist struct {
	store hlsStore

	mu      sync.RWMutex
	hosts   map[string]struct{}
	fetched time.Time
}

// overwatch.nationcam.com is the Overwatch address (DAN-585): the same web
// app on a second host name, so its players send that Referer/Origin. The
// web app's copy of the name is OVERWATCH_HOST in
// web-next/src/lib/overwatchHost.ts.
var hlsStaticHosts = map[string]struct{}{
	"nationcam.com":           {},
	"overwatch.nationcam.com": {},
	"localhost":               {},
	"127.0.0.1":               {},
	"::1":                     {},
}

// normalizeHost lowercases a hostname and drops a leading "www." so
// example.com and www.example.com are one licence.
func normalizeHost(h string) string {
	h = strings.ToLower(strings.TrimSuffix(h, "."))
	return strings.TrimPrefix(h, "www.")
}

// hostFromURLish parses a stored host_url, tolerating a missing scheme
// ("example.com/path"). Returns "" when no host can be found.
func hostFromURLish(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return normalizeHost(u.Hostname())
}

func (a *hlsHostAllowlist) allowed(ctx context.Context, host string) bool {
	host = normalizeHost(host)
	if host == "" {
		return false
	}
	if _, ok := hlsStaticHosts[host]; ok {
		return true
	}

	a.mu.RLock()
	fresh := a.hosts != nil && time.Since(a.fetched) < allowlistCacheTTL
	_, ok := a.hosts[host]
	a.mu.RUnlock()
	if fresh {
		return ok
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	if a.hosts == nil || time.Since(a.fetched) >= allowlistCacheTTL {
		urls, err := a.store.LicensedHostURLs(ctx)
		if err != nil {
			slog.Warn("hls: allowlist refresh failed", "err", err)
			if a.hosts == nil {
				return false
			}
		} else {
			hosts := make(map[string]struct{}, len(urls))
			for _, raw := range urls {
				if h := hostFromURLish(raw); h != "" {
					hosts[h] = struct{}{}
				}
			}
			a.hosts = hosts
			a.fetched = time.Now()
		}
	}
	_, ok = a.hosts[host]
	return ok
}

// refererAllowed reports whether the request carries a Referer or Origin and
// every one it carries names an allowed host.
func (a *hlsHostAllowlist) refererAllowed(r *http.Request) bool {
	seen := false
	for _, h := range []string{r.Header.Get("Referer"), r.Header.Get("Origin")} {
		if h == "" {
			continue
		}
		seen = true
		u, err := url.Parse(h)
		if err != nil || !a.allowed(r.Context(), u.Hostname()) {
			return false
		}
	}
	return seen
}

// HLS serves the proxy routes. A nil cache disables poster caching in tests.
func HLS(pool *pgxpool.Pool, c *cache.Cache) (manifest, segment, poster http.HandlerFunc) {
	return newHLSHandlers(pgHLSStore{pool}, c, newHLSClient())
}

// newHLSClient is the upstream client for the proxy. Its own transport keeps
// enough idle connections to Restreamer for every concurrent viewer: the
// default transport keeps 2 per host, so under load most segment fetches would
// open a fresh TCP (and TLS) connection.
func newHLSClient() *http.Client {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.MaxIdleConns = 512
	t.MaxIdleConnsPerHost = 256
	t.IdleConnTimeout = 90 * time.Second
	return &http.Client{
		Timeout:   hlsTimeout,
		Transport: t,
		// An upstream redirect is never followed: the target would escape the
		// DB-derived URL this handler is pinned to.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// hlsSrcCache memoizes successful source lookups for hlsSrcTTL. The public
// poster and the visibility-aware player keep separate rows.
type hlsSrcCache[T any] struct {
	load func(context.Context, int32) (T, error)
	mu   sync.RWMutex
	m    map[int32]hlsSrcEntry[T]
}

type hlsSrcEntry[T any] struct {
	src T
	at  time.Time
}

// hlsSrcClock times the memo (tests move it).
var hlsSrcClock = time.Now

func (c *hlsSrcCache[T]) get(ctx context.Context, id int32) (T, error) {
	c.mu.RLock()
	e, ok := c.m[id]
	c.mu.RUnlock()
	if ok && hlsSrcClock().Sub(e.at) < hlsSrcTTL {
		return e.src, nil
	}
	src, err := c.load(ctx, id)
	if err != nil {
		return src, err
	}
	c.mu.Lock()
	if c.m == nil || len(c.m) > 10000 {
		c.m = make(map[int32]hlsSrcEntry[T])
	}
	c.m[id] = hlsSrcEntry[T]{src: src, at: hlsSrcClock()}
	c.mu.Unlock()
	return src, nil
}

// hlsAccess is what the guard established about a request.
type hlsAccess struct {
	// signedExp is non-zero when the request came in on a signed URL
	// (?exp=&sig=): a manifest served to it gets signed URIs that expire no
	// later than this.
	signedExp int64
	// private is the scope the signature was made for (DAN-205). It must
	// match the camera's current visibility, so a public-era URL dies when a
	// camera turns private and a private token never plays a public one.
	private bool
	// staff: the signature is staff-scope (DAN-627), issued to NationCam
	// staff for a private camera whose account is frozen. It plays a private
	// camera whatever its account's billing state.
	staff bool
}

// scope is the signed-path prefix this request's signature was made with.
func (a hlsAccess) scope() string { return hlsScopePrefix(a.private, a.staff) }

var hlsCopyBufs = sync.Pool{New: func() any { b := make([]byte, hlsCopyBufSize); return &b }}

// hlsWriterOnly hides http.ResponseWriter's ReaderFrom so io.CopyBuffer uses
// our pooled buffer. Otherwise the copy goes through net.TCPConn.ReadFrom,
// which for a source that is neither a file nor a socket (an HTTP response
// body) falls back to io.Copy with a fresh 32 KB buffer per segment.
type hlsWriterOnly struct{ io.Writer }

// hlsCopy relays body to w through one pooled buffer: no body buffering and
// no per-segment buffer allocation.
func hlsCopy(w io.Writer, body io.Reader) (int64, error) {
	bp := hlsCopyBufs.Get().(*[]byte)
	defer hlsCopyBufs.Put(bp)
	return io.CopyBuffer(hlsWriterOnly{w}, body, *bp)
}

func newHLSHandlers(store hlsStore, c *cache.Cache, client *http.Client) (manifest, segment, poster http.HandlerFunc) {
	allow := &hlsHostAllowlist{store: store}
	srcs := &hlsSrcCache[db.GetPlayableVideoSourceRow]{load: store.PlayableVideoSource}
	publicSrcs := &hlsSrcCache[db.GetPublicVideoSourceRow]{load: store.PublicVideoSource}
	var posters singleflight.Group

	forbid := func(w http.ResponseWriter, err error) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "forbidden", "detail": err.Error()})
	}

	// hlsGuard is the single verification hook: it runs before any upstream
	// work. A request needs either a signed URL bound to this exact file
	// (?exp=&sig=, the stream.m3u8 / native-HLS path, no Referer needed) or a
	// player token in X-HLS-Token plus an allowed Referer/Origin (our player).
	// See hlssign.go.
	hlsGuard := func(w http.ResponseWriter, r *http.Request, videoID int32, file string) (hlsAccess, bool) {
		signer := currentHLSSigner()
		now := hlsNow()
		q := r.URL.Query()
		if q.Has("sig") || q.Has("exp") {
			exp, err := strconv.ParseInt(q.Get("exp"), 10, 64)
			if err != nil {
				forbid(w, errHLSBadSig)
				return hlsAccess{}, false
			}
			private, staff, err := signer.verifyAnyScope(videoID, file, exp, q.Get("sig"), now)
			if err != nil {
				forbid(w, err)
				return hlsAccess{}, false
			}
			return hlsAccess{signedExp: exp, private: private, staff: staff}, true
		}
		private, staff, err := signer.verifyPlayerTokenAnyScope(videoID, r.Header.Get(hlsTokenHeader), now)
		if err != nil {
			forbid(w, err)
			return hlsAccess{}, false
		}
		if !allow.refererAllowed(r) {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "forbidden", "detail": "stream not available from this site"})
			return hlsAccess{}, false
		}
		return hlsAccess{private: private, staff: staff}, true
	}

	// lookup resolves {video_id} to the raw upstream src, or writes the error.
	lookup := func(w http.ResponseWriter, r *http.Request, file string) (int32, *url.URL, hlsAccess, bool) {
		id, err := strconv.ParseInt(chi.URLParam(r, "video_id"), 10, 32)
		if err != nil || id <= 0 {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "camera not found"})
			return 0, nil, hlsAccess{}, false
		}
		access, ok := hlsGuard(w, r, int32(id), file)
		if !ok {
			return 0, nil, hlsAccess{}, false
		}
		src, err := srcs.get(r.Context(), int32(id))
		if err != nil {
			if !errors.Is(err, pgx.ErrNoRows) {
				slog.Warn("hls: source lookup failed", "video_id", id, "err", err)
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "lookup failed"})
				return 0, nil, hlsAccess{}, false
			}
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "camera not found"})
			return 0, nil, hlsAccess{}, false
		}
		if src.Private != access.private {
			// A signature from the other scope: a public-era URL or token
			// for a camera that has since turned private, or the reverse.
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "camera not found"})
			return 0, nil, hlsAccess{}, false
		}
		if src.Private && !access.staff && !playableService(src, hlsNow()).PrivateOn {
			// The camera's account is frozen for non-payment (DAN-627): a
			// member's token or signed URL from before the freeze stops
			// playing here, within hlsSrcTTL of the change (the row is
			// memoized; the clock is read on every request, so a grace or an
			// override running out needs no change to the row at all).
			// stream-token is where the member is told why.
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "camera not found"})
			return 0, nil, hlsAccess{}, false
		}
		if !memfsHLS.MatchString(src.Src) {
			// External sources are played directly, never through here.
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "camera not found"})
			return 0, nil, hlsAccess{}, false
		}
		u, err := url.Parse(src.Src)
		if err != nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "camera not found"})
			return 0, nil, hlsAccess{}, false
		}
		u.RawQuery = ""
		return int32(id), u, access, true
	}

	manifest = func(w http.ResponseWriter, r *http.Request) {
		id, upstream, access, ok := lookup(w, r, "index.m3u8")
		if !ok {
			return
		}
		serveHLSUpstream(w, r, client, id, withHLSSession(upstream, r), access)
	}

	segment = func(w http.ResponseWriter, r *http.Request) {
		name := chi.URLParam(r, "segment")
		if !hlsSegmentName.MatchString(name) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
			return
		}
		id, base, access, ok := lookup(w, r, name)
		if !ok {
			return
		}
		u := *base
		u.Path = path.Join(path.Dir(base.Path), name)
		serveHLSUpstream(w, r, client, id, withHLSSession(&u, r), access)
	}

	// poster is the camera's latest watermarked still, public like snapshot.jpg
	// (no Referer check): crawlers and link previews need it, and it is a
	// single frame. A private camera has none here (PublicVideoSource skips
	// it); its still is GET /private/videos/{id}/snapshot.jpg.
	poster = func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(chi.URLParam(r, "video_id"), 10, 32)
		if err != nil || id <= 0 {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "camera not found"})
			return
		}
		ctx := r.Context()
		// A visibility change takes effect within hlsSrcTTL, even if the
		// camera edit failed to invalidate Redis.
		src, err := publicSrcs.get(ctx, int32(id))
		if err != nil || !HasStill(src.Src, src.StillSrc) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "no snapshot for this camera"})
			return
		}
		scope := posterScope(int32(id), src)
		result, _, _ := posters.Do(scope, func() (any, error) {
			// A disconnect must not cancel the refresh for other viewers.
			// The HTTP client's timeout leaves Redis usable after a timeout.
			return loadPoster(context.WithoutCancel(ctx), c, client, int32(id), src, scope), nil
		})
		frame := result.(posterFrame)
		if frame.img == "" {
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": "snapshot unavailable"})
			return
		}
		if !frame.stale {
			writeStill(w, frame.img)
			return
		}
		w.Header().Set("Content-Type", "image/jpeg")
		w.Header().Set("Cache-Control", "public, max-age=30")
		w.Header().Set("X-Poster-Stale", "1")
		_, _ = io.WriteString(w, frame.img)
	}
	return manifest, segment, poster
}

type posterFrame struct {
	img   string
	stale bool
}

// Source edits must not inherit a stale frame, backoff or in-flight fetch.
// NUL separates the two URL fields without putting either URL into Redis keys.
func posterScope(id int32, src db.GetPublicVideoSourceRow) string {
	sum := sha256.Sum256([]byte(src.Src + "\x00" + src.StillSrc + "\x00" + string(src.Projection)))
	return fmt.Sprintf("%d:%x", id, sum[:8])
}

func loadPoster(ctx context.Context, c *cache.Cache, client *http.Client, id int32, src db.GetPublicVideoSourceRow, scope string) posterFrame {
	key := fmt.Sprintf("videos:snapshot:id:%d", id)
	if img := cacheGet(ctx, c, key); img != "" {
		return posterFrame{img: img}
	}

	// Keep these outside videos:snapshot:{state}:{location}:{slug}.
	staleKey := "videos:poster:stale:id:" + scope
	retryKey := "videos:poster:retry:id:" + scope
	if cacheGet(ctx, c, retryKey) != "" {
		return posterFrame{img: cacheGet(ctx, c, staleKey), stale: true}
	}
	b, err := StillFor(ctx, client, src.Src, src.StillSrc, src.Projection)
	if err != nil {
		if c != nil {
			_ = c.Set(ctx, retryKey, "1", posterRetryTTL)
		}
		img := cacheGet(ctx, c, staleKey)
		slog.Warn("poster fetch failed", "video_id", id, "error", err, "stale", img != "")
		return posterFrame{img: img, stale: true}
	}
	img := string(b)
	if c != nil {
		_ = c.Set(ctx, key, img, posterTTL)
		_ = c.Set(ctx, staleKey, img, posterStaleTTL)
	}
	return posterFrame{img: img}
}

// serveHLSUpstream fetches one upstream file and relays it. Playlists are
// buffered (bounded) and rewritten; everything else is streamed.
func serveHLSUpstream(w http.ResponseWriter, r *http.Request, client *http.Client, videoID int32, upstream *url.URL, access hlsAccess) {
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, upstream.String(), nil)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not build upstream request"})
		return
	}
	if ua := r.Header.Get("User-Agent"); ua != "" {
		req.Header.Set("User-Agent", ua)
	}
	if rng := r.Header.Get("Range"); rng != "" {
		req.Header.Set("Range", rng)
	}

	resp, err := client.Do(req)
	if err != nil {
		slog.Warn("hls: upstream fetch failed", "video_id", videoID, "err", err)
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "upstream request failed"})
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
		return
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		slog.Warn("hls: upstream error status", "video_id", videoID, "status", resp.StatusCode)
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": fmt.Sprintf("upstream returned %d", resp.StatusCode)})
		return
	}

	isManifest := strings.HasSuffix(strings.ToLower(upstream.Path), ".m3u8")
	if isManifest {
		body, err := io.ReadAll(io.LimitReader(resp.Body, hlsManifestMaxBytes))
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": "failed to read upstream response"})
			return
		}
		var sign func(file string) string
		if access.signedExp != 0 {
			sign = hlsURISignerIn(videoID, access.signedExp, access.scope())
		}
		out := rewriteHLSManifest(body, videoID, upstream, sign)
		w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Vary", "Origin, Referer")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(out)
		return
	}

	if ct := resp.Header.Get("Content-Type"); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	if cl := resp.Header.Get("Content-Length"); cl != "" {
		w.Header().Set("Content-Length", cl)
	}
	if cr := resp.Header.Get("Content-Range"); cr != "" {
		w.Header().Set("Content-Range", cr)
	}
	// private: a shared cache would hand a segment to a client that never
	// passed the signature check.
	w.Header().Set("Cache-Control", "private, max-age=60")
	w.Header().Set("Vary", "Origin, Referer")
	w.WriteHeader(resp.StatusCode)
	_, _ = hlsCopy(w, io.LimitReader(resp.Body, proxyMaxBodySize))
}

// hlsURISigner signs the URIs of a manifest served on a signed URL whose
// signature expires at manifestExp: playlists inherit manifestExp (a native
// player reloads them for as long as the manifest is valid), segments and
// init maps get min(now+hlsSegmentURLTTL, manifestExp). Every manifest fetch
// re-signs, so a live player always holds fresh segment URIs.
func hlsURISigner(videoID int32, manifestExp int64) func(file string) string {
	return hlsURISignerScoped(videoID, manifestExp, false)
}

// hlsURISignerScoped is hlsURISigner in the manifest's own scope, so a
// private manifest's URIs are private-scope too (DAN-205).
func hlsURISignerScoped(videoID int32, manifestExp int64, private bool) func(file string) string {
	return hlsURISignerIn(videoID, manifestExp, hlsScopePrefix(private, false))
}

// hlsURISignerIn is hlsURISigner for a scope prefix (see hlsScopePrefix).
func hlsURISignerIn(videoID int32, manifestExp int64, scope string) func(file string) string {
	signer := currentHLSSigner()
	segExp := hlsNow().Add(hlsSegmentURLTTL).Unix()
	if segExp > manifestExp {
		segExp = manifestExp
	}
	return func(file string) string {
		exp := segExp
		if strings.HasSuffix(strings.ToLower(file), ".m3u8") {
			exp = manifestExp
		}
		return signer.signedURLIn(videoID, file, exp, scope)
	}
}

// rewriteHLSManifest points every URI in a playlist back at this proxy. A URI
// that resolves to a file in the same directory as the manifest becomes
// /api/hls/{id}/{file}, or sign(file) (a signed URL) when sign is non-nil;
// anything else (another host or directory) is dropped from the URI line so it
// can never be fetched around the proxy.
func rewriteHLSManifest(body []byte, videoID int32, manifestURL *url.URL, sign func(file string) string) []byte {
	proxied := func(raw string) (string, bool) {
		ref, err := url.Parse(strings.TrimSpace(raw))
		if err != nil {
			return "", false
		}
		abs := manifestURL.ResolveReference(ref)
		if abs.Host != manifestURL.Host || path.Dir(abs.Path) != path.Dir(manifestURL.Path) {
			return "", false
		}
		name := path.Base(abs.Path)
		if !hlsSegmentName.MatchString(name) {
			return "", false
		}
		out := fmt.Sprintf("%s/%d/%s", hlsPathPrefix, videoID, name)
		if sign != nil {
			out = sign(name)
		}
		// Keep Restreamer's viewer session on the URI (see hlsSessionParam).
		// It is outside the signature, which covers the file and expiry only.
		if sess := abs.Query().Get(hlsSessionParam); hlsSessionID.MatchString(sess) {
			sep := "?"
			if strings.Contains(out, "?") {
				sep = "&"
			}
			out += sep + hlsSessionParam + "=" + sess
		}
		return out, true
	}

	lines := strings.Split(strings.ReplaceAll(string(body), "\r\n", "\n"), "\n")
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		switch {
		case trimmed == "":
		case strings.HasPrefix(trimmed, "#"):
			if idx := strings.Index(trimmed, `URI="`); idx >= 0 {
				start := idx + len(`URI="`)
				if end := strings.Index(trimmed[start:], `"`); end >= 0 {
					if p, ok := proxied(trimmed[start : start+end]); ok {
						lines[i] = trimmed[:start] + p + trimmed[start+end:]
					} else {
						lines[i] = trimmed[:start] + trimmed[start+end:]
					}
				}
			}
		default:
			if p, ok := proxied(trimmed); ok {
				lines[i] = p
			} else {
				lines[i] = "#"
			}
		}
	}
	return []byte(strings.Join(lines, "\n"))
}
