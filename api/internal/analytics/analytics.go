package analytics

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/sync/singleflight"
)

// NormalizeDays clamps any day window to the supported 7, 30, or 90 UTC days.
func NormalizeDays(days int) int {
	switch days {
	case 7, 30, 90:
		return days
	default:
		return 30
	}
}

// Report is the combined staff analytics response: exact Postgres ad/business
// counts plus live web traffic from self-hosted Umami when configured.
type Report struct {
	Days          int            `json:"days"`
	GeneratedAt   string         `json:"generated_at"`
	TrafficStatus string         `json:"traffic_status" enum:"ok,unconfigured,error"`
	Traffic       *TrafficReport `json:"traffic,omitempty"`
	Ads           AdReport       `json:"ads"`
	Business      BusinessReport `json:"business"`
	TopCameras    []CameraRank   `json:"top_cameras"`
}

// TrafficReport summarizes web traffic from Umami over the selected window.
type TrafficReport struct {
	ActiveVisitors int          `json:"active_visitors"`
	Pageviews      int          `json:"pageviews"`
	Visitors       int          `json:"visitors"`
	Visits         int          `json:"visits"`
	Bounces        int          `json:"bounces"`
	TotalTime      int          `json:"total_time"`
	PrevPageviews  int          `json:"prev_pageviews"`
	PrevVisitors   int          `json:"prev_visitors"`
	Daily          []TrafficDay `json:"daily"`
	TopPages       []MetricRow  `json:"top_pages"`
	TopReferrers   []MetricRow  `json:"top_referrers"`
	TopCountries   []MetricRow  `json:"top_countries"`
	TopDevices     []MetricRow  `json:"top_devices"`
	TopEvents      []MetricRow  `json:"top_events"`
}

// TrafficDay is one UTC day of pageviews and sessions from Umami.
type TrafficDay struct {
	Date      string `json:"date"`
	Pageviews int    `json:"pageviews"`
	Sessions  int    `json:"sessions"`
}

// MetricRow is one ranked label/count pair from Umami.
type MetricRow struct {
	Label string `json:"label"`
	Count int    `json:"count"`
}

// AdReport holds exact, unsampled ad impression and click counts from Postgres.
type AdReport struct {
	TotalImpressions int64           `json:"total_impressions"`
	TotalClicks      int64           `json:"total_clicks"`
	Daily            []AdDay         `json:"daily"`
	Campaigns        []AdCampaignRow `json:"campaigns"`
}

// AdDay is one UTC day of ad plays and clicks.
type AdDay struct {
	Date        string `json:"date"`
	Impressions int64  `json:"impressions"`
	Clicks      int64  `json:"clicks"`
}

// AdCampaignRow is one ad campaign's performance over the selected window.
type AdCampaignRow struct {
	AdID        int32  `json:"ad_id"`
	Name        string `json:"name"`
	Type        string `json:"type"`
	Scope       string `json:"scope"`
	Enabled     bool   `json:"enabled"`
	Impressions int64  `json:"impressions"`
	Clicks      int64  `json:"clicks"`
}

// BusinessReport holds commercial and lead totals from Postgres.
type BusinessReport struct {
	CompanyAccounts int64       `json:"company_accounts"`
	ActiveCameras   int64       `json:"active_cameras"`
	TotalViews      int64       `json:"total_views"`
	UnhandledLeads  int64       `json:"unhandled_leads"`
	LeadsByKind     []KindCount `json:"leads_by_kind"`
}

// KindCount is one submission kind and its count in the selected window.
type KindCount struct {
	Kind  string `json:"kind"`
	Count int64  `json:"count"`
}

// CameraRank is one entry in the top-cameras-by-views leaderboard.
type CameraRank struct {
	VideoID   int32  `json:"video_id"`
	Title     string `json:"title"`
	Location  string `json:"location"`
	StateName string `json:"state_name"`
	Views     int64  `json:"views"`
}

// TrafficSource fetches web traffic for a given day window.
type TrafficSource interface {
	Fetch(ctx context.Context, days int) (*TrafficReport, error)
}

const trafficBudget = 10 * time.Second

// Service builds the combined staff analytics report.
type Service struct {
	Pool    *pgxpool.Pool
	Traffic TrafficSource
	Now     func() time.Time
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

// Report queries Postgres inside a single read-only repeatable-read snapshot
// for exact ad, camera, and lead metrics and merges live web traffic from
// Umami when configured. Umami outages degrade gracefully so the staff console
// still sees exact ad billing and business numbers.
func (s *Service) Report(ctx context.Context, days int) (*Report, error) {
	days = NormalizeDays(days)
	now := s.now()
	since := now.AddDate(0, 0, -days)

	rep := &Report{
		Days:          days,
		GeneratedAt:   now.Format(time.RFC3339),
		TrafficStatus: "unconfigured",
		Ads: AdReport{
			Daily:     []AdDay{},
			Campaigns: []AdCampaignRow{},
		},
		Business: BusinessReport{
			LeadsByKind: []KindCount{},
		},
		TopCameras: []CameraRank{},
	}

	var (
		wg         sync.WaitGroup
		traffic    *TrafficReport
		trafficErr error
	)
	hasTraffic := s.Traffic != nil
	if uc, ok := s.Traffic.(*UmamiClient); ok && uc == nil {
		hasTraffic = false
	}

	tctx, cancelTraffic := context.WithTimeout(ctx, trafficBudget)
	defer cancelTraffic()

	if hasTraffic {
		wg.Add(1)
		go func() {
			defer wg.Done()
			traffic, trafficErr = s.Traffic.Fetch(tctx, days)
		}()
	}

	if s.Pool != nil {
		if err := s.fillPostgres(ctx, since, now, rep); err != nil {
			cancelTraffic()
			wg.Wait()
			return nil, err
		}
	}

	wg.Wait()
	if hasTraffic {
		if trafficErr != nil {
			slog.Warn("analytics: umami fetch failed", "days", days, "error", trafficErr)
			rep.TrafficStatus = "error"
		} else {
			rep.Traffic = traffic
			rep.TrafficStatus = "ok"
		}
	}
	return rep, nil
}

func (s *Service) fillPostgres(ctx context.Context, since, until time.Time, rep *Report) error {
	tx, err := s.Pool.BeginTx(ctx, pgx.TxOptions{
		IsoLevel:   pgx.RepeatableRead,
		AccessMode: pgx.ReadOnly,
	})
	if err != nil {
		return fmt.Errorf("analytics tx begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// 1. Daily ad impressions & clicks inside [since, until).
	rows, err := tx.Query(ctx, `
		SELECT to_char(date_trunc('day', created_at AT TIME ZONE 'UTC'), 'YYYY-MM-DD') AS day,
		       COUNT(*) FILTER (WHERE kind = 'impression')::bigint AS impressions,
		       COUNT(*) FILTER (WHERE kind = 'click')::bigint AS clicks
		FROM ad_impressions
		WHERE created_at >= $1 AND created_at < $2
		GROUP BY 1
		ORDER BY 1`, since, until)
	if err != nil {
		return fmt.Errorf("ad daily query: %w", err)
	}
	for rows.Next() {
		var d AdDay
		if err := rows.Scan(&d.Date, &d.Impressions, &d.Clicks); err != nil {
			rows.Close()
			return fmt.Errorf("ad daily scan: %w", err)
		}
		rep.Ads.TotalImpressions += d.Impressions
		rep.Ads.TotalClicks += d.Clicks
		rep.Ads.Daily = append(rep.Ads.Daily, d)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return fmt.Errorf("ad daily rows: %w", err)
	}

	// 2. Per-campaign ad breakdown inside the exact same [since, until) window.
	crows, err := tx.Query(ctx, `
		SELECT a.ad_id, a.name, a.type, a.enabled,
		       CASE
		         WHEN a.is_override THEN 'Global override'
		         WHEN v.title IS NOT NULL THEN v.title
		         WHEN sub.name IS NOT NULL THEN sub.name
		         WHEN st.name IS NOT NULL THEN st.name
		         ELSE 'Network-wide'
		       END AS scope_label,
		       COUNT(i.impression_id) FILTER (WHERE i.kind = 'impression')::bigint AS impressions,
		       COUNT(i.impression_id) FILTER (WHERE i.kind = 'click')::bigint AS clicks
		FROM ads a
		LEFT JOIN states st ON st.state_id = a.state_id
		LEFT JOIN sublocations sub ON sub.sublocation_id = a.sublocation_id
		LEFT JOIN videos v ON v.video_id = a.video_id
		LEFT JOIN ad_impressions i ON i.ad_id = a.ad_id AND i.created_at >= $1 AND i.created_at < $2
		GROUP BY a.ad_id, a.name, a.type, a.enabled, a.is_override, v.title, sub.name, st.name
		ORDER BY impressions DESC, clicks DESC, a.ad_id DESC`, since, until)
	if err != nil {
		return fmt.Errorf("ad campaigns query: %w", err)
	}
	for crows.Next() {
		var c AdCampaignRow
		if err := crows.Scan(&c.AdID, &c.Name, &c.Type, &c.Enabled, &c.Scope, &c.Impressions, &c.Clicks); err != nil {
			crows.Close()
			return fmt.Errorf("ad campaigns scan: %w", err)
		}
		rep.Ads.Campaigns = append(rep.Ads.Campaigns, c)
	}
	crows.Close()
	if err := crows.Err(); err != nil {
		return fmt.Errorf("ad campaigns rows: %w", err)
	}

	// 3. Top 10 active cameras by lifetime views.
	vrows, err := tx.Query(ctx, `
		SELECT v.video_id, v.title, COALESCE(sub.name, ''), COALESCE(st.name, ''), v.view_count
		FROM videos v
		LEFT JOIN sublocations sub ON sub.sublocation_id = v.sublocation_id
		LEFT JOIN states st ON st.state_id = v.state_id
		WHERE v.status = 'active'
		ORDER BY v.view_count DESC, v.title
		LIMIT 10`)
	if err != nil {
		return fmt.Errorf("top cameras query: %w", err)
	}
	for vrows.Next() {
		var c CameraRank
		if err := vrows.Scan(&c.VideoID, &c.Title, &c.Location, &c.StateName, &c.Views); err != nil {
			vrows.Close()
			return fmt.Errorf("top cameras scan: %w", err)
		}
		rep.TopCameras = append(rep.TopCameras, c)
	}
	vrows.Close()
	if err := vrows.Err(); err != nil {
		return fmt.Errorf("top cameras rows: %w", err)
	}

	// 4. Network & business totals.
	if err := tx.QueryRow(ctx, `
		SELECT COUNT(*)::bigint, COALESCE(SUM(view_count), 0)::bigint
		FROM videos
		WHERE status = 'active'`).Scan(&rep.Business.ActiveCameras, &rep.Business.TotalViews); err != nil {
		return fmt.Errorf("camera totals query: %w", err)
	}
	if err := tx.QueryRow(ctx, `
		SELECT COUNT(*)::bigint FROM accounts WHERE personal_owner_id IS NULL`).Scan(&rep.Business.CompanyAccounts); err != nil {
		return fmt.Errorf("company accounts query: %w", err)
	}
	if err := tx.QueryRow(ctx, `
		SELECT COUNT(*)::bigint FROM submissions WHERE NOT handled`).Scan(&rep.Business.UnhandledLeads); err != nil {
		return fmt.Errorf("unhandled leads query: %w", err)
	}

	lrows, err := tx.Query(ctx, `
		SELECT kind, COUNT(*)::bigint
		FROM submissions
		WHERE created_at >= $1 AND created_at < $2
		GROUP BY kind
		ORDER BY 2 DESC, 1`, since, until)
	if err != nil {
		return fmt.Errorf("leads by kind query: %w", err)
	}
	for lrows.Next() {
		var kc KindCount
		if err := lrows.Scan(&kc.Kind, &kc.Count); err != nil {
			lrows.Close()
			return fmt.Errorf("leads by kind scan: %w", err)
		}
		rep.Business.LeadsByKind = append(rep.Business.LeadsByKind, kc)
	}
	lrows.Close()
	return lrows.Err()
}

// ── Self-hosted Umami v3 API client ──────────────────────────────────

const (
	umamiCacheTTL = 60 * time.Second
	umamiTimeout  = 8 * time.Second
)

type cachedTraffic struct {
	report  *TrafficReport
	expires time.Time
}

// UmamiClient reads traffic metrics for one website from a self-hosted Umami
// instance using a dedicated least-privilege viewer account. Tokens, logins,
// and report snapshots are coalesced via singleflight and cached in memory.
type UmamiClient struct {
	BaseURL   string
	WebsiteID string
	Username  string
	Password  string
	HTTP      *http.Client
	Now       func() time.Time
	CacheTTL  time.Duration

	mu      sync.Mutex
	token   string
	cache   map[int]cachedTraffic
	fetchSF singleflight.Group
	loginSF singleflight.Group
}

func defaultUmamiHTTPClient() *http.Client {
	return &http.Client{
		Timeout: umamiTimeout,
		// Never follow redirects: prevents replaying login credentials or
		// bearer tokens to another origin on 307/308 responses.
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// NewUmamiClient returns nil unless all four settings are present and baseURL
// is a valid http(s) URL with a host.
func NewUmamiClient(baseURL, websiteID, username, password string) *UmamiClient {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	websiteID = strings.TrimSpace(websiteID)
	username = strings.TrimSpace(username)
	password = strings.TrimSpace(password)
	if baseURL == "" || websiteID == "" || username == "" || password == "" {
		return nil
	}
	parsed, err := url.Parse(baseURL)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return nil
	}
	return &UmamiClient{
		BaseURL:   baseURL,
		WebsiteID: websiteID,
		Username:  username,
		Password:  password,
		HTTP:      defaultUmamiHTTPClient(),
		CacheTTL:  umamiCacheTTL,
		cache:     make(map[int]cachedTraffic),
	}
}

func (u *UmamiClient) now() time.Time {
	if u.Now != nil {
		return u.Now().UTC()
	}
	return time.Now().UTC()
}

func (u *UmamiClient) httpClient() *http.Client {
	if u.HTTP != nil {
		return u.HTTP
	}
	return defaultUmamiHTTPClient()
}

func (u *UmamiClient) cacheTTL() time.Duration {
	if u.CacheTTL > 0 {
		return u.CacheTTL
	}
	return umamiCacheTTL
}

// Fetch returns traffic statistics for the last `days` UTC days.
func (u *UmamiClient) Fetch(ctx context.Context, days int) (*TrafficReport, error) {
	if u == nil {
		return nil, errors.New("umami client is nil")
	}
	days = NormalizeDays(days)
	now := u.now()

	if rep := u.cached(days, now); rep != nil {
		return rep, nil
	}

	key := strconv.Itoa(days)
	val, err, _ := u.fetchSF.Do(key, func() (any, error) {
		freshNow := u.now()
		if rep := u.cached(days, freshNow); rep != nil {
			return rep, nil
		}
		return u.fetchUncached(ctx, days, freshNow)
	})
	if err != nil {
		return nil, err
	}
	return val.(*TrafficReport), nil
}

func (u *UmamiClient) cached(days int, now time.Time) *TrafficReport {
	u.mu.Lock()
	defer u.mu.Unlock()
	if entry, ok := u.cache[days]; ok && now.Before(entry.expires) {
		return entry.report
	}
	return nil
}

func (u *UmamiClient) fetchUncached(ctx context.Context, days int, now time.Time) (*TrafficReport, error) {
	if _, err := u.ensureToken(ctx, ""); err != nil {
		return nil, err
	}

	endMs := now.UnixMilli()
	startMs := now.AddDate(0, 0, -days).UnixMilli()
	base := fmt.Sprintf("/api/websites/%s", url.PathEscape(u.WebsiteID))
	rangeQS := fmt.Sprintf("startAt=%d&endAt=%d", startMs, endMs)

	type umamiActive struct {
		Visitors int `json:"visitors"`
	}
	type umamiStats struct {
		Pageviews  int `json:"pageviews"`
		Visitors   int `json:"visitors"`
		Visits     int `json:"visits"`
		Bounces    int `json:"bounces"`
		TotalTime  int `json:"totaltime"`
		Comparison struct {
			Pageviews int `json:"pageviews"`
			Visitors  int `json:"visitors"`
		} `json:"comparison"`
	}
	type umamiPoint struct {
		X string `json:"x"`
		Y int    `json:"y"`
	}
	type umamiPageviews struct {
		Pageviews []umamiPoint `json:"pageviews"`
		Sessions  []umamiPoint `json:"sessions"`
	}
	type umamiMetric struct {
		X string `json:"x"`
		Y int    `json:"y"`
	}

	var (
		active    umamiActive
		stats     umamiStats
		pv        umamiPageviews
		pages     []umamiMetric
		referrers []umamiMetric
		countries []umamiMetric
		devices   []umamiMetric
		events    []umamiMetric
		errs      [8]error
		wg        sync.WaitGroup
	)
	names := [8]string{"active", "stats", "pageviews", "path", "referrer", "country", "device", "event"}

	fetchOne := func(idx int, label, path string, dst any) {
		defer wg.Done()
		errs[idx] = u.getJSON(ctx, label, path, dst)
	}

	wg.Add(8)
	go fetchOne(0, names[0], base+"/active", &active)
	go fetchOne(1, names[1], base+"/stats?"+rangeQS, &stats)
	go fetchOne(2, names[2], base+"/pageviews?"+rangeQS+"&unit=day&timezone=UTC", &pv)
	go fetchOne(3, names[3], base+"/metrics?"+rangeQS+"&type=path&limit=10", &pages)
	go fetchOne(4, names[4], base+"/metrics?"+rangeQS+"&type=referrer&limit=10", &referrers)
	go fetchOne(5, names[5], base+"/metrics?"+rangeQS+"&type=country&limit=8", &countries)
	go fetchOne(6, names[6], base+"/metrics?"+rangeQS+"&type=device&limit=6", &devices)
	go fetchOne(7, names[7], base+"/metrics?"+rangeQS+"&type=event&limit=10", &events)
	wg.Wait()

	// Both stats and pageviews are core: fail the traffic snapshot if either fails.
	if errs[1] != nil {
		return nil, errs[1]
	}
	if errs[2] != nil {
		return nil, errs[2]
	}

	partial := false
	for i, err := range errs {
		if err != nil {
			partial = true
			slog.Warn("analytics: umami metric unavailable", "metric", names[i], "error", err)
		}
	}

	sessByDay := make(map[string]int, len(pv.Sessions))
	for _, s := range pv.Sessions {
		sessByDay[shortDate(s.X)] = s.Y
	}
	daily := make([]TrafficDay, 0, len(pv.Pageviews))
	for _, p := range pv.Pageviews {
		d := shortDate(p.X)
		daily = append(daily, TrafficDay{
			Date:      d,
			Pageviews: p.Y,
			Sessions:  sessByDay[d],
		})
	}

	toRows := func(in []umamiMetric) []MetricRow {
		out := make([]MetricRow, 0, len(in))
		for _, m := range in {
			label := strings.TrimSpace(m.X)
			if label == "" {
				label = "(direct)"
			}
			out = append(out, MetricRow{Label: label, Count: m.Y})
		}
		return out
	}

	rep := &TrafficReport{
		ActiveVisitors: active.Visitors,
		Pageviews:      stats.Pageviews,
		Visitors:       stats.Visitors,
		Visits:         stats.Visits,
		Bounces:        stats.Bounces,
		TotalTime:      stats.TotalTime,
		PrevPageviews:  stats.Comparison.Pageviews,
		PrevVisitors:   stats.Comparison.Visitors,
		Daily:          daily,
		TopPages:       toRows(pages),
		TopReferrers:   toRows(referrers),
		TopCountries:   toRows(countries),
		TopDevices:     toRows(devices),
		TopEvents:      toRows(events),
	}

	// Only cache complete snapshots so transient metric errors recover immediately.
	if !partial {
		u.mu.Lock()
		if u.cache == nil {
			u.cache = make(map[int]cachedTraffic)
		}
		u.cache[days] = cachedTraffic{report: rep, expires: now.Add(u.cacheTTL())}
		u.mu.Unlock()
	}
	return rep, nil
}

func shortDate(raw string) string {
	if len(raw) >= 10 {
		return raw[:10]
	}
	return raw
}

var errUnauthorized = errors.New("umami unauthorized")

func (u *UmamiClient) getJSON(ctx context.Context, metric, path string, dst any) error {
	tok, err := u.ensureToken(ctx, "")
	if err != nil {
		return err
	}
	err = u.doGet(ctx, metric, path, tok, dst)
	if errors.Is(err, errUnauthorized) {
		tok, err = u.ensureToken(ctx, tok)
		if err != nil {
			return err
		}
		return u.doGet(ctx, metric, path, tok, dst)
	}
	return err
}

func (u *UmamiClient) doGet(ctx context.Context, metric, path, tok string, dst any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.BaseURL+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Accept", "application/json")
	resp, err := u.httpClient().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return errUnauthorized
	}
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("umami %s: status %d", metric, resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(dst)
}

// ensureToken returns the cached JWT unless empty or equal to staleToken,
// coalescing concurrent refreshes through singleflight so parallel 401s trigger
// at most one login request.
func (u *UmamiClient) ensureToken(ctx context.Context, staleToken string) (string, error) {
	u.mu.Lock()
	if u.token != "" && u.token != staleToken {
		tok := u.token
		u.mu.Unlock()
		return tok, nil
	}
	u.mu.Unlock()

	val, err, _ := u.loginSF.Do("login", func() (any, error) {
		u.mu.Lock()
		if u.token != "" && u.token != staleToken {
			tok := u.token
			u.mu.Unlock()
			return tok, nil
		}
		u.mu.Unlock()

		payload, err := json.Marshal(map[string]string{
			"username": u.Username,
			"password": u.Password,
		})
		if err != nil {
			return "", err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.BaseURL+"/api/auth/login", bytes.NewReader(payload))
		if err != nil {
			return "", err
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := u.httpClient().Do(req)
		if err != nil {
			return "", err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			return "", fmt.Errorf("umami login: status %d", resp.StatusCode)
		}
		var out struct {
			Token string `json:"token"`
		}
		if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&out); err != nil {
			return "", err
		}
		if out.Token == "" {
			return "", errors.New("umami login returned empty token")
		}

		u.mu.Lock()
		u.token = out.Token
		u.mu.Unlock()
		return out.Token, nil
	})
	if err != nil {
		return "", err
	}
	return val.(string), nil
}
