package apiv1

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/brandon-relentnet/nationcam/api/internal/archive"
	"github.com/brandon-relentnet/nationcam/api/internal/db"
)

// The public catalogue: what nationcam.com shows a visitor who is not signed
// in. Everything here is read with the same public queries and the same rule
// for what is public as the unversioned routes, so a pending, rejected,
// switched-off or private camera or location is never in an answer: a list
// leaves it out and a read by slug answers 404.
//
// These are the only v1 operations addressed by slug. The website's pages are
// addressed by slug, so its reads are too.

// Cache is where catalogue answers are kept between requests. *cache.Cache
// satisfies it. The keys sit under the same prefixes the unversioned routes
// use (states:, sublocations:, videos:, posts:, events:), so whatever drops
// their cached answers drops these too.
type Cache interface {
	Get(ctx context.Context, key string) (string, error)
	Set(ctx context.Context, key string, value string, ttl time.Duration) error
}

const (
	// catalogueTTL is how long a catalogue answer is reused, the same five
	// minutes as the unversioned routes.
	catalogueTTL = 5 * time.Minute
	// todayFramesTTL is shorter: a new frame lands every 15 minutes.
	todayFramesTTL = time.Minute
)

// cached returns the value kept under key, or loads and keeps it. An error
// is never kept, so a 404 is looked up again next time. With no cache it
// just loads.
func cached[T any](ctx context.Context, c Cache, key string, ttl time.Duration, load func() (T, error)) (T, error) {
	var v T
	if c != nil {
		if s, err := c.Get(ctx, key); err == nil && s != "" && json.Unmarshal([]byte(s), &v) == nil {
			return v, nil
		}
	}
	v, err := load()
	if err != nil || c == nil {
		return v, err
	}
	if b, merr := json.Marshal(v); merr == nil {
		if serr := c.Set(ctx, key, string(b), ttl); serr != nil {
			slog.Warn("v1 catalogue: cache write failed", "key", key, "error", serr)
		}
	}
	return v, nil
}

// ── Shapes ───────────────────────────────────────────────────────────

// NameSlug names something that has its own page.
type NameSlug struct {
	Name string `json:"name"`
	Slug string `json:"slug" doc:"Its name in web addresses"`
}

// Link is a named web address.
type Link struct {
	Name string `json:"name,omitempty"`
	URL  string `json:"url,omitempty"`
}

// PublicState is a US state as the website shows it.
type PublicState struct {
	ID          int32     `json:"id"`
	Name        string    `json:"name"`
	Slug        string    `json:"slug" doc:"The state's name in web addresses"`
	Description string    `json:"description"`
	About       string    `json:"about" doc:"The editorial copy on the state's page; may be empty"`
	Upcoming    bool      `json:"upcoming" doc:"A state whose first camera is confirmed but not live yet"`
	Branding    Branding  `json:"branding"`
	CameraCount int32     `json:"camera_count" doc:"How many public cameras in the state are running"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// The two public state queries return the same columns.
func publicState(r db.ListStatesRow) PublicState {
	return PublicState{
		ID: r.StateID, Name: r.Name, Slug: r.Slug, Description: r.Description, About: r.About, Upcoming: r.Upcoming,
		Branding: Branding{
			HeroURL: r.HeroUrl, HeroKind: r.HeroKind, LogoURL: r.LogoUrl, SponsorURL: r.SponsorUrl,
			SponsorLink: r.SponsorLink, TitleURL: r.TitleUrl, TourismName: r.TourismName, TourismURL: r.TourismUrl,
		},
		CameraCount: r.VideoCount,
		CreatedAt:   r.CreatedAt.UTC(), UpdatedAt: r.UpdatedAt.UTC(),
	}
}

// PublicLocation is a location as the website shows it.
type PublicLocation struct {
	ID           int32        `json:"id"`
	Name         string       `json:"name"`
	Slug         string       `json:"slug" doc:"The location's name in web addresses"`
	Description  string       `json:"description"`
	About        string       `json:"about" doc:"The editorial copy on the location's page; may be empty"`
	State        CameraState  `json:"state" doc:"The US state the location is in"`
	StateTourism *Link        `json:"state_tourism,omitempty" doc:"The state's tourism office, for pages that credit it; absent if the state has none"`
	Branding     Branding     `json:"branding"`
	Address      string       `json:"address" doc:"Street address; may be empty"`
	Coordinates  *Coordinates `json:"coordinates,omitempty" doc:"Where it is on the map. Weather, conditions, lightning and alerts exist only for a location that has these"`
	Host         *Host        `json:"host,omitempty" doc:"Who hosts the cameras here. Absent if not set"`
	CameraCount  int32        `json:"camera_count" doc:"How many public cameras here are running"`
	PosterURL    string       `json:"poster_url,omitempty" doc:"A recent still from the first running camera here, refreshed about once a minute; absent if there is none"`
	CreatedAt    time.Time    `json:"created_at"`
	UpdatedAt    time.Time    `json:"updated_at"`
}

func (d Deps) publicLocation(r db.ListPublicLocationsV1Row) PublicLocation {
	l := PublicLocation{
		ID: r.SublocationID, Name: r.Name, Slug: r.Slug, Description: r.Description, About: r.About,
		State: CameraState{ID: r.StateID, Name: r.StateName, Slug: r.StateSlug},
		Branding: Branding{
			HeroURL: r.HeroUrl, HeroKind: r.HeroKind, LogoURL: r.LogoUrl, SponsorURL: r.SponsorUrl,
			SponsorLink: r.SponsorLink, TitleURL: r.TitleUrl, TourismName: r.TourismName, TourismURL: r.TourismUrl,
		},
		Address: r.Address, CameraCount: r.CameraCount,
		CreatedAt: r.CreatedAt.UTC(), UpdatedAt: r.UpdatedAt.UTC(),
	}
	if r.StateTourismName != "" || r.StateTourismUrl != "" {
		l.StateTourism = &Link{Name: r.StateTourismName, URL: r.StateTourismUrl}
	}
	if r.Lat.Valid && r.Lng.Valid {
		l.Coordinates = &Coordinates{Lat: r.Lat.Float64, Lng: r.Lng.Float64}
	}
	if r.HostName != "" || r.HostUrl != "" || r.HostSince.Valid {
		l.Host = &Host{Name: r.HostName, URL: r.HostUrl}
		if r.HostSince.Valid {
			l.Host.Since = r.HostSince.Time.Format(time.DateOnly)
		}
	}
	if r.FirstCameraID != 0 && d.PosterURL != nil {
		l.PosterURL = d.PosterURL(r.FirstCameraID, r.FirstSrc, r.FirstStillSrc)
	}
	return l
}

// PublicCamera is a public camera as the website shows it. Like Camera it
// never carries the streaming server's address.
type PublicCamera struct {
	ID         int32           `json:"id"`
	Name       string          `json:"name"`
	Slug       string          `json:"slug" doc:"The camera's name in web addresses"`
	About      string          `json:"about" doc:"Plain-text description; may be empty"`
	Status     string          `json:"status" enum:"active,paused" doc:"paused: the account has stopped the stream for now; show a placeholder, not a player"`
	ViewCount  int64           `json:"view_count" doc:"How often the camera's page has been opened; approximate, and a little behind"`
	State      CameraState     `json:"state" doc:"The US state the camera is in"`
	Location   *CameraLocation `json:"location,omitempty" doc:"The location the camera is at; absent if it has none"`
	Playback   CameraPlayback  `json:"playback"`
	PosterURL  string          `json:"poster_url,omitempty" doc:"A recent still, refreshed about once a minute; absent for a camera that is not on NationCam's streaming server"`
	StillURL   string          `json:"still_url,omitempty" doc:"The same still at an address that never changes (add ?w=320 or ?w=640 for a smaller copy); absent when there is no poster or no location"`
	Projection json.RawMessage `json:"projection" doc:"How a multi-sensor camera's frame is dewarped by the player: an object with a profile and tuning, or null for none"`
	CreatedAt  time.Time       `json:"created_at"`
	UpdatedAt  time.Time       `json:"updated_at"`
}

// publicCamera builds a camera from the per-camera public query's row; the
// list query returns the same columns.
func (d Deps) publicCamera(r db.GetVideoBySlugRow) PublicCamera {
	c := PublicCamera{
		ID: r.VideoID, Name: r.Title, Slug: r.Slug, About: r.About, Status: r.Status, ViewCount: r.ViewCount,
		State:      CameraState{ID: r.StateID, Name: r.StateName, Slug: r.StateSlug},
		Playback:   CameraPlayback{URL: r.Src, Type: r.Type},
		Projection: r.Projection,
		CreatedAt:  r.CreatedAt.UTC(), UpdatedAt: r.UpdatedAt.UTC(),
	}
	if len(c.Projection) == 0 {
		c.Projection = json.RawMessage("null")
	}
	if r.SublocationID != nil {
		c.Location = &CameraLocation{ID: *r.SublocationID, Name: r.SublocationName, Slug: r.SublocationSlug}
	}
	if d.PlaybackURL != nil {
		c.Playback.URL = d.PlaybackURL(r.VideoID, r.Src)
	}
	if d.PosterURL != nil {
		c.PosterURL = d.PosterURL(r.VideoID, r.Src, r.StillSrc)
	}
	if c.PosterURL != "" && c.Location != nil {
		c.StillURL = fmt.Sprintf("/api/videos/%s/%s/%s/snapshot.jpg", r.StateSlug, r.SublocationSlug, r.Slug)
	}
	return c
}

// relatedCamera fits a related-cameras row into the per-camera row: the same
// columns less the view count and the projection, which that list has never
// carried.
func relatedCamera(r db.ListRelatedVideosRow) db.GetVideoBySlugRow {
	return db.GetVideoBySlugRow{
		VideoID: r.VideoID, Title: r.Title, Src: r.Src, Type: r.Type, Slug: r.Slug,
		StateID: r.StateID, SublocationID: r.SublocationID, Status: r.Status, About: r.About,
		CreatedBy: r.CreatedBy, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
		StateName: r.StateName, StateSlug: r.StateSlug,
		SublocationName: r.SublocationName, SublocationSlug: r.SublocationSlug,
	}
}

// PublicFrame is one archived still of a public camera.
type PublicFrame struct {
	TakenAt   time.Time `json:"taken_at" doc:"When it was captured"`
	LocalTime string    `json:"local_time" doc:"The same moment on the archive's clock, HH:MM" example:"14:30"`
	URL       string    `json:"url" doc:"Where the JPEG is: a public address on the NationCam site that needs no credential. Add ?w=320 or ?w=640 for a smaller copy"`
}

// ── Inputs and outputs ───────────────────────────────────────────────

type stateSlugPath struct {
	StateSlug string `path:"state_slug" maxLength:"200" doc:"The state's slug" example:"louisiana"`
}

type locationSlugPath struct {
	LocationSlug string `path:"location_slug" maxLength:"200" doc:"The location's slug" example:"grand-isle"`
}

type cameraSlugPath struct {
	StateSlug    string `path:"state_slug" maxLength:"200" doc:"The slug of the state the camera is in" example:"louisiana"`
	LocationSlug string `path:"location_slug" maxLength:"200" doc:"The slug of the location the camera is at" example:"grand-isle"`
	CameraSlug   string `path:"camera_slug" maxLength:"200" doc:"The camera's slug" example:"beach-cam"`
}

func (p cameraSlugPath) params() db.GetVideoBySlugParams {
	return db.GetVideoBySlugParams{StateSlug: p.StateSlug, SublocationSlug: p.LocationSlug, Slug: p.CameraSlug}
}

func (p cameraSlugPath) key() string {
	return p.StateSlug + ":" + p.LocationSlug + ":" + p.CameraSlug
}

type publicStatesOutput struct {
	Body struct {
		Data []PublicState `json:"data"`
	}
}

type publicStateOutput struct{ Body PublicState }

type publicLocationsOutput struct {
	Body struct {
		Data []PublicLocation `json:"data"`
	}
}

type publicLocationOutput struct{ Body PublicLocation }

type publicCamerasInput struct {
	StateID    int32  `query:"state_id" minimum:"1" doc:"Only cameras in this state"`
	LocationID int32  `query:"location_id" minimum:"1" doc:"Only cameras at this location"`
	Sort       string `query:"sort" enum:"name,popular,newest" default:"name" doc:"name: by name. popular: most watched first. newest: most recently added first"`
	Limit      int    `query:"limit" minimum:"1" maximum:"200" default:"50" doc:"How many to return"`
	Cursor     string `query:"cursor" doc:"The next_cursor of the previous page; leave out for the first page"`
}

type publicCameraPage struct {
	Data       []PublicCamera `json:"data"`
	NextCursor string         `json:"next_cursor,omitempty" doc:"Pass as cursor to get the next page; absent on the last page"`
}

type publicCamerasOutput struct{ Body publicCameraPage }

type publicCameraWithRelated struct {
	Camera  PublicCamera   `json:"camera"`
	Related []PublicCamera `json:"related" doc:"Up to six other public cameras to show beside it: the same location first, then the rest of the state. These carry no view count and no projection"`
}

type publicCameraOutput struct{ Body publicCameraWithRelated }

// The path is repeated instead of embedded: Huma does not read parameters
// from an embedded struct.
type publicFramesInput struct {
	StateSlug    string `path:"state_slug" maxLength:"200" doc:"The slug of the state the camera is in" example:"louisiana"`
	LocationSlug string `path:"location_slug" maxLength:"200" doc:"The slug of the location the camera is at" example:"grand-isle"`
	CameraSlug   string `path:"camera_slug" maxLength:"200" doc:"The camera's slug" example:"beach-cam"`
	Day          string `query:"day" doc:"A day on the archive's clock, YYYY-MM-DD; leave out for today" example:"2026-12-04"`
}

type publicFrameList struct {
	Day      string        `json:"day" doc:"The day listed"`
	Timezone string        `json:"timezone" doc:"The archive's clock: days and local times are in it" example:"America/Chicago"`
	Data     []PublicFrame `json:"data"`
}

type publicFramesOutput struct{ Body publicFrameList }

type publicFrameDayList struct {
	Timezone string   `json:"timezone" example:"America/Chicago"`
	Data     []string `json:"data" doc:"Days that have at least one frame, newest first, YYYY-MM-DD"`
}

type publicFrameDaysOutput struct{ Body publicFrameDayList }

// catalogueOp is an operation of the public catalogue: any credential, no
// scope.
func catalogueOp(id, method, path, summary, description string) huma.Operation {
	return huma.Operation{
		OperationID: id, Method: method, Path: "/catalogue" + path,
		Summary: summary, Description: description,
		Tags: []string{tagCatalogue}, Security: requires(),
	}
}

// offsetCursor reads a catalogue cursor. These lists are ordered by name,
// popularity or date rather than by id, so their cursor stands for a position
// in the list.
func offsetCursor(ctx context.Context, cursor string) (int32, error) {
	return decodeCursor(ctx, cursor)
}

// ── Operations ───────────────────────────────────────────────────────

func registerCatalogue(api huma.API, d Deps) {
	store := d.Store
	tz := archive.Location.String()

	// publicCameraRow finds a public camera by its address, or answers 404.
	// archiveKey is where a public camera's frames are: its account's area
	// of the archive, or the public area when it has none (DAN-585).
	archiveKey := func(ctx context.Context, videoID int32) (archive.Key, error) {
		owner, err := store.GetVideoArchiveOwner(ctx, videoID)
		if err != nil && !isNotFound(err) {
			return archive.Key{}, fail(ctx, http.StatusInternalServerError, "camera lookup failed", err)
		}
		return archive.KeyOf(videoID, owner.AccountID), nil
	}

	publicCameraRow := func(ctx context.Context, p cameraSlugPath) (db.GetVideoBySlugRow, error) {
		row, err := store.GetVideoBySlug(ctx, p.params())
		if isNotFound(err) {
			return row, fail(ctx, http.StatusNotFound, "camera not found")
		}
		if err != nil {
			return row, fail(ctx, http.StatusInternalServerError, "camera lookup failed", err)
		}
		return row, nil
	}

	huma.Register(api, catalogueOp("list-catalogue-states", http.MethodGet, "/states", "List the states with their public cameras counted",
		"Every US state NationCam has a page for, by name, with its branding and how many public cameras in it are running."),
		func(ctx context.Context, _ *struct{}) (*publicStatesOutput, error) {
			data, err := cached(ctx, d.Cache, "states:v1:all", catalogueTTL, func() ([]PublicState, error) {
				rows, err := store.ListStates(ctx)
				if err != nil {
					return nil, fail(ctx, http.StatusInternalServerError, "state list failed", err)
				}
				out := make([]PublicState, len(rows))
				for i, r := range rows {
					out[i] = publicState(r)
				}
				return out, nil
			})
			if err != nil {
				return nil, err
			}
			out := &publicStatesOutput{}
			out.Body.Data = data
			return out, nil
		})

	huma.Register(api, catalogueOp("get-catalogue-state", http.MethodGet, "/states/{state_slug}", "Get a state by its slug",
		"One state as its page shows it."),
		func(ctx context.Context, in *stateSlugPath) (*publicStateOutput, error) {
			s, err := cached(ctx, d.Cache, "states:v1:slug:"+in.StateSlug, catalogueTTL, func() (PublicState, error) {
				row, err := store.GetStateBySlug(ctx, in.StateSlug)
				if isNotFound(err) {
					return PublicState{}, fail(ctx, http.StatusNotFound, "state not found")
				}
				if err != nil {
					return PublicState{}, fail(ctx, http.StatusInternalServerError, "state lookup failed", err)
				}
				return publicState(db.ListStatesRow(row)), nil
			})
			if err != nil {
				return nil, err
			}
			return &publicStateOutput{Body: s}, nil
		})

	huma.Register(api, catalogueOp("list-catalogue-state-locations", http.MethodGet, "/states/{state_slug}/locations", "List a state's public locations",
		"The approved, public locations in the state, by name. A location still in review, turned down or private is not listed."),
		func(ctx context.Context, in *stateSlugPath) (*publicLocationsOutput, error) {
			data, err := cached(ctx, d.Cache, "sublocations:v1:state:"+in.StateSlug, catalogueTTL, func() ([]PublicLocation, error) {
				state, err := store.GetStateBySlug(ctx, in.StateSlug)
				if isNotFound(err) {
					return nil, fail(ctx, http.StatusNotFound, "state not found")
				}
				if err != nil {
					return nil, fail(ctx, http.StatusInternalServerError, "state lookup failed", err)
				}
				rows, err := store.ListPublicLocationsV1(ctx, db.ListPublicLocationsV1Params{StateID: &state.StateID})
				if err != nil {
					return nil, fail(ctx, http.StatusInternalServerError, "location list failed", err)
				}
				out := make([]PublicLocation, len(rows))
				for i, r := range rows {
					out[i] = d.publicLocation(r)
				}
				return out, nil
			})
			if err != nil {
				return nil, err
			}
			out := &publicLocationsOutput{}
			out.Body.Data = data
			return out, nil
		})

	huma.Register(api, catalogueOp("get-catalogue-location", http.MethodGet, "/locations/{location_slug}", "Get a public location by its slug",
		"One location as its page shows it. A location that is in review, turned down or private answers 404, the same as one that does not exist."),
		func(ctx context.Context, in *locationSlugPath) (*publicLocationOutput, error) {
			l, err := cached(ctx, d.Cache, "sublocations:v1:slug:"+in.LocationSlug, catalogueTTL, func() (PublicLocation, error) {
				rows, err := store.ListPublicLocationsV1(ctx, db.ListPublicLocationsV1Params{Slug: pgtype.Text{String: in.LocationSlug, Valid: true}})
				if err != nil {
					return PublicLocation{}, fail(ctx, http.StatusInternalServerError, "location lookup failed", err)
				}
				if len(rows) == 0 {
					return PublicLocation{}, fail(ctx, http.StatusNotFound, "location not found")
				}
				return d.publicLocation(rows[0]), nil
			})
			if err != nil {
				return nil, err
			}
			return &publicLocationOutput{Body: l}, nil
		})

	huma.Register(api, catalogueOp("list-catalogue-cameras", http.MethodGet, "/cameras", "List the public cameras",
		"Every public camera: running or paused, at an approved public location (or at none). Filter by state or location; order by name, most watched or newest. "+
			"Unlike the other lists the order is not by id, so a cursor stands for a position: a camera added while paging can shift the pages by one."),
		func(ctx context.Context, in *publicCamerasInput) (*publicCamerasOutput, error) {
			offset, err := offsetCursor(ctx, in.Cursor)
			if err != nil {
				return nil, err
			}
			limit := in.Limit
			if limit == 0 {
				limit = defaultPageSize
			}
			sort := in.Sort
			if sort == "" {
				sort = "name"
			}
			arg := db.ListPublicCamerasV1Params{Sort: sort, RowOffset: offset, RowLimit: int32(limit) + 1}
			if in.StateID != 0 {
				arg.StateID = &in.StateID
			}
			if in.LocationID != 0 {
				arg.LocationID = &in.LocationID
			}
			key := fmt.Sprintf("videos:v1:list:%d:%d:%s:%d:%d", in.StateID, in.LocationID, sort, limit, offset)
			page, err := cached(ctx, d.Cache, key, catalogueTTL, func() (publicCameraPage, error) {
				rows, err := store.ListPublicCamerasV1(ctx, arg)
				if err != nil {
					return publicCameraPage{}, fail(ctx, http.StatusInternalServerError, "camera list failed", err)
				}
				p := publicCameraPage{}
				if len(rows) > limit {
					rows = rows[:limit]
					p.NextCursor = encodeCursor(offset + int32(limit))
				}
				p.Data = make([]PublicCamera, len(rows))
				for i, r := range rows {
					p.Data[i] = d.publicCamera(db.GetVideoBySlugRow(r))
				}
				return p, nil
			})
			if err != nil {
				return nil, err
			}
			return &publicCamerasOutput{Body: page}, nil
		})

	huma.Register(api, catalogueOp("get-catalogue-camera", http.MethodGet, "/cameras/{state_slug}/{location_slug}/{camera_slug}", "Get a public camera's page",
		"The camera and the cameras to show beside it, in one answer. A camera with no location has no page and cannot be read here. "+
			"Each successful call counts as one view of the camera, so call it when a person opens the page, not to poll."),
		func(ctx context.Context, in *cameraSlugPath) (*publicCameraOutput, error) {
			page, err := cached(ctx, d.Cache, "videos:v1:camera:"+in.key(), catalogueTTL, func() (publicCameraWithRelated, error) {
				row, err := publicCameraRow(ctx, *in)
				if err != nil {
					return publicCameraWithRelated{}, err
				}
				related, err := store.ListRelatedVideos(ctx, db.ListRelatedVideosParams{
					VideoID: row.VideoID, SublocationID: row.SublocationID, StateID: row.StateID,
				})
				if err != nil {
					return publicCameraWithRelated{}, fail(ctx, http.StatusInternalServerError, "related cameras failed", err)
				}
				p := publicCameraWithRelated{Camera: d.publicCamera(row), Related: make([]PublicCamera, len(related))}
				for i, r := range related {
					p.Related[i] = d.publicCamera(relatedCamera(r))
				}
				return p, nil
			})
			if err != nil {
				return nil, err
			}
			// Counted on every successful read, cached or not, and never for
			// an address that is not a camera.
			if d.RecordView != nil {
				d.RecordView(ctx, in.StateSlug, in.LocationSlug, in.CameraSlug)
			}
			return &publicCameraOutput{Body: page}, nil
		})

	huma.Register(api, catalogueOp("list-catalogue-camera-frame-days", http.MethodGet, "/cameras/{state_slug}/{location_slug}/{camera_slug}/frames/days", "List the days a public camera has archived frames for",
		"Days that have at least one archived still, newest first."),
		func(ctx context.Context, in *cameraSlugPath) (*publicFrameDaysOutput, error) {
			list, err := cached(ctx, d.Cache, "videos:v1:frames-days:"+in.key(), catalogueTTL, func() (publicFrameDayList, error) {
				out := publicFrameDayList{Timezone: tz, Data: []string{}}
				row, err := publicCameraRow(ctx, *in)
				if err != nil {
					return out, err
				}
				if d.Snapshots != nil {
					key, err := archiveKey(ctx, row.VideoID)
					if err != nil {
						return out, err
					}
					if out.Data, err = d.Snapshots.Days(key); err != nil {
						return out, fail(ctx, http.StatusInternalServerError, "archive read failed", err)
					}
				}
				return out, nil
			})
			if err != nil {
				return nil, err
			}
			return &publicFrameDaysOutput{Body: list}, nil
		})

	huma.Register(api, catalogueOp("list-catalogue-camera-frames", http.MethodGet, "/cameras/{state_slug}/{location_slug}/{camera_slug}/frames", "List a public camera's archived frames for one day",
		"Every still the archive holds for that day, oldest first. A day with none answers an empty list."),
		func(ctx context.Context, in *publicFramesInput) (*publicFramesOutput, error) {
			day := in.Day
			if day == "" {
				day = archive.Today()
			} else {
				var err error
				if day, err = archive.ParseDay(day); err != nil {
					return nil, invalid(ctx, "query.day", "must be a day, YYYY-MM-DD")
				}
			}
			ttl := catalogueTTL
			if day == archive.Today() {
				ttl = todayFramesTTL
			}
			at := cameraSlugPath{StateSlug: in.StateSlug, LocationSlug: in.LocationSlug, CameraSlug: in.CameraSlug}
			list, err := cached(ctx, d.Cache, "videos:v1:frames:"+at.key()+":"+day, ttl, func() (publicFrameList, error) {
				out := publicFrameList{Day: day, Timezone: tz, Data: []PublicFrame{}}
				row, err := publicCameraRow(ctx, at)
				if err != nil {
					return out, err
				}
				if d.Snapshots == nil {
					return out, nil
				}
				key, err := archiveKey(ctx, row.VideoID)
				if err != nil {
					return out, err
				}
				frames, err := d.Snapshots.Frames(key, day)
				if err != nil {
					return out, fail(ctx, http.StatusInternalServerError, "archive read failed", err)
				}
				for _, f := range frames {
					at, err := time.ParseInLocation("2006-01-02 15:04", day+" "+f.Time, archive.Location)
					if err != nil {
						continue
					}
					out.Data = append(out.Data, PublicFrame{TakenAt: at.UTC(), LocalTime: f.Time, URL: f.URL})
				}
				return out, nil
			})
			if err != nil {
				return nil, err
			}
			return &publicFramesOutput{Body: list}, nil
		})
}
