package handler

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/brandon-relentnet/nationcam/api/internal/billing"
	"github.com/brandon-relentnet/nationcam/api/internal/db"
	"github.com/brandon-relentnet/nationcam/api/internal/middleware"
	"github.com/brandon-relentnet/nationcam/api/internal/plans"
	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Signed HLS access (DAN-242). Nothing under /api/hls/{video_id}/ (except the
// public poster.jpg) is served without an HMAC-SHA256 signature over
// (video_id, path, exp) made with HLS_SIGNING_KEY. Two shapes carry it:
//
//   - Player token — header `X-HLS-Token: {exp}.{sig}`, path "*" (any file of
//     that camera), ~5 min. Issued by the uncached GET /videos/{id}/stream-token
//     and renewed by StreamPlayer before it expires; hls.js attaches it to every
//     manifest and segment request (xhrSetup). These requests must also pass
//     the Referer/Origin gate. A URL copied from the page carries no token at
//     all, and a copied token dies within minutes.
//   - Signed URL — query `?exp=…&sig=…`, path = the exact file name. Used by
//     the public stream.m3u8 302 (manifest valid hlsRedirectTTL) and by the
//     native-HLS fallback in StreamPlayer. The proxy rewrites such a manifest
//     with a signed URI per entry: playlists inherit the manifest's exp,
//     segments get min(now+hlsSegmentURLTTL, manifest exp), refreshed on every
//     manifest fetch. These requests skip the Referer gate: their consumers
//     (third-party HLS players behind stream.m3u8) send no nationcam Referer,
//     and the path-bound, expiring signature is the gate.
//
// Private cameras (DAN-205) use the same two shapes with a private scope: the
// signed path is "private/" + file (or "private/*" for a player token), so a
// signature issued while a camera was public stops working the moment it
// turns private (and the other way round), and a private signed URL can never
// live longer than hlsNativeTTL. Private signatures are only minted by
// GET /videos/{id}/stream-token after CanViewCamera; stream.m3u8 never issues
// one.

const (
	// hlsTokenTTL is the player token's lifetime. StreamPlayer renews it a
	// minute before expiry, so a live viewer watches for hours.
	hlsTokenTTL = 5 * time.Minute
	// hlsSegmentURLTTL bounds a signed segment/init URI emitted into a signed
	// manifest. A live player refetches the manifest every target duration,
	// so each segment URI it holds is at most a few seconds old.
	hlsSegmentURLTTL = 2 * time.Minute
	// hlsRedirectTTL is the manifest lifetime handed out by the public
	// stream.m3u8 302. Third-party consumers re-resolve that stable URL each
	// time they start playback; 12 h covers a long viewing session (a wall
	// display left on through a working day) while a URL copied out of the
	// redirect dies the same day.
	hlsRedirectTTL = 12 * time.Hour
	// hlsNativeTTL is the signed manifest lifetime for our own player on
	// browsers without MSE/MMS (old iOS Safari), which cannot attach a header
	// and keep reloading the same manifest URL.
	hlsNativeTTL = 1 * time.Hour
	// hlsClockSkew is how far past exp a signature is still accepted.
	hlsClockSkew = 30 * time.Second
	// hlsMaxLifetime rejects an exp further out than any URL we issue (plus
	// skew), so a signature can never be valid for longer than designed.
	hlsMaxLifetime = hlsRedirectTTL + time.Minute

	hlsTokenHeader = "X-HLS-Token"
	hlsScopeAll    = "*"
	// hlsPrivateScope prefixes the signed path of a private camera's tokens
	// and URLs. A file name or "*" never contains a slash, so the two scopes
	// cannot collide.
	hlsPrivateScope = "private/"
	// hlsStaffScope prefixes the signed path of a token or URL issued to
	// NationCam staff for a private camera whose account is frozen for
	// non-payment (DAN-627). The proxy refuses a private-scope signature for
	// such a camera, so a member's token dies with the freeze; staff, who
	// still support the account, get this scope instead. It is only ever
	// minted by stream-token for a caller with the admin permission.
	hlsStaffScope = "staff/"
	// hlsPrivateMaxLifetime caps a private signature's exp: nothing private
	// is issued for longer than the native-HLS manifest.
	hlsPrivateMaxLifetime = hlsNativeTTL + time.Minute
)

// hlsScoped is the signed path for file in the given scope.
func hlsScoped(file string, private bool) string {
	if private {
		return hlsPrivateScope + file
	}
	return file
}

// hlsScopePrefix is the signed-path prefix for a camera's scope: none for a
// public camera, hlsPrivateScope for a private one, hlsStaffScope for a
// private one watched by staff while its account is frozen.
func hlsScopePrefix(private, staff bool) string {
	switch {
	case staff:
		return hlsStaffScope
	case private:
		return hlsPrivateScope
	}
	return ""
}

var (
	errHLSUnsigned = errors.New("missing stream signature")
	errHLSBadSig   = errors.New("invalid stream signature")
	errHLSExpired  = errors.New("stream link expired")
)

// hlsNow is the clock used for signing and verification (tests move it).
var hlsNow = time.Now

type hlsSigner struct{ key []byte }

var hlsSignerPtr atomic.Pointer[hlsSigner]

func init() {
	// A process that never calls SetHLSSigningKey (tests) still signs and
	// verifies consistently with a random key.
	_, _ = SetHLSSigningKey("")
}

// SetHLSSigningKey installs the HMAC key for signed HLS URLs. An empty key
// generates a random 32-byte key, valid for this process only; generated
// reports that so main can log it.
func SetHLSSigningKey(key string) (generated bool, err error) {
	k := []byte(key)
	if len(k) == 0 {
		k = make([]byte, 32)
		if _, err := rand.Read(k); err != nil {
			return true, fmt.Errorf("generate HLS signing key: %w", err)
		}
		generated = true
	}
	hlsSignerPtr.Store(&hlsSigner{key: k})
	return generated, nil
}

func currentHLSSigner() *hlsSigner { return hlsSignerPtr.Load() }

func (s *hlsSigner) mac(videoID int32, p string, exp int64) []byte {
	m := hmac.New(sha256.New, s.key)
	// Newline-separated: neither an id, a strict file name nor an integer can
	// contain one, so fields cannot bleed into each other.
	fmt.Fprintf(m, "nc-hls-v1\n%d\n%s\n%d", videoID, p, exp)
	return m.Sum(nil)
}

func (s *hlsSigner) sign(videoID int32, p string, exp int64) string {
	return base64.RawURLEncoding.EncodeToString(s.mac(videoID, p, exp))
}

// verify checks sig (constant-time) and exp against now, allowing
// hlsClockSkew past expiry.
func (s *hlsSigner) verify(videoID int32, p string, exp int64, sig string, now time.Time) error {
	if sig == "" {
		return errHLSUnsigned
	}
	raw, err := base64.RawURLEncoding.DecodeString(sig)
	if err != nil || !hmac.Equal(raw, s.mac(videoID, p, exp)) {
		return errHLSBadSig
	}
	if now.After(time.Unix(exp, 0).Add(hlsClockSkew)) {
		return errHLSExpired
	}
	if time.Unix(exp, 0).After(now.Add(hlsMaxLifetime)) {
		return errHLSBadSig
	}
	return nil
}

// verifyScoped checks sig for file in either scope and reports which one it
// was signed for. A private signature is also held to hlsPrivateMaxLifetime.
func (s *hlsSigner) verifyScoped(videoID int32, file string, exp int64, sig string, now time.Time) (private bool, err error) {
	err = s.verify(videoID, file, exp, sig, now)
	if !errors.Is(err, errHLSBadSig) {
		return false, err
	}
	if perr := s.verify(videoID, hlsScoped(file, true), exp, sig, now); perr != nil {
		if errors.Is(perr, errHLSBadSig) {
			return false, err
		}
		return true, perr
	}
	if time.Unix(exp, 0).After(now.Add(hlsPrivateMaxLifetime)) {
		return true, errHLSBadSig
	}
	return true, nil
}

// verifyAnyScope is verifyScoped that also accepts the staff scope
// (DAN-627). A staff signature is a private one (staff implies private) and
// is held to the same lifetime.
func (s *hlsSigner) verifyAnyScope(videoID int32, file string, exp int64, sig string, now time.Time) (private, staff bool, err error) {
	private, err = s.verifyScoped(videoID, file, exp, sig, now)
	if !errors.Is(err, errHLSBadSig) {
		return private, false, err
	}
	if serr := s.verify(videoID, hlsStaffScope+file, exp, sig, now); serr != nil {
		if errors.Is(serr, errHLSBadSig) {
			return false, false, err
		}
		return true, true, serr
	}
	if time.Unix(exp, 0).After(now.Add(hlsPrivateMaxLifetime)) {
		return true, true, errHLSBadSig
	}
	return true, true, nil
}

// playerTokenIn and signedURLIn are the two shapes for a scope prefix (see
// hlsScopePrefix).
func (s *hlsSigner) playerTokenIn(videoID int32, exp int64, prefix string) string {
	return strconv.FormatInt(exp, 10) + "." + s.sign(videoID, prefix+hlsScopeAll, exp)
}

func (s *hlsSigner) signedURLIn(videoID int32, file string, exp int64, prefix string) string {
	q := url.Values{}
	q.Set("exp", strconv.FormatInt(exp, 10))
	q.Set("sig", s.sign(videoID, prefix+file, exp))
	return fmt.Sprintf("%s/%d/%s?%s", hlsPathPrefix, videoID, file, q.Encode())
}

// verifyPlayerTokenAnyScope checks a player token of any scope.
func (s *hlsSigner) verifyPlayerTokenAnyScope(videoID int32, tok string, now time.Time) (private, staff bool, err error) {
	if tok == "" {
		return false, false, errHLSUnsigned
	}
	expStr, sig, ok := strings.Cut(tok, ".")
	if !ok {
		return false, false, errHLSBadSig
	}
	exp, err := strconv.ParseInt(expStr, 10, 64)
	if err != nil {
		return false, false, errHLSBadSig
	}
	return s.verifyAnyScope(videoID, hlsScopeAll, exp, sig, now)
}

// playableService is what a camera's account gets right now (plans.Resolve),
// read from the columns that come with its source.
func playableService(src db.GetPlayableVideoSourceRow, now time.Time) plans.Service {
	return billing.Columns{HasAccount: src.AccountID != nil, Status: src.BillingStatus, GraceEndsAt: src.GraceEndsAt,
		Override: src.ServiceOverride, OverrideUntil: src.ServiceOverrideUntil}.Resolve(now)
}

// playerToken is the X-HLS-Token value for a public camera: "{exp}.{sig}"
// over path "*".
func (s *hlsSigner) playerToken(videoID int32, exp int64) string {
	return s.playerTokenScoped(videoID, exp, false)
}

// playerTokenScoped is playerToken in the given scope (private: signed over
// "private/*").
func (s *hlsSigner) playerTokenScoped(videoID int32, exp int64, private bool) string {
	return strconv.FormatInt(exp, 10) + "." + s.sign(videoID, hlsScoped(hlsScopeAll, private), exp)
}

// verifyPlayerToken checks a public-scope player token.
func (s *hlsSigner) verifyPlayerToken(videoID int32, tok string, now time.Time) error {
	private, err := s.verifyPlayerTokenScoped(videoID, tok, now)
	if err == nil && private {
		return errHLSBadSig
	}
	return err
}

// verifyPlayerTokenScoped checks a player token of either scope and reports
// which one it carries.
func (s *hlsSigner) verifyPlayerTokenScoped(videoID int32, tok string, now time.Time) (private bool, err error) {
	if tok == "" {
		return false, errHLSUnsigned
	}
	expStr, sig, ok := strings.Cut(tok, ".")
	if !ok {
		return false, errHLSBadSig
	}
	exp, err := strconv.ParseInt(expStr, 10, 64)
	if err != nil {
		return false, errHLSBadSig
	}
	return s.verifyScoped(videoID, hlsScopeAll, exp, sig, now)
}

// signedURL is /api/hls/{id}/{file}?exp=…&sig=… with the signature bound to
// that exact file (public scope).
func (s *hlsSigner) signedURL(videoID int32, file string, exp int64) string {
	return s.signedURLScoped(videoID, file, exp, false)
}

// signedURLScoped is signedURL in the given scope: same URL shape, only the
// signed path differs.
func (s *hlsSigner) signedURLScoped(videoID int32, file string, exp int64, private bool) string {
	q := url.Values{}
	q.Set("exp", strconv.FormatInt(exp, 10))
	q.Set("sig", s.sign(videoID, hlsScoped(file, private), exp))
	return fmt.Sprintf("%s/%d/%s?%s", hlsPathPrefix, videoID, file, q.Encode())
}

// hlsSignedManifestURL is the public signed manifest URL for a camera, valid
// for ttl.
func hlsSignedManifestURL(videoID int32, ttl time.Duration) string {
	return hlsSignedManifestURLScoped(videoID, ttl, false)
}

func hlsSignedManifestURLScoped(videoID int32, ttl time.Duration, private bool) string {
	return currentHLSSigner().signedURLScoped(videoID, "index.m3u8", hlsNow().Add(ttl).Unix(), private)
}

// HLSStreamToken handles GET /videos/{id}/stream-token, the uncached endpoint
// our player calls at mount and again before each token expires. It answers
// 404 for a camera that is not live (pending, inactive, rejected) or not
// proxied (external sources need no token).
//
// A private camera (DAN-205) needs a signed-in caller that CanViewCamera says
// yes to: 401 without a bearer token, 404 to anyone else (so a non-member
// cannot tell it exists). Its token and signed manifest URL are private-scope
// (see the top of this file); they play through /api/hls exactly as a public
// camera's do.
//
// A private camera whose account's service is off (frozen for non-payment,
// DAN-627) is refused to its members with 403 and the reason: they know the
// camera exists, and need to know why it stopped. NationCam staff still get
// a token, in the staff scope, so they can support the account. A public
// camera is not affected by its account's billing at all.
func HLSStreamToken(pool *pgxpool.Pool) http.HandlerFunc {
	return newHLSStreamToken(pgHLSStore{pool})
}

type hlsStreamTokenResponse struct {
	VideoID    int32  `json:"video_id"`
	Token      string `json:"token"`
	Header     string `json:"header"`
	ExpiresAt  string `json:"expires_at"`
	TTLSeconds int    `json:"ttl_seconds"`
	// ManifestURL is what hls.js loads, sending Token in Header on every
	// request.
	ManifestURL string `json:"manifest_url"`
	// SignedManifestURL is for players that cannot set a header (native HLS
	// in old Safari): a signed URL valid NativeTTLSeconds.
	SignedManifestURL string `json:"signed_manifest_url"`
	NativeTTLSeconds  int    `json:"native_ttl_seconds"`
}

func newHLSStreamToken(store hlsStore) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 32)
		if err != nil || id <= 0 {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "camera not found"})
			return
		}
		ctx := r.Context()
		staff := false
		src, err := store.PlayableVideoSource(ctx, int32(id))
		if err != nil {
			if !errors.Is(err, pgx.ErrNoRows) {
				slog.Warn("hls: token lookup failed", "video_id", id, "err", err)
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "lookup failed"})
				return
			}
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "camera not found"})
			return
		}
		if src.Private {
			user := middleware.UserID(ctx)
			if user == "" {
				writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized", "detail": "sign in required"})
				return
			}
			ok, err := CanViewCamera(ctx, store, user, middleware.IsAdmin(ctx), int32(id))
			if err != nil {
				slog.Warn("hls: token access check failed", "video_id", id, "err", err)
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "lookup failed"})
				return
			}
			if !ok {
				writeJSON(w, http.StatusNotFound, map[string]string{"error": "camera not found"})
				return
			}
			if !playableService(src, hlsNow()).PrivateOn {
				if !middleware.IsAdmin(ctx) {
					writeJSON(w, http.StatusForbidden, map[string]string{"error": "forbidden", "detail": billing.FrozenViewing})
					return
				}
				staff = true
			}
		}
		if !memfsHLS.MatchString(src.Src) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "camera has no proxied stream"})
			return
		}
		signer := currentHLSSigner()
		exp := hlsNow().Add(hlsTokenTTL)
		scope := hlsScopePrefix(src.Private, staff)
		writeJSON(w, http.StatusOK, hlsStreamTokenResponse{
			VideoID:           int32(id),
			Token:             signer.playerTokenIn(int32(id), exp.Unix(), scope),
			Header:            hlsTokenHeader,
			ExpiresAt:         exp.UTC().Format(time.RFC3339),
			TTLSeconds:        int(hlsTokenTTL / time.Second),
			ManifestURL:       hlsPublicSrc(int32(id), src.Src),
			SignedManifestURL: signer.signedURLIn(int32(id), "index.m3u8", hlsNow().Add(hlsNativeTTL).Unix(), scope),
			NativeTTLSeconds:  int(hlsNativeTTL / time.Second),
		})
	}
}
