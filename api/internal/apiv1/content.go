package apiv1

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/brandon-relentnet/nationcam/api/internal/db"
)

// Content admin (DAN-584): what NationCam staff write around the cameras:
// ads, field notes, events, audio stations, and the inbox of public forms.
// Like the Staff operations every one needs the admin scope, so all are
// sign-in only. The catalogue serves the public side of the same rows.

const tagContent = "Content"

// Cache families a content write drops (Deps.ContentChanged). They are the
// key prefixes the unversioned routes flush for the same write.
const (
	FamilyAds    = "ads"
	FamilyPosts  = "posts"
	FamilyEvents = "events"
	FamilyAudio  = "audio"
)

// ContentRules are the checks the unversioned content routes apply before a
// write. The server passes its own, so both surfaces accept and refuse the
// same things. Each tidies the row in place (trimming, defaults, clearing
// fields that do not belong to the chosen type) and returns "" or what is
// wrong with it, in the unversioned routes' words.
type ContentRules struct {
	Ad func(*db.CreateAdParams) string
	// Post also decides published_at: it arrives as the stored value (unset
	// for a new note) and leaves as the value to store, so publishing fills
	// it the first time only.
	Post         func(*db.CreatePostParams) string
	Event        func(*db.CreateEventParams) string
	AudioStation func(*db.CreateAudioStationParams) string
}

// contentOp is the registration every content operation shares.
func contentOp(id, method, path, summary, description string) huma.Operation {
	return huma.Operation{
		OperationID: id, Method: method, Path: path, Summary: summary,
		Description: "NationCam staff only. " + description,
		Tags:        []string{tagContent},
		Security:    requires(ScopeAdmin),
		Metadata:    map[string]any{"session_only": true},
	}
}

func (d Deps) contentChanged(ctx context.Context, family string) {
	if d.ContentChanged != nil {
		d.ContentChanged(ctx, family)
	}
}

// v1Words puts a rule's message into v1's names.
var v1Words = strings.NewReplacer(
	"sublocation_id", "location_id", "video_id", "camera_id",
	"sublocation", "location", "URL", "address",
)

// ruleProblem turns what a content rule said into a 422 that points at the
// field the message starts with ("ends_at must be after starts_at").
func ruleProblem(ctx context.Context, problem string) error {
	problem = v1Words.Replace(problem)
	field := "body"
	word, _, _ := strings.Cut(problem, " ")
	switch word {
	case "name", "type", "video_url", "html_code", "placement", "click_url", "weight", "starts_at", "ends_at",
		"title", "body_md", "excerpt", "cover_url", "status", "description_md", "url", "location_id", "camera_id", "stream_url":
		field = "body." + word
	}
	return invalid(ctx, field, problem)
}

func noRules(ctx context.Context) error {
	return fail(ctx, http.StatusServiceUnavailable, "content editing is not set up on this server")
}

// page cuts one page out of a list the database returned whole. The content
// tables are small and their queries order them newest first, so the cursor
// is a position in that order.
func page[T any](ctx context.Context, rows []T, limit int, cursor string) ([]T, string, error) {
	offset, err := offsetCursor(ctx, cursor)
	if err != nil {
		return nil, "", err
	}
	if limit == 0 {
		limit = defaultPageSize
	}
	if int(offset) >= len(rows) {
		return []T{}, "", nil
	}
	rows = rows[offset:]
	next := ""
	if len(rows) > limit {
		rows = rows[:limit]
		next = encodeCursor(offset + int32(limit))
	}
	return rows, next, nil
}

func timePtr(t pgtype.Timestamptz) *time.Time {
	if !t.Valid {
		return nil
	}
	u := t.Time.UTC()
	return &u
}

func pgTime(t *time.Time) pgtype.Timestamptz {
	if t == nil {
		return pgtype.Timestamptz{}
	}
	return pgtype.Timestamptz{Time: *t, Valid: true}
}

// setTime applies an optional time: left out leaves cur, null clears it.
func setTime(cur pgtype.Timestamptz, o optional[time.Time]) pgtype.Timestamptz {
	switch {
	case !o.Sent:
		return cur
	case o.Null:
		return pgtype.Timestamptz{}
	}
	return pgtype.Timestamptz{Time: o.Value, Valid: true}
}

// setID applies an optional id the same way.
func setID(cur *int32, o optional[int32]) *int32 {
	switch {
	case !o.Sent:
		return cur
	case o.Null:
		return nil
	}
	v := o.Value
	return &v
}

// ── Ads ──────────────────────────────────────────────────────────────

// StaffAd is an ad as staff manage it, with what it has billed.
type StaffAd struct {
	ID           int32      `json:"id"`
	Name         string     `json:"name"`
	Type         string     `json:"type" enum:"preroll_video,banner_html"`
	VideoURL     string     `json:"video_url" doc:"The video, for a pre-roll; empty for a banner"`
	HTMLCode     string     `json:"html_code" doc:"The creative, for a banner; empty for a pre-roll"`
	Placement    string     `json:"placement" doc:"left, right or mobile for a banner; empty for a pre-roll"`
	ClickURL     string     `json:"click_url" doc:"Where a click goes; may be empty"`
	Weight       int32      `json:"weight" doc:"Its share of the draw among the ads sold for the same page"`
	StartsAt     *time.Time `json:"starts_at,omitempty" doc:"Absent: from now"`
	EndsAt       *time.Time `json:"ends_at,omitempty" doc:"Absent: until switched off"`
	Enabled      bool       `json:"enabled"`
	IsOverride   bool       `json:"is_override" doc:"A pre-roll that beats every other ad everywhere while it runs"`
	StateID      *int32     `json:"state_id,omitempty" doc:"Sold for a state. At most one of the three ids is set; none means everywhere"`
	LocationID   *int32     `json:"location_id,omitempty" doc:"Sold for a location"`
	CameraID     *int32     `json:"camera_id,omitempty" doc:"Sold for a camera"`
	StateName    string     `json:"state_name,omitempty"`
	LocationName string     `json:"location_name,omitempty"`
	CameraName   string     `json:"camera_name,omitempty"`
	Impressions  int64      `json:"impressions" doc:"Times it was shown, exactly: these bill the advertiser"`
	Clicks       int64      `json:"clicks"`
	CreatedBy    string     `json:"created_by"`
	CreatedAt    time.Time  `json:"created_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
}

func staffAd(r db.ListAdsRow) StaffAd {
	return StaffAd{
		ID: r.AdID, Name: r.Name, Type: r.Type, VideoURL: r.VideoUrl, HTMLCode: r.HtmlCode, Placement: r.Placement,
		ClickURL: r.ClickUrl, Weight: r.Weight, StartsAt: timePtr(r.StartsAt), EndsAt: timePtr(r.EndsAt),
		Enabled: r.Enabled, IsOverride: r.IsOverride,
		StateID: r.StateID, LocationID: r.SublocationID, CameraID: r.VideoID,
		StateName: r.StateName, LocationName: r.SublocationName, CameraName: r.VideoTitle,
		Impressions: r.Impressions, Clicks: r.Clicks,
		CreatedBy: r.CreatedBy, CreatedAt: r.CreatedAt.UTC(), UpdatedAt: r.UpdatedAt.UTC(),
	}
}

type staffAdsOutput struct {
	Body struct {
		Data       []StaffAd `json:"data"`
		NextCursor string    `json:"next_cursor,omitempty" doc:"Pass as cursor to get the next page; absent on the last page"`
	}
}

type staffAdOutput struct{ Body StaffAd }

type adPath struct {
	AdID int32 `path:"ad_id" minimum:"1" doc:"The ad"`
}

type createAdInput struct {
	Body struct {
		Name       string     `json:"name" minLength:"1" maxLength:"200"`
		Type       string     `json:"type,omitempty" enum:"preroll_video,banner_html" doc:"preroll_video when left out"`
		VideoURL   string     `json:"video_url,omitempty" maxLength:"2000" doc:"Required for a pre-roll: an http(s) address"`
		HTMLCode   string     `json:"html_code,omitempty" maxLength:"20000" doc:"Required for a banner"`
		Placement  string     `json:"placement,omitempty" enum:"left,right,mobile" doc:"Required for a banner"`
		ClickURL   string     `json:"click_url,omitempty" maxLength:"2000" doc:"An http(s) address"`
		Weight     int32      `json:"weight,omitempty" minimum:"1" doc:"1 when left out"`
		StartsAt   *time.Time `json:"starts_at,omitempty"`
		EndsAt     *time.Time `json:"ends_at,omitempty" doc:"Must be after starts_at"`
		Enabled    *bool      `json:"enabled,omitempty" doc:"true when left out"`
		IsOverride *bool      `json:"is_override,omitempty"`
		StateID    *int32     `json:"state_id,omitempty" minimum:"1" doc:"Give at most one of state_id, location_id, camera_id; none sells it everywhere"`
		LocationID *int32     `json:"location_id,omitempty" minimum:"1"`
		CameraID   *int32     `json:"camera_id,omitempty" minimum:"1"`
	}
}

type updateAdInput struct {
	AdID int32 `path:"ad_id" minimum:"1" doc:"The ad"`
	Body struct {
		Name       *string             `json:"name,omitempty" minLength:"1" maxLength:"200"`
		Type       *string             `json:"type,omitempty" enum:"preroll_video,banner_html" doc:"Changing it clears the fields of the other type"`
		VideoURL   *string             `json:"video_url,omitempty" maxLength:"2000"`
		HTMLCode   *string             `json:"html_code,omitempty" maxLength:"20000"`
		Placement  *string             `json:"placement,omitempty" enum:"left,right,mobile"`
		ClickURL   *string             `json:"click_url,omitempty" maxLength:"2000" doc:"An empty string clears it"`
		Weight     *int32              `json:"weight,omitempty" minimum:"1"`
		StartsAt   optional[time.Time] `json:"starts_at,omitempty" doc:"null clears it"`
		EndsAt     optional[time.Time] `json:"ends_at,omitempty" doc:"null clears it"`
		Enabled    *bool               `json:"enabled,omitempty"`
		IsOverride *bool               `json:"is_override,omitempty"`
		StateID    optional[int32]     `json:"state_id,omitempty" doc:"null clears it. To move an ad from one scope to another, clear the old one in the same request"`
		LocationID optional[int32]     `json:"location_id,omitempty" doc:"null clears it"`
		CameraID   optional[int32]     `json:"camera_id,omitempty" doc:"null clears it"`
	}
}

func registerContentAds(api huma.API, d Deps) {
	store := d.Store

	find := func(ctx context.Context, id int32) (db.ListAdsRow, error) {
		rows, err := store.ListAds(ctx)
		if err != nil {
			return db.ListAdsRow{}, fail(ctx, http.StatusInternalServerError, "ad list failed", err)
		}
		for _, r := range rows {
			if r.AdID == id {
				return r, nil
			}
		}
		return db.ListAdsRow{}, fail(ctx, http.StatusNotFound, "ad not found")
	}
	one := func(ctx context.Context, id int32) (*staffAdOutput, error) {
		row, err := find(ctx, id)
		if err != nil {
			return nil, err
		}
		return &staffAdOutput{Body: staffAd(row)}, nil
	}
	check := func(ctx context.Context, p *db.CreateAdParams) error {
		if d.Content.Ad == nil {
			return noRules(ctx)
		}
		if msg := d.Content.Ad(p); msg != "" {
			return ruleProblem(ctx, msg)
		}
		return nil
	}
	const noSuchScope = "state_id, location_id or camera_id names something that does not exist"

	huma.Register(api, contentOp("list-ads", http.MethodGet, "/staff/ads", "List every ad",
		"Every ad, newest first, running or not, with how many times each was shown and clicked. This is the billing report: it is read straight from the database, never from a cache."),
		func(ctx context.Context, in *staffListInput) (*staffAdsOutput, error) {
			rows, err := store.ListAds(ctx)
			if err != nil {
				return nil, fail(ctx, http.StatusInternalServerError, "ad list failed", err)
			}
			rows, next, err := page(ctx, rows, in.Limit, in.Cursor)
			if err != nil {
				return nil, err
			}
			out := &staffAdsOutput{}
			out.Body.NextCursor = next
			out.Body.Data = make([]StaffAd, len(rows))
			for i, r := range rows {
				out.Body.Data[i] = staffAd(r)
			}
			return out, nil
		})

	create := contentOp("create-ad", http.MethodPost, "/staff/ads", "Create an ad",
		"A pre-roll video needs `video_url`; a banner needs `html_code` and a `placement`. Fields of the other type are dropped. "+
			"Which of state_id, location_id and camera_id is set is where the ad is sold; none sells it everywhere. The public ad picks see it within a minute.")
	create.DefaultStatus = http.StatusCreated
	huma.Register(api, create, func(ctx context.Context, in *createAdInput) (*staffAdOutput, error) {
		b := in.Body
		p := db.CreateAdParams{
			Name: strings.TrimSpace(b.Name), Type: b.Type, VideoUrl: b.VideoURL, HtmlCode: b.HTMLCode, Placement: b.Placement,
			ClickUrl: b.ClickURL, Weight: b.Weight, StartsAt: pgTime(b.StartsAt), EndsAt: pgTime(b.EndsAt),
			Enabled: b.Enabled == nil || *b.Enabled, IsOverride: b.IsOverride != nil && *b.IsOverride,
			StateID: b.StateID, SublocationID: b.LocationID, VideoID: b.CameraID,
			CreatedBy: caller(ctx).UserID,
		}
		if err := check(ctx, &p); err != nil {
			return nil, err
		}
		row, err := store.CreateAd(ctx, p)
		if isForeignKeyViolation(err) {
			return nil, invalid(ctx, "body", noSuchScope)
		}
		if err != nil {
			return nil, fail(ctx, http.StatusInternalServerError, "ad insert failed", err)
		}
		d.contentChanged(ctx, FamilyAds)
		return one(ctx, row.AdID)
	})

	huma.Register(api, contentOp("update-ad", http.MethodPatch, "/staff/ads/{ad_id}", "Edit an ad",
		"Changes the fields given; a field left out is left alone, and null clears a date or a scope. The result must still be a valid ad of its type, sold in at most one place."),
		func(ctx context.Context, in *updateAdInput) (*staffAdOutput, error) {
			cur, err := find(ctx, in.AdID)
			if err != nil {
				return nil, err
			}
			b := in.Body
			p := db.CreateAdParams{
				Name: cur.Name, Type: cur.Type, VideoUrl: cur.VideoUrl, HtmlCode: cur.HtmlCode, Placement: cur.Placement,
				ClickUrl: cur.ClickUrl, Weight: cur.Weight, Enabled: cur.Enabled, IsOverride: cur.IsOverride,
				StartsAt: setTime(cur.StartsAt, b.StartsAt), EndsAt: setTime(cur.EndsAt, b.EndsAt),
				StateID: setID(cur.StateID, b.StateID), SublocationID: setID(cur.SublocationID, b.LocationID), VideoID: setID(cur.VideoID, b.CameraID),
			}
			for _, f := range []struct {
				to   *string
				from *string
			}{{&p.Name, b.Name}, {&p.Type, b.Type}, {&p.VideoUrl, b.VideoURL}, {&p.HtmlCode, b.HTMLCode}, {&p.Placement, b.Placement}, {&p.ClickUrl, b.ClickURL}} {
				if f.from != nil {
					*f.to = *f.from
				}
			}
			p.Name = strings.TrimSpace(p.Name)
			if b.Weight != nil {
				p.Weight = *b.Weight
			}
			if b.Enabled != nil {
				p.Enabled = *b.Enabled
			}
			if b.IsOverride != nil {
				p.IsOverride = *b.IsOverride
			}
			if err := check(ctx, &p); err != nil {
				return nil, err
			}
			_, err = store.UpdateAd(ctx, db.UpdateAdParams{
				AdID: in.AdID, Name: p.Name, Type: p.Type, VideoUrl: p.VideoUrl, HtmlCode: p.HtmlCode, Placement: p.Placement,
				ClickUrl: p.ClickUrl, Weight: p.Weight, StartsAt: p.StartsAt, EndsAt: p.EndsAt, Enabled: p.Enabled, IsOverride: p.IsOverride,
				StateID: p.StateID, SublocationID: p.SublocationID, VideoID: p.VideoID,
			})
			switch {
			case isNotFound(err):
				return nil, fail(ctx, http.StatusNotFound, "ad not found")
			case isForeignKeyViolation(err):
				return nil, invalid(ctx, "body", noSuchScope)
			case err != nil:
				return nil, fail(ctx, http.StatusInternalServerError, "ad update failed", err)
			}
			d.contentChanged(ctx, FamilyAds)
			return one(ctx, in.AdID)
		})

	del := contentOp("delete-ad", http.MethodDelete, "/staff/ads/{ad_id}", "Delete an ad",
		"Removes an ad that has never been shown. One with recorded impressions or clicks answers 409: those rows are billing records, so switch the ad off (`enabled: false`) instead.")
	del.DefaultStatus = http.StatusNoContent
	huma.Register(api, del, func(ctx context.Context, in *adPath) (*struct{}, error) {
		if _, err := find(ctx, in.AdID); err != nil {
			return nil, err
		}
		err := store.DeleteAd(ctx, in.AdID)
		if isForeignKeyViolation(err) {
			return nil, fail(ctx, http.StatusConflict, "this ad has recorded impressions and cannot be deleted; switch it off instead")
		}
		if err != nil {
			return nil, fail(ctx, http.StatusInternalServerError, "ad delete failed", err)
		}
		d.contentChanged(ctx, FamilyAds)
		return nil, nil
	})
}

// ── Field notes ──────────────────────────────────────────────────────

// StaffPost is a field note as staff manage it, drafts included.
type StaffPost struct {
	ID           int32      `json:"id"`
	Title        string     `json:"title"`
	Slug         string     `json:"slug" doc:"The note's name in web addresses"`
	BodyMD       string     `json:"body_md" doc:"The note, in light markdown"`
	Excerpt      string     `json:"excerpt"`
	CoverURL     string     `json:"cover_url"`
	Status       string     `json:"status" enum:"draft,published" doc:"Only a published note is public"`
	PublishedAt  *time.Time `json:"published_at,omitempty" doc:"When it was first published; absent for a note that never was. Taking a note back to draft keeps it"`
	StateID      *int32     `json:"state_id,omitempty" doc:"Set when the note is about a state. At most one of the three ids is set; none means a general note"`
	LocationID   *int32     `json:"location_id,omitempty"`
	CameraID     *int32     `json:"camera_id,omitempty"`
	StateName    string     `json:"state_name,omitempty"`
	LocationName string     `json:"location_name,omitempty"`
	CameraName   string     `json:"camera_name,omitempty"`
	CreatedBy    string     `json:"created_by"`
	CreatedAt    time.Time  `json:"created_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
}

func staffPost(r db.ListAllPostsRow) StaffPost {
	return StaffPost{
		ID: r.PostID, Title: r.Title, Slug: r.Slug, BodyMD: r.BodyMd, Excerpt: r.Excerpt, CoverURL: r.CoverUrl,
		Status: r.Status, PublishedAt: timePtr(r.PublishedAt),
		StateID: r.StateID, LocationID: r.SublocationID, CameraID: r.VideoID,
		StateName: r.StateName, LocationName: r.SublocationName, CameraName: r.VideoTitle,
		CreatedBy: r.CreatedBy, CreatedAt: r.CreatedAt.UTC(), UpdatedAt: r.UpdatedAt.UTC(),
	}
}

type staffPostsOutput struct {
	Body struct {
		Data       []StaffPost `json:"data"`
		NextCursor string      `json:"next_cursor,omitempty" doc:"Pass as cursor to get the next page; absent on the last page"`
	}
}

type staffPostOutput struct{ Body StaffPost }

type postPath struct {
	PostID int32 `path:"post_id" minimum:"1" doc:"The field note"`
}

type createPostInput struct {
	Body struct {
		Title      string `json:"title" minLength:"1" maxLength:"200"`
		BodyMD     string `json:"body_md,omitempty" maxLength:"50000" doc:"Light markdown"`
		Excerpt    string `json:"excerpt,omitempty" maxLength:"500"`
		CoverURL   string `json:"cover_url,omitempty" maxLength:"1000" doc:"An http(s) address or a picture uploaded to this site"`
		Status     string `json:"status,omitempty" enum:"draft,published" doc:"draft when left out"`
		StateID    *int32 `json:"state_id,omitempty" minimum:"1" doc:"Give at most one of state_id, location_id, camera_id"`
		LocationID *int32 `json:"location_id,omitempty" minimum:"1"`
		CameraID   *int32 `json:"camera_id,omitempty" minimum:"1"`
	}
}

type updatePostInput struct {
	PostID int32 `path:"post_id" minimum:"1" doc:"The field note"`
	Body   struct {
		Title      *string         `json:"title,omitempty" minLength:"1" maxLength:"200"`
		BodyMD     *string         `json:"body_md,omitempty" maxLength:"50000"`
		Excerpt    *string         `json:"excerpt,omitempty" maxLength:"500"`
		CoverURL   *string         `json:"cover_url,omitempty" maxLength:"1000" doc:"An empty string clears it"`
		Status     *string         `json:"status,omitempty" enum:"draft,published"`
		StateID    optional[int32] `json:"state_id,omitempty" doc:"null clears it"`
		LocationID optional[int32] `json:"location_id,omitempty" doc:"null clears it"`
		CameraID   optional[int32] `json:"camera_id,omitempty" doc:"null clears it"`
	}
}

func registerContentPosts(api huma.API, d Deps) {
	store := d.Store

	find := func(ctx context.Context, id int32) (db.ListAllPostsRow, error) {
		rows, err := store.ListAllPosts(ctx)
		if err != nil {
			return db.ListAllPostsRow{}, fail(ctx, http.StatusInternalServerError, "post list failed", err)
		}
		for _, r := range rows {
			if r.PostID == id {
				return r, nil
			}
		}
		return db.ListAllPostsRow{}, fail(ctx, http.StatusNotFound, "post not found")
	}
	one := func(ctx context.Context, id int32) (*staffPostOutput, error) {
		row, err := find(ctx, id)
		if err != nil {
			return nil, err
		}
		return &staffPostOutput{Body: staffPost(row)}, nil
	}
	check := func(ctx context.Context, p *db.CreatePostParams) error {
		if d.Content.Post == nil {
			return noRules(ctx)
		}
		if msg := d.Content.Post(p); msg != "" {
			return ruleProblem(ctx, msg)
		}
		return nil
	}
	const noSuchScope = "state_id, location_id or camera_id names something that does not exist"

	huma.Register(api, contentOp("list-posts", http.MethodGet, "/staff/posts", "List every field note",
		"Every note, drafts included, newest first. Never from a cache, so a note just saved is here."),
		func(ctx context.Context, in *staffListInput) (*staffPostsOutput, error) {
			rows, err := store.ListAllPosts(ctx)
			if err != nil {
				return nil, fail(ctx, http.StatusInternalServerError, "post list failed", err)
			}
			rows, next, err := page(ctx, rows, in.Limit, in.Cursor)
			if err != nil {
				return nil, err
			}
			out := &staffPostsOutput{}
			out.Body.NextCursor = next
			out.Body.Data = make([]StaffPost, len(rows))
			for i, r := range rows {
				out.Body.Data[i] = staffPost(r)
			}
			return out, nil
		})

	create := contentOp("create-post", http.MethodPost, "/staff/posts", "Write a field note",
		"A note starts as a draft unless `status` is `published`. It may be about one state, one location or one camera, or none. "+
			"Publishing sets `published_at` to now.")
	create.DefaultStatus = http.StatusCreated
	huma.Register(api, create, func(ctx context.Context, in *createPostInput) (*staffPostOutput, error) {
		b := in.Body
		p := db.CreatePostParams{
			Title: b.Title, BodyMd: b.BodyMD, Excerpt: b.Excerpt, CoverUrl: b.CoverURL, Status: b.Status,
			StateID: b.StateID, SublocationID: b.LocationID, VideoID: b.CameraID,
			CreatedBy: caller(ctx).UserID,
		}
		if err := check(ctx, &p); err != nil {
			return nil, err
		}
		row, err := store.CreatePost(ctx, p)
		if isForeignKeyViolation(err) {
			return nil, invalid(ctx, "body", noSuchScope)
		}
		if err != nil {
			return nil, fail(ctx, http.StatusInternalServerError, "post insert failed", err)
		}
		d.contentChanged(ctx, FamilyPosts)
		return one(ctx, row.PostID)
	})

	huma.Register(api, contentOp("update-post", http.MethodPatch, "/staff/posts/{post_id}", "Edit a field note",
		"Changes the fields given; a field left out is left alone, and null clears what the note is about. "+
			"`published_at` is set the first time the note is published and never moved after: not by a later edit, and not by going back to draft and publishing again."),
		func(ctx context.Context, in *updatePostInput) (*staffPostOutput, error) {
			cur, err := find(ctx, in.PostID)
			if err != nil {
				return nil, err
			}
			b := in.Body
			p := db.CreatePostParams{
				Title: cur.Title, BodyMd: cur.BodyMd, Excerpt: cur.Excerpt, CoverUrl: cur.CoverUrl, Status: cur.Status,
				PublishedAt: cur.PublishedAt,
				StateID:     setID(cur.StateID, b.StateID), SublocationID: setID(cur.SublocationID, b.LocationID), VideoID: setID(cur.VideoID, b.CameraID),
			}
			for _, f := range []struct {
				to   *string
				from *string
			}{{&p.Title, b.Title}, {&p.BodyMd, b.BodyMD}, {&p.Excerpt, b.Excerpt}, {&p.CoverUrl, b.CoverURL}, {&p.Status, b.Status}} {
				if f.from != nil {
					*f.to = *f.from
				}
			}
			if err := check(ctx, &p); err != nil {
				return nil, err
			}
			_, err = store.UpdatePost(ctx, db.UpdatePostParams{
				PostID: in.PostID, Title: p.Title, BodyMd: p.BodyMd, Excerpt: p.Excerpt, CoverUrl: p.CoverUrl,
				StateID: p.StateID, SublocationID: p.SublocationID, VideoID: p.VideoID, Status: p.Status, PublishedAt: p.PublishedAt,
			})
			switch {
			case isNotFound(err):
				return nil, fail(ctx, http.StatusNotFound, "post not found")
			case isForeignKeyViolation(err):
				return nil, invalid(ctx, "body", noSuchScope)
			case err != nil:
				return nil, fail(ctx, http.StatusInternalServerError, "post update failed", err)
			}
			d.contentChanged(ctx, FamilyPosts)
			return one(ctx, in.PostID)
		})

	del := contentOp("delete-post", http.MethodDelete, "/staff/posts/{post_id}", "Delete a field note",
		"Removes the note; its public page answers 404 from then on. This cannot be undone.")
	del.DefaultStatus = http.StatusNoContent
	huma.Register(api, del, func(ctx context.Context, in *postPath) (*struct{}, error) {
		if _, err := find(ctx, in.PostID); err != nil {
			return nil, err
		}
		if err := store.DeletePost(ctx, in.PostID); err != nil {
			return nil, fail(ctx, http.StatusInternalServerError, "post delete failed", err)
		}
		d.contentChanged(ctx, FamilyPosts)
		return nil, nil
	})
}

// ── Events ───────────────────────────────────────────────────────────

// StaffEvent is an event as staff manage it: past ones too, and with its
// camera named even when that camera is private.
type StaffEvent struct {
	Event
	CreatedBy string `json:"created_by"`
}

func staffEvent(r db.ListAllEventsRow) StaffEvent {
	e := StaffEvent{CreatedBy: r.CreatedBy, Event: Event{
		ID: r.EventID, Title: r.Title, DescriptionMD: r.DescriptionMd, StartsAt: r.StartsAt.UTC(), EndsAt: timePtr(r.EndsAt),
		URL:       r.Url.String,
		Location:  CameraLocation{ID: r.SublocationID, Name: r.SublocationName, Slug: r.SublocationSlug},
		State:     NameSlug{Name: r.StateName, Slug: r.StateSlug},
		CreatedAt: r.CreatedAt.UTC(), UpdatedAt: r.UpdatedAt.UTC(),
	}}
	if r.VideoID != nil {
		e.Camera = &EventCamera{ID: *r.VideoID, Name: r.VideoTitle, Slug: r.VideoSlug}
	}
	return e
}

type staffEventsOutput struct {
	Body struct {
		Data       []StaffEvent `json:"data"`
		NextCursor string       `json:"next_cursor,omitempty" doc:"Pass as cursor to get the next page; absent on the last page"`
	}
}

type staffEventOutput struct{ Body StaffEvent }

type eventPath struct {
	EventID int32 `path:"event_id" minimum:"1" doc:"The event"`
}

type createEventInput struct {
	Body struct {
		Title         string     `json:"title" minLength:"1" maxLength:"200"`
		DescriptionMD string     `json:"description_md,omitempty" maxLength:"20000" doc:"Light markdown"`
		StartsAt      time.Time  `json:"starts_at"`
		EndsAt        *time.Time `json:"ends_at,omitempty" doc:"Must be after starts_at"`
		URL           string     `json:"url,omitempty" maxLength:"2000" doc:"The event's own page: an http(s) address"`
		LocationID    int32      `json:"location_id" minimum:"1" doc:"Where it is; an event always belongs to one location"`
		CameraID      *int32     `json:"camera_id,omitempty" minimum:"1" doc:"The camera to watch it on; must be at that location"`
	}
}

type updateEventInput struct {
	EventID int32 `path:"event_id" minimum:"1" doc:"The event"`
	Body    struct {
		Title         *string             `json:"title,omitempty" minLength:"1" maxLength:"200"`
		DescriptionMD *string             `json:"description_md,omitempty" maxLength:"20000"`
		StartsAt      *time.Time          `json:"starts_at,omitempty"`
		EndsAt        optional[time.Time] `json:"ends_at,omitempty" doc:"null clears it"`
		URL           *string             `json:"url,omitempty" maxLength:"2000" doc:"An empty string clears it"`
		LocationID    *int32              `json:"location_id,omitempty" minimum:"1" doc:"Moving the event needs a camera at the new location, or none"`
		CameraID      optional[int32]     `json:"camera_id,omitempty" doc:"null clears it"`
	}
}

func registerContentEvents(api huma.API, d Deps) {
	store := d.Store

	find := func(ctx context.Context, id int32) (db.ListAllEventsRow, error) {
		rows, err := store.ListAllEvents(ctx)
		if err != nil {
			return db.ListAllEventsRow{}, fail(ctx, http.StatusInternalServerError, "event list failed", err)
		}
		for _, r := range rows {
			if r.EventID == id {
				return r, nil
			}
		}
		return db.ListAllEventsRow{}, fail(ctx, http.StatusNotFound, "event not found")
	}
	one := func(ctx context.Context, id int32) (*staffEventOutput, error) {
		row, err := find(ctx, id)
		if err != nil {
			return nil, err
		}
		return &staffEventOutput{Body: staffEvent(row)}, nil
	}
	// check applies the rules, then the one that needs the database: the
	// camera, if any, must be at the event's location.
	check := func(ctx context.Context, p *db.CreateEventParams) error {
		if d.Content.Event == nil {
			return noRules(ctx)
		}
		if msg := d.Content.Event(p); msg != "" {
			return ruleProblem(ctx, msg)
		}
		if p.VideoID == nil {
			return nil
		}
		rows, err := store.ListCamerasV1(ctx, db.ListCamerasV1Params{CameraID: p.VideoID, RowLimit: 1})
		switch {
		case err != nil:
			return fail(ctx, http.StatusInternalServerError, "camera lookup failed", err)
		case len(rows) == 0:
			return invalid(ctx, "body.camera_id", "is not a camera")
		case rows[0].SublocationID == nil || *rows[0].SublocationID != p.SublocationID:
			return invalid(ctx, "body.camera_id", "does not belong to the chosen location")
		}
		return nil
	}
	const noSuchLocation = "is not a location"

	huma.Register(api, contentOp("list-events", http.MethodGet, "/staff/events", "List every event",
		"Every event, past ones included, latest start first. Never from a cache."),
		func(ctx context.Context, in *staffListInput) (*staffEventsOutput, error) {
			rows, err := store.ListAllEvents(ctx)
			if err != nil {
				return nil, fail(ctx, http.StatusInternalServerError, "event list failed", err)
			}
			rows, next, err := page(ctx, rows, in.Limit, in.Cursor)
			if err != nil {
				return nil, err
			}
			out := &staffEventsOutput{}
			out.Body.NextCursor = next
			out.Body.Data = make([]StaffEvent, len(rows))
			for i, r := range rows {
				out.Body.Data[i] = staffEvent(r)
			}
			return out, nil
		})

	create := contentOp("create-event", http.MethodPost, "/staff/events", "Add an event",
		"An event belongs to one location and may point at one camera there to watch it on. A camera at another location answers 422.")
	create.DefaultStatus = http.StatusCreated
	huma.Register(api, create, func(ctx context.Context, in *createEventInput) (*staffEventOutput, error) {
		b := in.Body
		p := db.CreateEventParams{
			Title: b.Title, DescriptionMd: b.DescriptionMD, StartsAt: b.StartsAt, EndsAt: pgTime(b.EndsAt), Url: pgText(b.URL),
			SublocationID: b.LocationID, VideoID: b.CameraID, CreatedBy: caller(ctx).UserID,
		}
		if err := check(ctx, &p); err != nil {
			return nil, err
		}
		row, err := store.CreateEvent(ctx, p)
		if isForeignKeyViolation(err) {
			return nil, invalid(ctx, "body.location_id", noSuchLocation)
		}
		if err != nil {
			return nil, fail(ctx, http.StatusInternalServerError, "event insert failed", err)
		}
		d.contentChanged(ctx, FamilyEvents)
		return one(ctx, row.EventID)
	})

	huma.Register(api, contentOp("update-event", http.MethodPatch, "/staff/events/{event_id}", "Edit an event",
		"Changes the fields given; a field left out is left alone, and null clears the end time or the camera. The camera, if any, must be at the event's location after the change."),
		func(ctx context.Context, in *updateEventInput) (*staffEventOutput, error) {
			cur, err := find(ctx, in.EventID)
			if err != nil {
				return nil, err
			}
			b := in.Body
			p := db.CreateEventParams{
				Title: cur.Title, DescriptionMd: cur.DescriptionMd, StartsAt: cur.StartsAt, EndsAt: setTime(cur.EndsAt, b.EndsAt), Url: cur.Url,
				SublocationID: cur.SublocationID, VideoID: setID(cur.VideoID, b.CameraID),
			}
			if b.Title != nil {
				p.Title = *b.Title
			}
			if b.DescriptionMD != nil {
				p.DescriptionMd = *b.DescriptionMD
			}
			if b.StartsAt != nil {
				p.StartsAt = *b.StartsAt
			}
			if b.URL != nil {
				p.Url = pgText(*b.URL)
			}
			if b.LocationID != nil {
				p.SublocationID = *b.LocationID
			}
			if err := check(ctx, &p); err != nil {
				return nil, err
			}
			_, err = store.UpdateEvent(ctx, db.UpdateEventParams{
				EventID: in.EventID, Title: p.Title, DescriptionMd: p.DescriptionMd, StartsAt: p.StartsAt, EndsAt: p.EndsAt, Url: p.Url,
				SublocationID: p.SublocationID, VideoID: p.VideoID,
			})
			switch {
			case isNotFound(err):
				return nil, fail(ctx, http.StatusNotFound, "event not found")
			case isForeignKeyViolation(err):
				return nil, invalid(ctx, "body.location_id", noSuchLocation)
			case err != nil:
				return nil, fail(ctx, http.StatusInternalServerError, "event update failed", err)
			}
			d.contentChanged(ctx, FamilyEvents)
			return one(ctx, in.EventID)
		})

	del := contentOp("delete-event", http.MethodDelete, "/staff/events/{event_id}", "Delete an event",
		"Removes the event. This cannot be undone.")
	del.DefaultStatus = http.StatusNoContent
	huma.Register(api, del, func(ctx context.Context, in *eventPath) (*struct{}, error) {
		if _, err := find(ctx, in.EventID); err != nil {
			return nil, err
		}
		if err := store.DeleteEvent(ctx, in.EventID); err != nil {
			return nil, fail(ctx, http.StatusInternalServerError, "event delete failed", err)
		}
		d.contentChanged(ctx, FamilyEvents)
		return nil, nil
	})
}

// ── Audio stations ───────────────────────────────────────────────────

// StaffAudioStation is a station NationCam added for the player's audio
// picker. The radio server's own stations are not listed or edited here.
type StaffAudioStation struct {
	ID           int32     `json:"id"`
	Name         string    `json:"name"`
	StreamURL    string    `json:"stream_url"`
	Enabled      bool      `json:"enabled"`
	SortOrder    int32     `json:"sort_order" doc:"Lower comes first in the picker"`
	StateID      *int32    `json:"state_id,omitempty" doc:"Offered only on cameras in this state. At most one of the two ids is set; none offers it everywhere"`
	LocationID   *int32    `json:"location_id,omitempty" doc:"Offered only on cameras at this location"`
	StateName    string    `json:"state_name,omitempty"`
	LocationName string    `json:"location_name,omitempty"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

func staffAudioStation(r db.ListAudioStationsRow) StaffAudioStation {
	return StaffAudioStation{
		ID: r.AudioStationID, Name: r.Name, StreamURL: r.StreamUrl, Enabled: r.Enabled, SortOrder: r.SortOrder,
		StateID: r.StateID, LocationID: r.SublocationID, StateName: r.StateName, LocationName: r.SublocationName,
		CreatedAt: r.CreatedAt.UTC(), UpdatedAt: r.UpdatedAt.UTC(),
	}
}

type staffAudioStationsOutput struct {
	Body struct {
		Data       []StaffAudioStation `json:"data"`
		NextCursor string              `json:"next_cursor,omitempty" doc:"Pass as cursor to get the next page; absent on the last page"`
	}
}

type staffAudioStationOutput struct{ Body StaffAudioStation }

type audioStationPath struct {
	StationID int32 `path:"station_id" minimum:"1" doc:"The audio station"`
}

type createAudioStationInput struct {
	Body struct {
		Name       string `json:"name" minLength:"1" maxLength:"80"`
		StreamURL  string `json:"stream_url" minLength:"1" maxLength:"2000" doc:"An https address; a plain http stream would be blocked by browsers"`
		Enabled    *bool  `json:"enabled,omitempty" doc:"true when left out"`
		SortOrder  int32  `json:"sort_order,omitempty"`
		StateID    *int32 `json:"state_id,omitempty" minimum:"1" doc:"Give at most one of state_id and location_id"`
		LocationID *int32 `json:"location_id,omitempty" minimum:"1"`
	}
}

type updateAudioStationInput struct {
	StationID int32 `path:"station_id" minimum:"1" doc:"The audio station"`
	Body      struct {
		Name       *string         `json:"name,omitempty" minLength:"1" maxLength:"80"`
		StreamURL  *string         `json:"stream_url,omitempty" minLength:"1" maxLength:"2000"`
		Enabled    *bool           `json:"enabled,omitempty"`
		SortOrder  *int32          `json:"sort_order,omitempty"`
		StateID    optional[int32] `json:"state_id,omitempty" doc:"null clears it"`
		LocationID optional[int32] `json:"location_id,omitempty" doc:"null clears it"`
	}
}

func registerContentAudio(api huma.API, d Deps) {
	store := d.Store

	find := func(ctx context.Context, id int32) (db.ListAudioStationsRow, error) {
		rows, err := store.ListAudioStations(ctx)
		if err != nil {
			return db.ListAudioStationsRow{}, fail(ctx, http.StatusInternalServerError, "audio station list failed", err)
		}
		for _, r := range rows {
			if r.AudioStationID == id {
				return r, nil
			}
		}
		return db.ListAudioStationsRow{}, fail(ctx, http.StatusNotFound, "audio station not found")
	}
	one := func(ctx context.Context, id int32) (*staffAudioStationOutput, error) {
		row, err := find(ctx, id)
		if err != nil {
			return nil, err
		}
		return &staffAudioStationOutput{Body: staffAudioStation(row)}, nil
	}
	check := func(ctx context.Context, p *db.CreateAudioStationParams) error {
		if d.Content.AudioStation == nil {
			return noRules(ctx)
		}
		if msg := d.Content.AudioStation(p); msg != "" {
			return ruleProblem(ctx, msg)
		}
		return nil
	}
	const noSuchScope = "state_id or location_id names something that does not exist"

	huma.Register(api, contentOp("list-audio-stations", http.MethodGet, "/staff/audio-stations", "List every audio station",
		"Every station NationCam added, switched on or off, in picker order. The radio server's own stations are not here: they are not edited through this API."),
		func(ctx context.Context, in *staffListInput) (*staffAudioStationsOutput, error) {
			rows, err := store.ListAudioStations(ctx)
			if err != nil {
				return nil, fail(ctx, http.StatusInternalServerError, "audio station list failed", err)
			}
			rows, next, err := page(ctx, rows, in.Limit, in.Cursor)
			if err != nil {
				return nil, err
			}
			out := &staffAudioStationsOutput{}
			out.Body.NextCursor = next
			out.Body.Data = make([]StaffAudioStation, len(rows))
			for i, r := range rows {
				out.Body.Data[i] = staffAudioStation(r)
			}
			return out, nil
		})

	create := contentOp("create-audio-station", http.MethodPost, "/staff/audio-stations", "Add an audio station",
		"A station for the player's audio picker: everywhere, or only on the cameras of one state or one location.")
	create.DefaultStatus = http.StatusCreated
	huma.Register(api, create, func(ctx context.Context, in *createAudioStationInput) (*staffAudioStationOutput, error) {
		b := in.Body
		p := db.CreateAudioStationParams{
			Name: b.Name, StreamUrl: b.StreamURL, Enabled: b.Enabled == nil || *b.Enabled, SortOrder: b.SortOrder,
			StateID: b.StateID, SublocationID: b.LocationID,
		}
		if err := check(ctx, &p); err != nil {
			return nil, err
		}
		row, err := store.CreateAudioStation(ctx, p)
		if isForeignKeyViolation(err) {
			return nil, invalid(ctx, "body", noSuchScope)
		}
		if err != nil {
			return nil, fail(ctx, http.StatusInternalServerError, "audio station insert failed", err)
		}
		d.contentChanged(ctx, FamilyAudio)
		return one(ctx, row.AudioStationID)
	})

	huma.Register(api, contentOp("update-audio-station", http.MethodPatch, "/staff/audio-stations/{station_id}", "Edit an audio station",
		"Changes the fields given; a field left out is left alone, and null clears a scope."),
		func(ctx context.Context, in *updateAudioStationInput) (*staffAudioStationOutput, error) {
			cur, err := find(ctx, in.StationID)
			if err != nil {
				return nil, err
			}
			b := in.Body
			p := db.CreateAudioStationParams{
				Name: cur.Name, StreamUrl: cur.StreamUrl, Enabled: cur.Enabled, SortOrder: cur.SortOrder,
				StateID: setID(cur.StateID, b.StateID), SublocationID: setID(cur.SublocationID, b.LocationID),
			}
			if b.Name != nil {
				p.Name = *b.Name
			}
			if b.StreamURL != nil {
				p.StreamUrl = *b.StreamURL
			}
			if b.Enabled != nil {
				p.Enabled = *b.Enabled
			}
			if b.SortOrder != nil {
				p.SortOrder = *b.SortOrder
			}
			if err := check(ctx, &p); err != nil {
				return nil, err
			}
			_, err = store.UpdateAudioStation(ctx, db.UpdateAudioStationParams{
				AudioStationID: in.StationID, Name: p.Name, StreamUrl: p.StreamUrl, Enabled: p.Enabled, SortOrder: p.SortOrder,
				StateID: p.StateID, SublocationID: p.SublocationID,
			})
			switch {
			case isNotFound(err):
				return nil, fail(ctx, http.StatusNotFound, "audio station not found")
			case isForeignKeyViolation(err):
				return nil, invalid(ctx, "body", noSuchScope)
			case err != nil:
				return nil, fail(ctx, http.StatusInternalServerError, "audio station update failed", err)
			}
			d.contentChanged(ctx, FamilyAudio)
			return one(ctx, in.StationID)
		})

	del := contentOp("delete-audio-station", http.MethodDelete, "/staff/audio-stations/{station_id}", "Delete an audio station",
		"Removes the station from the picker. This cannot be undone.")
	del.DefaultStatus = http.StatusNoContent
	huma.Register(api, del, func(ctx context.Context, in *audioStationPath) (*struct{}, error) {
		if _, err := find(ctx, in.StationID); err != nil {
			return nil, err
		}
		if err := store.DeleteAudioStation(ctx, in.StationID); err != nil {
			return nil, fail(ctx, http.StatusInternalServerError, "audio station delete failed", err)
		}
		d.contentChanged(ctx, FamilyAudio)
		return nil, nil
	})
}

// ── Submissions ──────────────────────────────────────────────────────

// Bounds on the inbox's kind filter, as the unversioned route has them.
const (
	maxKindFilter = 10
	maxKindLen    = 40
)

// StaffSubmission is one filled-in public form in the inbox.
type StaffSubmission struct {
	ID        int64          `json:"id"`
	Name      string         `json:"name"`
	Email     string         `json:"email"`
	Message   string         `json:"message" doc:"A readable summary of the whole submission"`
	Kind      string         `json:"kind" doc:"Which form it came from: contact, camera, free-camera, construction" example:"contact"`
	Handled   bool           `json:"handled" doc:"Whether staff have dealt with it"`
	Company   string         `json:"company,omitempty"`
	Phone     string         `json:"phone,omitempty"`
	SiteCity  string         `json:"site_city,omitempty"`
	SiteState string         `json:"site_state,omitempty"`
	Details   map[string]any `json:"details" doc:"The form's other answers, flat; empty for an older submission"`
	CreatedAt time.Time      `json:"created_at"`
}

func staffSubmission(r db.Submission) StaffSubmission {
	s := StaffSubmission{
		ID: r.SubmissionID, Name: r.Name, Email: r.Email, Message: r.Message, Kind: r.Kind, Handled: r.Handled,
		Company: r.Company, Phone: r.Phone, SiteCity: r.SiteCity, SiteState: r.SiteState,
		Details: map[string]any{}, CreatedAt: r.CreatedAt.UTC(),
	}
	if len(r.Details) > 0 {
		_ = json.Unmarshal(r.Details, &s.Details)
		if s.Details == nil {
			s.Details = map[string]any{}
		}
	}
	return s
}

type listSubmissionsInput struct {
	Kind []string `query:"kind" maxItems:"10" doc:"Only these kinds, comma-separated, for example construction,free-camera. Leave out for all"`
}

type staffSubmissionsOutput struct {
	Body struct {
		Data []StaffSubmission `json:"data"`
	}
}

type staffSubmissionOutput struct{ Body StaffSubmission }

type updateSubmissionInput struct {
	SubmissionID int64 `path:"submission_id" minimum:"1" doc:"The submission"`
	Body         struct {
		Handled bool `json:"handled" doc:"true once staff have dealt with it; false puts it back"`
	}
}

func registerContentSubmissions(api huma.API, d Deps) {
	store := d.Store

	huma.Register(api, contentOp("list-submissions", http.MethodGet, "/staff/submissions", "Read the inbox of public forms",
		"The newest 200 submissions, newest first; with `kind`, the newest 200 of those kinds. Older ones are not reachable here, so the list is not paged."),
		func(ctx context.Context, in *listSubmissionsInput) (*staffSubmissionsOutput, error) {
			kinds := make([]string, 0, len(in.Kind))
			for _, k := range in.Kind {
				k = strings.TrimSpace(k)
				if k == "" || len(k) > maxKindLen {
					return nil, invalid(ctx, "query.kind", "each kind must be 1 to 40 characters")
				}
				kinds = append(kinds, k)
			}
			if len(kinds) > maxKindFilter {
				return nil, invalid(ctx, "query.kind", "at most 10 kinds")
			}
			var rows []db.Submission
			var err error
			if len(kinds) == 0 {
				rows, err = store.ListSubmissions(ctx)
			} else {
				rows, err = store.ListSubmissionsByKind(ctx, kinds)
			}
			if err != nil {
				return nil, fail(ctx, http.StatusInternalServerError, "submission list failed", err)
			}
			out := &staffSubmissionsOutput{}
			out.Body.Data = make([]StaffSubmission, len(rows))
			for i, r := range rows {
				out.Body.Data[i] = staffSubmission(r)
			}
			return out, nil
		})

	huma.Register(api, contentOp("update-submission", http.MethodPatch, "/staff/submissions/{submission_id}", "Mark a submission handled",
		"Sets or clears the handled flag. Nothing else about a submission can be changed, and none can be deleted."),
		func(ctx context.Context, in *updateSubmissionInput) (*staffSubmissionOutput, error) {
			row, err := store.SetSubmissionHandled(ctx, db.SetSubmissionHandledParams{SubmissionID: in.SubmissionID, Handled: in.Body.Handled})
			if isNotFound(err) {
				return nil, fail(ctx, http.StatusNotFound, "submission not found")
			}
			if err != nil {
				return nil, fail(ctx, http.StatusInternalServerError, "submission update failed", err)
			}
			return &staffSubmissionOutput{Body: staffSubmission(row)}, nil
		})
}

func registerContent(api huma.API, d Deps) {
	registerContentAds(api, d)
	registerContentPosts(api, d)
	registerContentEvents(api, d)
	registerContentAudio(api, d)
	registerContentSubmissions(api, d)
	registerContentStreams(api, d)
}
