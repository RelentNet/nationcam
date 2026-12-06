package apiv1

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/brandon-relentnet/nationcam/api/internal/db"
)

// The rest of the public catalogue: what is shown around the cameras (weather,
// field notes, events, audio, ads) and the two things a visitor can send (an
// ad impression, a contact form).

// ── Weather and its neighbours ───────────────────────────────────────

// The four readings a location with coordinates has. Each is produced by the
// rest of the server (Deps.LocationFeed) exactly as the unversioned routes
// produce it, cache included; here they are only given their documented
// shape.
const (
	FeedWeather    = "weather"
	FeedConditions = "conditions"
	FeedLightning  = "lightning"
	FeedAlerts     = "alerts"
)

// Weather is the current conditions at a location. Everything from
// dew_point_f down is best-effort: absent when the forecast model does not
// offer it there.
type Weather struct {
	TempF        float64 `json:"temp_f"`
	FeelsF       float64 `json:"feels_f"`
	Humidity     float64 `json:"humidity" doc:"Relative humidity, percent"`
	WeatherCode  int     `json:"weather_code" doc:"The WMO weather code behind condition"`
	Condition    string  `json:"condition" doc:"The weather in a few words" example:"Partly cloudy"`
	WindMph      float64 `json:"wind_mph"`
	WindDirDeg   float64 `json:"wind_dir_deg"`
	WindDir      string  `json:"wind_dir" doc:"Compass point" example:"SSE"`
	GustMph      float64 `json:"gust_mph"`
	HighF        float64 `json:"high_f" doc:"Today's high"`
	RainPct      float64 `json:"rain_pct" doc:"Today's chance of rain, percent"`
	Sunrise      string  `json:"sunrise" doc:"Today's sunrise on the location's own clock" example:"6:42 AM"`
	Sunset       string  `json:"sunset" doc:"Today's sunset on the location's own clock"`
	Timezone     string  `json:"timezone" doc:"The location's time zone" example:"America/Chicago"`
	TimezoneAbbr string  `json:"timezone_abbr" example:"CST"`
	Marine       *struct {
		WaveFt  float64 `json:"wave_ft"`
		PeriodS float64 `json:"period_s"`
		WaterF  float64 `json:"water_f"`
	} `json:"marine,omitempty" doc:"Sea state; absent inland"`
	FetchedAt string `json:"fetched_at" doc:"When this reading was taken, ISO 8601 UTC. If the weather service is down the last good reading is served, and this says how old it is"`

	DewPointF  *float64 `json:"dew_point_f,omitempty"`
	UvIndex    *float64 `json:"uv_index,omitempty"`
	UvIndexMax *float64 `json:"uv_index_max,omitempty" doc:"Today's peak"`
	WetBulbF   *float64 `json:"wet_bulb_f,omitempty"`
	HeatStress *struct {
		Level string `json:"level" enum:"low,moderate,high,extreme"`
		Label string `json:"label" doc:"The level in words; always says it is an estimate"`
	} `json:"heat_stress,omitempty" doc:"An estimate from the forecast, not a measured reading"`
	CloudCoverPct    *float64 `json:"cloud_cover_pct,omitempty"`
	VisibilityMi     *float64 `json:"visibility_mi,omitempty"`
	PressureInHg     *float64 `json:"pressure_inhg,omitempty"`
	PressureTrend    *string  `json:"pressure_trend,omitempty" enum:"rising,steady,falling" doc:"Against about three hours ago"`
	PrecipLastHourIn *float64 `json:"precip_last_hour_in,omitempty"`
	RainNextHourPct  *float64 `json:"rain_next_hour_pct,omitempty"`
	StormPotential   *struct {
		Level string `json:"level" enum:"low,moderate,high"`
	} `json:"storm_potential,omitempty" doc:"A forecast-model signal, not strike detection; see the lightning operation for strikes"`
	UsAqi *struct {
		Value    int    `json:"value"`
		Category string `json:"category" example:"Moderate"`
	} `json:"us_aqi,omitempty" doc:"US air quality index"`
}

// Conditions is the forecast for a location, with tides and river stage
// where a public station is close enough.
type Conditions struct {
	Forecast []struct {
		Date         string  `json:"date" doc:"YYYY-MM-DD on the location's clock"`
		HighF        float64 `json:"high_f"`
		LowF         float64 `json:"low_f"`
		PrecipChance float64 `json:"precip_chance" doc:"Percent"`
		WindMaxMph   float64 `json:"wind_max_mph"`
		Sunrise      string  `json:"sunrise"`
		Sunset       string  `json:"sunset"`
	} `json:"forecast" doc:"Three days, today first. Empty if the forecast could not be fetched"`
	Hourly []struct {
		Hour    string  `json:"hour" doc:"The hour on the location's clock"`
		TempF   float64 `json:"temp_f"`
		RainPct float64 `json:"rain_pct"`
		WindMph float64 `json:"wind_mph"`
		UvIndex float64 `json:"uv_index"`
	} `json:"hourly" doc:"Up to the next 12 hours"`
	Tides *struct {
		StationName string `json:"station_name"`
		Predictions []struct {
			Time     string  `json:"time"`
			HeightFt float64 `json:"height_ft"`
			Type     string  `json:"type" enum:"high,low"`
		} `json:"predictions"`
		Source string `json:"source" enum:"override,nearest" doc:"override: the station was chosen for this location. nearest: picked by distance"`
	} `json:"tides,omitempty" doc:"NOAA tide predictions; absent with no station nearby"`
	River *struct {
		SiteName   string  `json:"site_name"`
		StageFt    float64 `json:"stage_ft"`
		ObservedAt string  `json:"observed_at"`
		Source     string  `json:"source" enum:"override,nearest"`
	} `json:"river,omitempty" doc:"USGS river stage; absent with no gauge nearby"`
}

// Lightning is the satellite lightning status around a location.
type Lightning struct {
	Status           string   `json:"status" enum:"clear,caution,alert" doc:"alert: a strike within 10 miles in the last 30 minutes. caution: within 30 miles. clear: neither"`
	NearestMi        *float64 `json:"nearest_mi,omitempty" doc:"The closest strike within 30 miles in the last 30 minutes; absent if none"`
	LastStrikeAt     *string  `json:"last_strike_at,omitempty" doc:"The most recent of those, ISO 8601 UTC"`
	Strikes10mi30min int      `json:"strikes_10mi_30min"`
	Strikes30mi30min int      `json:"strikes_30mi_30min"`
	AllClearAt       *string  `json:"all_clear_at,omitempty" doc:"During an alert: 30 minutes after the latest strike within 10 miles, ISO 8601 UTC"`
	Source           string   `json:"source" doc:"Where the strikes come from: satellite detection (NOAA GOES). Informational only, not a certified safety system"`
	UpdatedAt        string   `json:"updated_at" doc:"When the feed was last read, ISO 8601 UTC"`
}

// Alert is one active National Weather Service watch, warning or advisory.
type Alert struct {
	ID          string  `json:"id"`
	Event       string  `json:"event" example:"Heat Advisory"`
	Severity    string  `json:"severity" example:"Moderate"`
	Urgency     string  `json:"urgency"`
	Headline    string  `json:"headline"`
	Description string  `json:"description"`
	Instruction *string `json:"instruction,omitempty"`
	Onset       string  `json:"onset"`
	Ends        *string `json:"ends,omitempty" doc:"When it ends or expires; absent if the service gave neither"`
	Sender      string  `json:"sender"`
}

type weatherOutput struct{ Body Weather }
type conditionsOutput struct{ Body Conditions }
type lightningOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         Lightning
}
type alertsOutput struct {
	Body struct {
		Data []Alert `json:"data"`
	}
}

// feed reads one of a location's readings into out. The statuses are the
// unversioned routes' own: 404 for a location that is not public or has no
// coordinates, 502 when the source is down and nothing is kept, 503 when the
// lightning feed is stale.
func (d Deps) feed(ctx context.Context, feed, slug string, out any) error {
	if d.LocationFeed == nil {
		return fail(ctx, http.StatusServiceUnavailable, "this reading is not available on this server")
	}
	status, body := d.LocationFeed(ctx, feed, slug)
	switch status {
	case http.StatusOK:
		if err := json.Unmarshal(body, out); err != nil {
			return fail(ctx, http.StatusInternalServerError, feed+" could not be read", err)
		}
		return nil
	case http.StatusNotFound:
		return fail(ctx, http.StatusNotFound, "location not found, or it has no coordinates")
	case http.StatusBadGateway:
		return fail(ctx, http.StatusBadGateway, "the "+feed+" source could not be reached")
	case http.StatusServiceUnavailable:
		return fail(ctx, http.StatusServiceUnavailable, "the "+feed+" feed is out of date; treat it as unknown, not as clear")
	}
	return fail(ctx, http.StatusInternalServerError, feed+" failed", fmt.Errorf("status %d: %s", status, body))
}

// ── Field notes, events, audio ───────────────────────────────────────

// Post is a published field note.
type Post struct {
	ID          int32      `json:"id"`
	Title       string     `json:"title"`
	Slug        string     `json:"slug" doc:"The note's name in web addresses"`
	BodyMD      string     `json:"body_md" doc:"The article, in light markdown"`
	Excerpt     string     `json:"excerpt"`
	CoverURL    string     `json:"cover_url" doc:"The cover picture; may be empty"`
	PublishedAt *time.Time `json:"published_at,omitempty"`
	StateID     *int32     `json:"state_id,omitempty" doc:"Set when the note is about a state. At most one of the three ids is set; none means a general note"`
	LocationID  *int32     `json:"location_id,omitempty" doc:"Set when the note is about a location"`
	CameraID    *int32     `json:"camera_id,omitempty" doc:"Set when the note is about a camera"`
	State       *NameSlug  `json:"state,omitempty" doc:"The state to link to. Only in the unfiltered list and the single read, and never for something private"`
	Location    *NameSlug  `json:"location,omitempty" doc:"The location to link to, under the same rule"`
	Camera      *NameSlug  `json:"camera,omitempty" doc:"The camera to link to, under the same rule"`
	CreatedAt   time.Time  `json:"created_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
}

func nameSlug(name, slug string) *NameSlug {
	if name == "" && slug == "" {
		return nil
	}
	return &NameSlug{Name: name, Slug: slug}
}

func plainPost(r db.Post) Post {
	p := Post{
		ID: r.PostID, Title: r.Title, Slug: r.Slug, BodyMD: r.BodyMd, Excerpt: r.Excerpt, CoverURL: r.CoverUrl,
		StateID: r.StateID, LocationID: r.SublocationID, CameraID: r.VideoID,
		CreatedAt: r.CreatedAt.UTC(), UpdatedAt: r.UpdatedAt.UTC(),
	}
	if r.PublishedAt.Valid {
		t := r.PublishedAt.Time.UTC()
		p.PublishedAt = &t
	}
	return p
}

// linkedPost adds what the note is attached to, as the two public queries
// that resolve it return it (the same columns in both).
func linkedPost(r db.ListPublishedPostsRow) Post {
	p := plainPost(db.Post{
		PostID: r.PostID, Title: r.Title, Slug: r.Slug, BodyMd: r.BodyMd, Excerpt: r.Excerpt, CoverUrl: r.CoverUrl,
		StateID: r.StateID, SublocationID: r.SublocationID, VideoID: r.VideoID,
		PublishedAt: r.PublishedAt, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
	})
	p.State = nameSlug(r.StateName, r.StateSlug)
	p.Location = nameSlug(r.SublocationName, r.SublocationSlug)
	p.Camera = nameSlug(r.VideoTitle, r.VideoSlug)
	return p
}

// Event is an upcoming event at a location.
type Event struct {
	ID            int32          `json:"id"`
	Title         string         `json:"title"`
	DescriptionMD string         `json:"description_md" doc:"In light markdown; may be empty"`
	StartsAt      time.Time      `json:"starts_at"`
	EndsAt        *time.Time     `json:"ends_at,omitempty"`
	URL           string         `json:"url,omitempty" doc:"The event's own page"`
	Location      CameraLocation `json:"location" doc:"Where it is"`
	State         NameSlug       `json:"state" doc:"The state that location is in"`
	Camera        *EventCamera   `json:"camera,omitempty" doc:"The camera to watch it on, if one was chosen and it is public"`
	CreatedAt     time.Time      `json:"created_at"`
	UpdatedAt     time.Time      `json:"updated_at"`
}

// EventCamera is the camera an event can be watched on.
type EventCamera struct {
	ID   int32  `json:"id"`
	Name string `json:"name"`
	Slug string `json:"slug"`
}

// The three public event queries return the same columns.
func event(r db.ListUpcomingEventsRow) Event {
	e := Event{
		ID: r.EventID, Title: r.Title, DescriptionMD: r.DescriptionMd, StartsAt: r.StartsAt.UTC(),
		URL:       r.Url.String,
		Location:  CameraLocation{ID: r.SublocationID, Name: r.SublocationName, Slug: r.SublocationSlug},
		State:     NameSlug{Name: r.StateName, Slug: r.StateSlug},
		CreatedAt: r.CreatedAt.UTC(), UpdatedAt: r.UpdatedAt.UTC(),
	}
	if r.EndsAt.Valid {
		t := r.EndsAt.Time.UTC()
		e.EndsAt = &t
	}
	// The queries blank the title and slug of a private camera.
	if r.VideoID != nil && r.VideoSlug != "" {
		e.Camera = &EventCamera{ID: *r.VideoID, Name: r.VideoTitle, Slug: r.VideoSlug}
	}
	return e
}

// AudioStation is a station the player can put under a camera.
type AudioStation struct {
	Name      string `json:"name"`
	Shortcode string `json:"shortcode" doc:"A stable short name for the station"`
	StreamURL string `json:"stream_url"`
}

const (
	postsDefaultLimit = 20
	postsMaxLimit     = 100
	// relatedLimit is how many notes or events a camera's or location's
	// page shows.
	relatedLimit = 3
)

type publicPostsInput struct {
	CameraID   int32  `query:"camera_id" minimum:"1" doc:"Only notes about this camera: the newest three"`
	LocationID int32  `query:"location_id" minimum:"1" doc:"Only notes about this location: the newest three"`
	StateID    int32  `query:"state_id" minimum:"1" doc:"Only notes about this state: the newest three"`
	Limit      int    `query:"limit" minimum:"1" maximum:"100" default:"20" doc:"How many to return; ignored with a filter"`
	Cursor     string `query:"cursor" doc:"The next_cursor of the previous page; ignored with a filter"`
}

type postPage struct {
	Data       []Post `json:"data"`
	NextCursor string `json:"next_cursor,omitempty" doc:"Pass as cursor to get the next page; absent on the last page"`
}

type publicPostsOutput struct{ Body postPage }

type postSlugPath struct {
	Slug string `path:"slug" maxLength:"300" doc:"The note's slug"`
}

type publicPostOutput struct{ Body Post }

type publicEventsInput struct {
	CameraID   int32 `query:"camera_id" minimum:"1" doc:"Only events to watch on this camera: the next three"`
	LocationID int32 `query:"location_id" minimum:"1" doc:"Only events at this location: the next three"`
}

type publicEventsOutput struct {
	Body struct {
		Data []Event `json:"data"`
	}
}

type audioStationsInput struct {
	CameraID int32 `query:"camera_id" minimum:"1" doc:"The camera the player is showing; leave out for the stations offered everywhere"`
}

type audioStationsOutput struct {
	Body struct {
		Data []AudioStation `json:"data"`
	}
}

// ── Ads ──────────────────────────────────────────────────────────────

// AdQuery says which page an ad is wanted for. The most specific scope that
// has an ad wins: camera, then location, then state, then everywhere.
type AdQuery struct {
	Type       string // preroll_video or banner_html
	CameraID   *int32
	LocationID *int32
	StateID    *int32
	Placement  string // banners only: left, right, mobile, or "" for any
}

// Ad is an advertisement to show.
type Ad struct {
	ID        int32  `json:"id"`
	Name      string `json:"name"`
	Type      string `json:"type" enum:"preroll_video,banner_html"`
	VideoURL  string `json:"video_url,omitempty" doc:"The video to play, for a pre-roll"`
	HTMLCode  string `json:"html_code,omitempty" doc:"The creative to render, for a banner"`
	Placement string `json:"placement,omitempty" doc:"Which banner slot it was sold for; empty for any"`
	ClickURL  string `json:"click_url,omitempty" doc:"Where the advertiser wants a click to go. Send people through tracked_click_url, not straight here"`
	// The click redirect is a media address: it answers with a redirect, not JSON.
	TrackedClickURL string `json:"tracked_click_url,omitempty" doc:"The address to link to: it records the click and redirects to click_url. Absent for an ad with no click-through"`
}

func ad(r *db.ResolveAdsRow, cameraID *int32) *Ad {
	if r == nil {
		return nil
	}
	a := &Ad{
		ID: r.AdID, Name: r.Name, Type: r.Type, VideoURL: r.VideoUrl, HTMLCode: r.HtmlCode,
		Placement: r.Placement, ClickURL: r.ClickUrl,
	}
	if IsHTTPURL(r.ClickUrl) {
		a.TrackedClickURL = fmt.Sprintf("/api/ads/%d/click", r.AdID)
		if cameraID != nil {
			a.TrackedClickURL += fmt.Sprintf("?video_id=%d", *cameraID)
		}
	}
	return a
}

type nextAdInput struct {
	CameraID int32 `query:"camera_id" minimum:"1" required:"true" doc:"The camera about to be played"`
}

type bannerAdInput struct {
	Placement  string `query:"placement" enum:"left,right,mobile" doc:"The slot to fill; leave out for any"`
	CameraID   int32  `query:"camera_id" minimum:"1" doc:"The camera the page is about, if it is a camera page"`
	LocationID int32  `query:"location_id" minimum:"1" doc:"The location the page is about"`
	StateID    int32  `query:"state_id" minimum:"1" doc:"The state the page is about"`
}

type adOutput struct {
	Body struct {
		Ad *Ad `json:"ad,omitempty" doc:"The ad to show. Absent when nothing is sold for this page: show the content with no ad"`
	}
}

type adImpressionInput struct {
	AdID     int32 `path:"ad_id" minimum:"1" doc:"The ad that was shown"`
	CameraID int32 `query:"camera_id" minimum:"1" doc:"The camera it was shown on, if it was shown on a camera's page"`
}

// ── The contact form ─────────────────────────────────────────────────

// maxSubmissionBytes caps the form's request body, as the unversioned route
// does.
const maxSubmissionBytes = 16 << 10

// Submission is one filled-in public form, as sent.
type Submission struct {
	Name      string         `json:"name" minLength:"1" maxLength:"200"`
	Email     string         `json:"email" minLength:"3" maxLength:"320" doc:"Must contain an @"`
	Message   string         `json:"message" minLength:"1" maxLength:"5000" doc:"A readable summary of the whole submission; always kept"`
	Kind      string         `json:"kind,omitempty" maxLength:"40" doc:"Which form this is: contact when left out; the site also sends camera, free-camera and construction"`
	Company   string         `json:"company,omitempty" maxLength:"200"`
	Phone     string         `json:"phone,omitempty" maxLength:"40"`
	SiteCity  string         `json:"site_city,omitempty" maxLength:"100"`
	SiteState string         `json:"site_state,omitempty" maxLength:"60"`
	Details   map[string]any `json:"details,omitempty" doc:"The form's other answers, flat: at most 30 keys of lowercase letters, digits and underscores (40 characters); each value a string (500 characters), a number, a boolean, or a list of at most 20 strings (100 characters each)"`
}

type submissionInput struct{ Body Submission }

type submissionOutput struct {
	Body struct {
		OK bool `json:"ok" doc:"Always true: the submission was stored"`
	}
}

// submissionField guesses which field a checker's message is about from its
// first word ("email is invalid"), so the error can point at it.
func submissionField(problem string) string {
	word, _, _ := strings.Cut(problem, " ")
	switch word {
	case "name", "email", "message", "kind", "company", "phone", "site_city", "site_state", "details":
		return "body." + word
	}
	return "body"
}

// ── Operations ───────────────────────────────────────────────────────

func registerCatalogueContent(api huma.API, d Deps) {
	store := d.Store

	huma.Register(api, catalogueOp("get-catalogue-location-weather", http.MethodGet, "/locations/{location_slug}/weather", "Get the weather at a public location",
		"Current conditions with the outdoor estimates (heat stress, UV, air quality, rain in the next hour, storm potential), from Open-Meteo, reused for ten minutes. "+
			"404 for a location with no coordinates; 502 if the weather service is down and there is no earlier reading to serve."),
		func(ctx context.Context, in *locationSlugPath) (*weatherOutput, error) {
			out := &weatherOutput{}
			return out, d.feed(ctx, FeedWeather, in.LocationSlug, &out.Body)
		})

	huma.Register(api, catalogueOp("get-catalogue-location-conditions", http.MethodGet, "/locations/{location_slug}/conditions", "Get the forecast, tides and river stage at a public location",
		"A three-day forecast and the next 12 hours, with NOAA tide predictions and USGS river stage where a station is near, reused for 30 minutes. "+
			"Each part is independent: one that could not be fetched is empty or absent and the rest is still returned. 404 for a location with no coordinates."),
		func(ctx context.Context, in *locationSlugPath) (*conditionsOutput, error) {
			out := &conditionsOutput{}
			return out, d.feed(ctx, FeedConditions, in.LocationSlug, &out.Body)
		})

	huma.Register(api, catalogueOp("get-catalogue-location-lightning", http.MethodGet, "/locations/{location_slug}/lightning", "Get the lightning status around a public location",
		"Strikes seen by satellite (NOAA GOES) near the location in the last 30 minutes, worked out at the moment of the request. Informational only: this is not ground-based detection and not a certified safety system. "+
			"404 for a location with no coordinates. 503 when the feed is more than five minutes old: treat that as unknown, never as clear."),
		func(ctx context.Context, in *locationSlugPath) (*lightningOutput, error) {
			// The answer changes by the second; nothing should keep it.
			out := &lightningOutput{CacheControl: "no-store"}
			return out, d.feed(ctx, FeedLightning, in.LocationSlug, &out.Body)
		})

	huma.Register(api, catalogueOp("list-catalogue-location-alerts", http.MethodGet, "/locations/{location_slug}/alerts", "List the weather alerts in force at a public location",
		"Active National Weather Service watches, warnings and advisories for the location's coordinates, most severe first, reused for five minutes. "+
			"If the service cannot be reached the list is empty rather than an error. 404 for a location with no coordinates."),
		func(ctx context.Context, in *locationSlugPath) (*alertsOutput, error) {
			var raw struct {
				Alerts []Alert `json:"alerts"`
			}
			if err := d.feed(ctx, FeedAlerts, in.LocationSlug, &raw); err != nil {
				return nil, err
			}
			out := &alertsOutput{}
			if out.Body.Data = raw.Alerts; out.Body.Data == nil {
				out.Body.Data = []Alert{}
			}
			return out, nil
		})

	huma.Register(api, catalogueOp("list-catalogue-posts", http.MethodGet, "/posts", "List the published field notes",
		"Published notes, newest first, a page at a time. With camera_id, location_id or state_id it is instead the newest three notes about that camera, location or state (the first of those given wins), "+
			"and those carry only the ids of what they are about. A draft is never listed."),
		func(ctx context.Context, in *publicPostsInput) (*publicPostsOutput, error) {
			failed := func(err error) ([]Post, error) {
				return nil, fail(ctx, http.StatusInternalServerError, "post list failed", err)
			}
			plain := func(rows []db.Post, err error) ([]Post, error) {
				if err != nil {
					return failed(err)
				}
				out := make([]Post, len(rows))
				for i, r := range rows {
					out[i] = plainPost(r)
				}
				return out, nil
			}
			var key string
			var load func() ([]Post, error)
			switch {
			case in.CameraID != 0:
				key = fmt.Sprintf("posts:v1:by-camera:%d", in.CameraID)
				load = func() ([]Post, error) {
					return plain(store.ListPublishedPostsByVideo(ctx, db.ListPublishedPostsByVideoParams{VideoID: &in.CameraID, Limit: relatedLimit}))
				}
			case in.LocationID != 0:
				key = fmt.Sprintf("posts:v1:by-location:%d", in.LocationID)
				load = func() ([]Post, error) {
					return plain(store.ListPublishedPostsBySublocation(ctx, db.ListPublishedPostsBySublocationParams{SublocationID: &in.LocationID, Limit: relatedLimit}))
				}
			case in.StateID != 0:
				key = fmt.Sprintf("posts:v1:by-state:%d", in.StateID)
				load = func() ([]Post, error) {
					return plain(store.ListPublishedPostsByState(ctx, db.ListPublishedPostsByStateParams{StateID: &in.StateID, Limit: relatedLimit}))
				}
			}
			if load != nil {
				data, err := cached(ctx, d.Cache, key, catalogueTTL, load)
				if err != nil {
					return nil, err
				}
				return &publicPostsOutput{Body: postPage{Data: data}}, nil
			}

			offset, err := offsetCursor(ctx, in.Cursor)
			if err != nil {
				return nil, err
			}
			limit := in.Limit
			if limit == 0 {
				limit = postsDefaultLimit
			}
			page, err := cached(ctx, d.Cache, fmt.Sprintf("posts:v1:list:%d:%d", limit, offset), catalogueTTL, func() (postPage, error) {
				rows, err := store.ListPublishedPosts(ctx, db.ListPublishedPostsParams{Limit: int32(limit) + 1, Offset: offset})
				if err != nil {
					return postPage{}, fail(ctx, http.StatusInternalServerError, "post list failed", err)
				}
				p := postPage{}
				if len(rows) > limit {
					rows = rows[:limit]
					p.NextCursor = encodeCursor(offset + int32(limit))
				}
				p.Data = make([]Post, len(rows))
				for i, r := range rows {
					p.Data[i] = linkedPost(r)
				}
				return p, nil
			})
			if err != nil {
				return nil, err
			}
			return &publicPostsOutput{Body: page}, nil
		})

	huma.Register(api, catalogueOp("get-catalogue-post", http.MethodGet, "/posts/{slug}", "Get a published field note by its slug",
		"One note with what it is about. A draft answers 404, the same as a note that does not exist."),
		func(ctx context.Context, in *postSlugPath) (*publicPostOutput, error) {
			p, err := cached(ctx, d.Cache, "posts:v1:slug:"+in.Slug, catalogueTTL, func() (Post, error) {
				row, err := store.GetPublishedPostBySlug(ctx, in.Slug)
				if isNotFound(err) {
					return Post{}, fail(ctx, http.StatusNotFound, "post not found")
				}
				if err != nil {
					return Post{}, fail(ctx, http.StatusInternalServerError, "post lookup failed", err)
				}
				return linkedPost(db.ListPublishedPostsRow(row)), nil
			})
			if err != nil {
				return nil, err
			}
			return &publicPostOutput{Body: p}, nil
		})

	huma.Register(api, catalogueOp("list-catalogue-events", http.MethodGet, "/events", "List the upcoming events",
		"Events that have not ended yet (or, with no end time, not started), soonest first: up to 50 across the site, or with camera_id or location_id the next three for that camera or location (camera_id wins). "+
			"Events at a private location are left out. There is no list of past events."),
		func(ctx context.Context, in *publicEventsInput) (*publicEventsOutput, error) {
			failed := func(err error) ([]Event, error) {
				return nil, fail(ctx, http.StatusInternalServerError, "event list failed", err)
			}
			key := "events:v1:upcoming"
			load := func() ([]Event, error) {
				rows, err := store.ListUpcomingEvents(ctx)
				if err != nil {
					return failed(err)
				}
				out := make([]Event, len(rows))
				for i, r := range rows {
					out[i] = event(r)
				}
				return out, nil
			}
			switch {
			case in.CameraID != 0:
				key = fmt.Sprintf("events:v1:by-camera:%d", in.CameraID)
				load = func() ([]Event, error) {
					rows, err := store.ListUpcomingEventsByVideo(ctx, db.ListUpcomingEventsByVideoParams{VideoID: &in.CameraID, Limit: relatedLimit})
					if err != nil {
						return failed(err)
					}
					out := make([]Event, len(rows))
					for i, r := range rows {
						out[i] = event(db.ListUpcomingEventsRow(r))
					}
					return out, nil
				}
			case in.LocationID != 0:
				key = fmt.Sprintf("events:v1:by-location:%d", in.LocationID)
				load = func() ([]Event, error) {
					rows, err := store.ListUpcomingEventsBySublocation(ctx, db.ListUpcomingEventsBySublocationParams{SublocationID: in.LocationID, Limit: relatedLimit})
					if err != nil {
						return failed(err)
					}
					out := make([]Event, len(rows))
					for i, r := range rows {
						out[i] = event(db.ListUpcomingEventsRow(r))
					}
					return out, nil
				}
			}
			data, err := cached(ctx, d.Cache, key, catalogueTTL, load)
			if err != nil {
				return nil, err
			}
			out := &publicEventsOutput{}
			out.Body.Data = data
			return out, nil
		})

	huma.Register(api, catalogueOp("list-catalogue-audio-stations", http.MethodGet, "/audio-stations", "List the audio stations for a camera's player",
		"The stations a viewer can play under a camera: those set for its state or location and those offered everywhere, then the radio server's own. "+
			"Never an error: a source that is down is left out, and with nothing at all the list is empty."),
		func(ctx context.Context, in *audioStationsInput) (*audioStationsOutput, error) {
			out := &audioStationsOutput{}
			if d.AudioStations != nil {
				out.Body.Data = d.AudioStations(ctx, in.CameraID)
			}
			if out.Body.Data == nil {
				out.Body.Data = []AudioStation{}
			}
			return out, nil
		})

	resolveAd := func(ctx context.Context, q AdQuery) (*adOutput, error) {
		out := &adOutput{}
		if d.Ad == nil {
			return out, nil
		}
		row, err := d.Ad(ctx, q)
		if err != nil {
			return nil, fail(ctx, http.StatusInternalServerError, "ad lookup failed", err)
		}
		out.Body.Ad = ad(row, q.CameraID)
		return out, nil
	}
	orNil := func(id int32) *int32 {
		if id == 0 {
			return nil
		}
		return &id
	}

	huma.Register(api, catalogueOp("get-catalogue-next-ad", http.MethodGet, "/ads/next", "Get the ad to play before a camera",
		"The pre-roll video for this camera, picked by weight among the ads sold for it: the camera itself, else its location, else its state, else everywhere. "+
			"The pick is made afresh on every call. With nothing sold the answer has no ad: play the camera."),
		func(ctx context.Context, in *nextAdInput) (*adOutput, error) {
			return resolveAd(ctx, AdQuery{Type: "preroll_video", CameraID: &in.CameraID})
		})

	huma.Register(api, catalogueOp("get-catalogue-banner-ad", http.MethodGet, "/ads/banner", "Get the banner ad for a page",
		"The banner for a page slot, picked the same way as a pre-roll. Say what the page is about with camera_id, location_id or state_id; with none it is a banner sold for everywhere. "+
			"With nothing sold the answer has no ad."),
		func(ctx context.Context, in *bannerAdInput) (*adOutput, error) {
			return resolveAd(ctx, AdQuery{
				Type: "banner_html", Placement: in.Placement,
				CameraID: orNil(in.CameraID), LocationID: orNil(in.LocationID), StateID: orNil(in.StateID),
			})
		})

	impression := catalogueOp("record-catalogue-ad-impression", http.MethodPost, "/ads/{ad_id}/impression", "Record that an ad was shown",
		"One call for each time an ad is actually shown to a person. Each call is written straight to the database as one row, because these counts bill advertisers; "+
			"a failure is reported so the call can be made again. 404 for an ad or camera that does not exist.")
	impression.DefaultStatus = http.StatusNoContent
	huma.Register(api, impression, func(ctx context.Context, in *adImpressionInput) (*struct{}, error) {
		err := store.RecordAdEvent(ctx, db.RecordAdEventParams{AdID: in.AdID, VideoID: orNil(in.CameraID), Kind: "impression"})
		if isForeignKeyViolation(err) {
			return nil, fail(ctx, http.StatusNotFound, "unknown ad or camera")
		}
		if err != nil {
			return nil, fail(ctx, http.StatusInternalServerError, "impression write failed", err)
		}
		return nil, nil
	})

	submit := catalogueOp("create-catalogue-submission", http.MethodPost, "/submissions", "Send the contact form",
		"Stores one filled-in form from the public site (contact, add a camera, a construction quote) for NationCam staff to read. Nothing is sent back but a confirmation. "+
			"The body may be at most 16 KB, and submissions are limited to 30 a minute across the whole site: past that the answer is 429.")
	submit.DefaultStatus = http.StatusCreated
	submit.MaxBodyBytes = maxSubmissionBytes
	huma.Register(api, submit, func(ctx context.Context, in *submissionInput) (*submissionOutput, error) {
		if d.CheckSubmission == nil {
			return nil, fail(ctx, http.StatusServiceUnavailable, "the contact form is not available on this server")
		}
		if d.SubmissionAllowed != nil && !d.SubmissionAllowed() {
			return nil, fail(ctx, http.StatusTooManyRequests, "too many submissions right now; try again in a minute")
		}
		row, problem := d.CheckSubmission(in.Body)
		if problem != "" {
			return nil, invalid(ctx, submissionField(problem), problem)
		}
		if err := store.CreateSubmission(ctx, row); err != nil {
			return nil, fail(ctx, http.StatusInternalServerError, "submission insert failed", err)
		}
		out := &submissionOutput{}
		out.Body.OK = true
		return out, nil
	})
}
