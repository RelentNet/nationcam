package apiv1

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/brandon-relentnet/nationcam/api/internal/db"
	"github.com/brandon-relentnet/nationcam/api/internal/plans"
	"github.com/brandon-relentnet/nationcam/api/internal/webhooks"
)

// The staff side of the catalogue: every camera, location and state, whatever
// its status, visibility or account, with the fields only staff set.

const defaultCameraType = "application/x-mpegURL"

// StaffState is a US state with what staff edit.
type StaffState struct {
	ID            int32     `json:"id"`
	Name          string    `json:"name"`
	Slug          string    `json:"slug"`
	Description   string    `json:"description"`
	About         string    `json:"about" doc:"The editorial copy on the state's page; may be empty"`
	Upcoming      bool      `json:"upcoming" doc:"A state whose first camera is confirmed but not live yet"`
	Branding      Branding  `json:"branding"`
	LocationCount int32     `json:"location_count" doc:"Every location in the state, any status"`
	CameraCount   int32     `json:"camera_count" doc:"Every camera in the state, any status"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

func staffState(r db.ListStatesStaffV1Row) StaffState {
	return StaffState{
		ID: r.StateID, Name: r.Name, Slug: r.Slug, Description: r.Description, About: r.About, Upcoming: r.Upcoming,
		Branding: Branding{
			HeroURL: r.HeroUrl, HeroKind: r.HeroKind, LogoURL: r.LogoUrl, SponsorURL: r.SponsorUrl,
			SponsorLink: r.SponsorLink, TitleURL: r.TitleUrl, TourismName: r.TourismName, TourismURL: r.TourismUrl,
		},
		LocationCount: r.LocationCount, CameraCount: r.CameraCount,
		CreatedAt: r.CreatedAt.UTC(), UpdatedAt: r.UpdatedAt.UTC(),
	}
}

// ── Inputs and outputs ───────────────────────────────────────────────

type staffCamerasInput struct {
	Limit  int    `query:"limit" minimum:"1" maximum:"200" default:"50" doc:"How many to return"`
	Cursor string `query:"cursor" doc:"The next_cursor of the previous page; leave out for the first page"`
	Status string `query:"status" enum:"pending,active,paused,rejected,inactive" doc:"Only cameras in this status"`
	// The "new private cameras" list: what went live without anyone looking.
	Unreviewed bool `query:"unreviewed" doc:"true: only cameras that went live without a review (a paying account's private cameras). They are watched by their account's members already; staff look them over here and reject what should not be streamed"`
}

type staffCamerasOutput struct {
	Body struct {
		Data       []StaffCamera `json:"data"`
		NextCursor string        `json:"next_cursor,omitempty" doc:"Pass as cursor to get the next page; absent on the last page"`
	}
}

type staffLocationsInput struct {
	Limit  int    `query:"limit" minimum:"1" maximum:"200" default:"50" doc:"How many to return"`
	Cursor string `query:"cursor" doc:"The next_cursor of the previous page; leave out for the first page"`
	Status string `query:"status" enum:"pending,approved,rejected" doc:"Only locations in this status"`
}

type staffLocationsOutput struct {
	Body struct {
		Data       []StaffLocation `json:"data"`
		NextCursor string          `json:"next_cursor,omitempty" doc:"Pass as cursor to get the next page; absent on the last page"`
	}
}

type staffStatesOutput struct {
	Body struct {
		Data []StaffState `json:"data"`
	}
}

type staffStateOutput struct{ Body StaffState }

type createStaffCameraInput struct {
	Body struct {
		Name        string `json:"name" minLength:"1" maxLength:"120"`
		Source      string `json:"source" minLength:"1" maxLength:"2000" doc:"Where the video is read from: a stream or file address"`
		StillSource string `json:"still_source,omitempty" maxLength:"2000" doc:"An https address of a JPEG that always shows the camera's latest picture, for a camera that is not on NationCam's streaming server (an outside stream has no still of its own). NationCam reads it about once a minute at most and makes the poster, the still and the photo archive from it"`
		Type        string `json:"type,omitempty" maxLength:"100" doc:"The media type; an HLS stream when left out" example:"application/x-mpegURL"`
		StateID     int32  `json:"state_id" minimum:"1"`
		LocationID  *int32 `json:"location_id,omitempty" minimum:"1"`
		Status      string `json:"status,omitempty" enum:"pending,active,paused,rejected,inactive" doc:"active when left out"`
		About       string `json:"about,omitempty" maxLength:"20000"`
	}
}

type createStaffCameraOutput struct {
	Location string `header:"Location"`
	Body     StaffCamera
}

type updateStaffCameraInput struct {
	CameraID int32 `path:"camera_id" minimum:"1" doc:"The camera"`
	Body     struct {
		Name        *string         `json:"name,omitempty" minLength:"1" maxLength:"120"`
		Source      *string         `json:"source,omitempty" minLength:"1" maxLength:"2000"`
		StillSource *string         `json:"still_source,omitempty" maxLength:"2000" doc:"An https address of a JPEG that always shows the camera's latest picture, for a camera that is not on NationCam's streaming server (an outside stream has no still of its own). NationCam reads it about once a minute at most and makes the poster, the still and the photo archive from it. An empty string clears it"`
		Type        *string         `json:"type,omitempty" minLength:"1" maxLength:"100"`
		StateID     *int32          `json:"state_id,omitempty" minimum:"1"`
		LocationID  optional[int32] `json:"location_id,omitempty" doc:"null takes the camera out of its location"`
		Status      *string         `json:"status,omitempty" enum:"pending,active,paused,rejected,inactive" doc:"Set directly, outside review. The stream is not started or stopped"`
		About       *string         `json:"about,omitempty" maxLength:"20000" doc:"An empty string clears it"`
	}
}

type createStaffLocationInput struct {
	Body struct {
		Name          string       `json:"name" minLength:"1" maxLength:"120"`
		StateID       int32        `json:"state_id" minimum:"1"`
		Description   string       `json:"description,omitempty" maxLength:"2000"`
		About         string       `json:"about,omitempty" maxLength:"20000"`
		Address       string       `json:"address,omitempty" maxLength:"500"`
		Coordinates   *Coordinates `json:"coordinates,omitempty"`
		Host          *Host        `json:"host,omitempty"`
		Branding      *Branding    `json:"branding,omitempty"`
		NOAAStationID string       `json:"noaa_station_id,omitempty" maxLength:"60" doc:"The tide station to use. Left out: the nearest. none: no tides"`
		USGSSiteID    string       `json:"usgs_site_id,omitempty" maxLength:"60" doc:"The river gauge to use. Left out: the nearest. none: no river stage"`
	}
}

type createStaffLocationOutput struct {
	Location string `header:"Location"`
	Body     StaffLocation
}

type updateStaffLocationInput struct {
	LocationID int32 `path:"location_id" minimum:"1" doc:"The location"`
	Body       struct {
		Name          *string               `json:"name,omitempty" minLength:"1" maxLength:"120"`
		StateID       *int32                `json:"state_id,omitempty" minimum:"1"`
		Description   *string               `json:"description,omitempty" maxLength:"2000"`
		About         *string               `json:"about,omitempty" maxLength:"20000"`
		Address       *string               `json:"address,omitempty" maxLength:"500"`
		Coordinates   optional[Coordinates] `json:"coordinates,omitempty" doc:"Replaces both numbers; null removes the location from the map"`
		Host          optional[Host]        `json:"host,omitempty" doc:"Replaces the whole host; null clears it"`
		Branding      optional[Branding]    `json:"branding,omitempty" doc:"Replaces all the branding; null clears it"`
		NOAAStationID *string               `json:"noaa_station_id,omitempty" maxLength:"60" doc:"An empty string goes back to the nearest station"`
		USGSSiteID    *string               `json:"usgs_site_id,omitempty" maxLength:"60" doc:"An empty string goes back to the nearest gauge"`

		ProjectEndDate          optional[string] `json:"project_end_date,omitempty" format:"date" doc:"The day the project at this location ends, as YYYY-MM-DD; null clears it, and the account's own date is used" example:"2027-03-31"`
		ConfirmShorterRetention bool             `json:"confirm_shorter_retention,omitempty" doc:"Needed when the new project end date would keep this location's photos for less time than now: photos that no longer fit are deleted for good within the hour"`
	}
}

type createStaffStateInput struct {
	Body struct {
		Name        string    `json:"name" minLength:"1" maxLength:"120"`
		Description string    `json:"description,omitempty" maxLength:"2000"`
		About       string    `json:"about,omitempty" maxLength:"20000"`
		Upcoming    bool      `json:"upcoming,omitempty"`
		Branding    *Branding `json:"branding,omitempty"`
	}
}

type statePath struct {
	StateID int32 `path:"state_id" minimum:"1" doc:"The state"`
}

type updateStaffStateInput struct {
	StateID int32 `path:"state_id" minimum:"1" doc:"The state"`
	Body    struct {
		Name        *string            `json:"name,omitempty" minLength:"1" maxLength:"120"`
		Description *string            `json:"description,omitempty" maxLength:"2000"`
		About       *string            `json:"about,omitempty" maxLength:"20000"`
		Upcoming    *bool              `json:"upcoming,omitempty"`
		Branding    optional[Branding] `json:"branding,omitempty" doc:"Replaces all the branding; null clears it"`
	}
}

// brandingOf checks a branding (nil is none) and returns what to store.
func brandingOf(ctx context.Context, b *Branding) (Branding, error) {
	out := Branding{}
	if b != nil {
		out = *b
	}
	return out, out.check(ctx)
}

func registerStaffCatalog(api huma.API, d Deps) {
	store := d.Store

	// ── Cameras ──────────────────────────────────────────────────────

	huma.Register(api, staffOp("list-all-cameras", http.MethodGet, "/staff/cameras", "List every camera",
		"Every camera of every account and of none, in any status and visibility, oldest first, with the source its video is read from. "+
			"`unreviewed=true` narrows it to the private cameras of paying accounts that went live without a review."),
		func(ctx context.Context, in *staffCamerasInput) (*staffCamerasOutput, error) {
			after, err := decodeCursor(ctx, in.Cursor)
			if err != nil {
				return nil, err
			}
			limit := in.Limit
			if limit == 0 {
				limit = defaultPageSize
			}
			rows, err := store.ListCamerasV1(ctx, db.ListCamerasV1Params{Status: pgText(in.Status), Unreviewed: in.Unreviewed, AfterID: after, RowLimit: int32(limit) + 1})
			if err != nil {
				return nil, fail(ctx, http.StatusInternalServerError, "camera list failed", err)
			}
			out := &staffCamerasOutput{}
			if len(rows) > limit {
				rows = rows[:limit]
				out.Body.NextCursor = encodeCursor(rows[limit-1].VideoID)
			}
			out.Body.Data = make([]StaffCamera, len(rows))
			for i, r := range rows {
				out.Body.Data[i] = d.staffCamera(r)
			}
			return out, nil
		})

	// knownLocation makes a bad location_id a field error instead of a
	// foreign-key failure.
	knownLocation := func(ctx context.Context, id *int32) error {
		if id == nil {
			return nil
		}
		rows, err := store.ListLocationsV1(ctx, db.ListLocationsV1Params{LocationID: id, RowLimit: 1})
		if err != nil {
			return fail(ctx, http.StatusInternalServerError, "location lookup failed", err)
		}
		if len(rows) == 0 {
			return invalid(ctx, "body.location_id", "is not a location")
		}
		return nil
	}

	createCam := staffOp("create-camera", http.MethodPost, "/staff/cameras", "Add a camera from a source address",
		"Adds a camera NationCam runs itself, from a stream or file address that already exists; no stream is started. "+
			"It belongs to no account (move it to one afterwards) and is `active` unless a status is given.")
	createCam.DefaultStatus = http.StatusCreated
	huma.Register(api, createCam, func(ctx context.Context, in *createStaffCameraInput) (*createStaffCameraOutput, error) {
		b := in.Body
		name, source := strings.TrimSpace(b.Name), strings.TrimSpace(b.Source)
		if name == "" {
			return nil, invalid(ctx, "body.name", "must not be blank")
		}
		if source == "" {
			return nil, invalid(ctx, "body.source", "must not be blank")
		}
		arg := db.CreateVideoParams{
			Title: name, Src: source, Type: strings.TrimSpace(b.Type), StateID: b.StateID, SublocationID: b.LocationID,
			Status: b.Status, About: strings.TrimSpace(b.About), CreatedBy: caller(ctx).UserID,
		}
		if arg.StillSrc = strings.TrimSpace(b.StillSource); arg.StillSrc != "" {
			if err := webhooks.ValidateURL(arg.StillSrc); err != nil {
				return nil, invalid(ctx, "body.still_source", err.Error())
			}
		}
		if arg.Type == "" {
			arg.Type = defaultCameraType
		}
		if arg.Status == "" {
			arg.Status = "active"
		}
		if err := knownLocation(ctx, b.LocationID); err != nil {
			return nil, err
		}
		created, err := store.CreateVideo(ctx, arg)
		if isForeignKeyViolation(err) {
			return nil, invalid(ctx, "body.state_id", "is not a state; see the states list")
		}
		if err != nil {
			return nil, fail(ctx, http.StatusInternalServerError, "camera insert failed", err)
		}
		d.catalogChanged(ctx)
		row, err := cameraRow(ctx, store, created.VideoID)
		if err != nil {
			return nil, err
		}
		return &createStaffCameraOutput{Location: fmt.Sprintf("%s/cameras/%d", PublicPath, row.VideoID), Body: d.staffCamera(row)}, nil
	})

	huma.Register(api, staffOp("update-camera-as-staff", http.MethodPatch, "/staff/cameras/{camera_id}", "Edit any field of a camera",
		"Changes the fields given; a field left out is left alone. Unlike the account's own edit this reaches the source, the media type, the state, the location and the status. "+
			"The account's webhooks get `camera.updated`."),
		func(ctx context.Context, in *updateStaffCameraInput) (*staffCameraOutput, error) {
			row, err := cameraRow(ctx, store, in.CameraID)
			if err != nil {
				return nil, err
			}
			b := in.Body
			if b.Name == nil && b.Source == nil && b.StillSource == nil && b.Type == nil && b.StateID == nil && !b.LocationID.Sent && b.Status == nil && b.About == nil {
				return nil, invalid(ctx, "body", "give at least one field to change")
			}
			var stillSrc *string
			if b.StillSource != nil {
				v := strings.TrimSpace(*b.StillSource)
				if v != "" {
					if err := webhooks.ValidateURL(v); err != nil {
						return nil, invalid(ctx, "body.still_source", err.Error())
					}
				}
				stillSrc = &v
			}
			arg := db.UpdateVideoParams{
				VideoID: row.VideoID, Title: row.Title, Src: row.Src, Type: row.Type, StateID: row.StateID,
				SublocationID: row.SublocationID, Status: row.Status, About: row.About,
			}
			for _, f := range []struct {
				field string
				in    *string
				out   *string
			}{{"name", b.Name, &arg.Title}, {"source", b.Source, &arg.Src}, {"type", b.Type, &arg.Type}} {
				if f.in != nil {
					if *f.out = strings.TrimSpace(*f.in); *f.out == "" {
						return nil, invalid(ctx, "body."+f.field, "must not be blank")
					}
				}
			}
			if b.StateID != nil {
				arg.StateID = *b.StateID
			}
			if b.LocationID.Sent {
				arg.SublocationID = nil
				if !b.LocationID.Null {
					id := b.LocationID.Value
					if id < 1 {
						return nil, invalid(ctx, "body.location_id", "must be a location's id, or null")
					}
					arg.SublocationID = &id
					if err := knownLocation(ctx, &id); err != nil {
						return nil, err
					}
				}
			}
			if b.Status != nil {
				arg.Status = *b.Status
			}
			if b.About != nil {
				arg.About = strings.TrimSpace(*b.About)
			}
			err = store.UpdateVideo(ctx, arg)
			if isForeignKeyViolation(err) {
				return nil, invalid(ctx, "body.state_id", "is not a state; see the states list")
			}
			if err != nil {
				return nil, fail(ctx, http.StatusInternalServerError, "camera update failed", err)
			}
			if stillSrc != nil {
				if _, err := store.SetVideoStillSrc(ctx, db.SetVideoStillSrcParams{VideoID: row.VideoID, StillSrc: *stillSrc}); err != nil {
					return nil, fail(ctx, http.StatusInternalServerError, "camera update failed", err)
				}
			}
			d.catalogChanged(ctx)
			return d.cameraChanged(ctx, row.VideoID)
		})

	delCam := staffOp("delete-camera-as-staff", http.MethodDelete, "/staff/cameras/{camera_id}", "Delete a camera, whatever the streaming server says",
		"Removes the camera. Its stream is removed too when it has one, but unlike the account's own delete a streaming server that is down or not set up does not stop the removal. "+
			"The account's webhooks get `camera.deleted`. This cannot be undone.")
	delCam.DefaultStatus = http.StatusNoContent
	huma.Register(api, delCam, func(ctx context.Context, in *cameraPath) (*struct{}, error) {
		row, err := cameraRow(ctx, store, in.CameraID)
		if err != nil {
			return nil, err
		}
		if row.StreamID.Valid {
			if d.Streams == nil {
				streamLeft(ctx, row, nil)
			} else if err := d.Streams.Delete(ctx, row.StreamID.String); err != nil {
				streamLeft(ctx, row, err)
			}
		}
		if err := store.DeleteVideo(ctx, row.VideoID); err != nil {
			return nil, fail(ctx, http.StatusInternalServerError, "camera delete failed", err)
		}
		d.catalogChanged(ctx)
		d.emit(ctx, row.AccountID, "camera.deleted", map[string]any{"id": row.VideoID, "name": row.Title})
		return nil, nil
	})

	// ── Locations ────────────────────────────────────────────────────

	huma.Register(api, staffOp("list-all-locations", http.MethodGet, "/staff/locations", "List every location",
		"Every location of every account and of none, in any status and visibility, oldest first, with its branding and weather-station settings."),
		func(ctx context.Context, in *staffLocationsInput) (*staffLocationsOutput, error) {
			after, err := decodeCursor(ctx, in.Cursor)
			if err != nil {
				return nil, err
			}
			limit := in.Limit
			if limit == 0 {
				limit = defaultPageSize
			}
			rows, err := store.ListLocationsV1(ctx, db.ListLocationsV1Params{Status: pgText(in.Status), AfterID: after, RowLimit: int32(limit) + 1})
			if err != nil {
				return nil, fail(ctx, http.StatusInternalServerError, "location list failed", err)
			}
			out := &staffLocationsOutput{}
			if len(rows) > limit {
				rows = rows[:limit]
				out.Body.NextCursor = encodeCursor(rows[limit-1].SublocationID)
			}
			out.Body.Data = make([]StaffLocation, len(rows))
			for i, r := range rows {
				out.Body.Data[i] = staffLocation(r)
			}
			return out, nil
		})

	createLoc := staffOp("create-location", http.MethodPost, "/staff/locations", "Add a location NationCam runs itself",
		"Adds a location that belongs to no account and is `approved` straight away, with its branding, host and weather-station settings.")
	createLoc.DefaultStatus = http.StatusCreated
	huma.Register(api, createLoc, func(ctx context.Context, in *createStaffLocationInput) (*createStaffLocationOutput, error) {
		b := in.Body
		name := strings.TrimSpace(b.Name)
		if name == "" {
			return nil, invalid(ctx, "body.name", "must not be blank")
		}
		hostName, hostURL, hostSince, err := hostColumns(ctx, b.Host)
		if err != nil {
			return nil, err
		}
		br, err := brandingOf(ctx, b.Branding)
		if err != nil {
			return nil, err
		}
		arg := db.CreateSublocationParams{
			Name: name, Description: strings.TrimSpace(b.Description), StateID: b.StateID,
			HeroUrl: br.HeroURL, HeroKind: br.HeroKind, LogoUrl: br.LogoURL, SponsorUrl: br.SponsorURL, SponsorLink: br.SponsorLink,
			TitleUrl: br.TitleURL, TourismName: br.TourismName, TourismUrl: br.TourismURL,
			About: strings.TrimSpace(b.About), Address: strings.TrimSpace(b.Address),
			HostName: hostName, HostUrl: hostURL, HostSince: hostSince,
			NoaaStationID: pgText(strings.TrimSpace(b.NOAAStationID)), UsgsSiteID: pgText(strings.TrimSpace(b.USGSSiteID)),
		}
		if c := b.Coordinates; c != nil {
			arg.Lat, arg.Lng = pgFloat(&c.Lat), pgFloat(&c.Lng)
		}
		created, err := store.CreateSublocation(ctx, arg)
		if isForeignKeyViolation(err) {
			return nil, invalid(ctx, "body.state_id", "is not a state; see the states list")
		}
		if err != nil {
			return nil, fail(ctx, http.StatusInternalServerError, "location insert failed", err)
		}
		d.catalogChanged(ctx)
		row, err := locationRow(ctx, store, created.SublocationID)
		if err != nil {
			return nil, err
		}
		return &createStaffLocationOutput{Location: fmt.Sprintf("%s/locations/%d", PublicPath, row.SublocationID), Body: staffLocation(row)}, nil
	})

	huma.Register(api, staffOp("update-location-as-staff", http.MethodPatch, "/staff/locations/{location_id}", "Edit any field of a location",
		"Changes the fields given; a field left out is left alone. `coordinates`, `host` and `branding` are each replaced whole, and null clears them. "+
			"Unlike the account's own edit this reaches the editorial copy, the branding, the weather-station settings and `project_end_date` (the day the project here ends, which decides how long photos are kept on a plan that counts from it). "+
			"A date that would keep photos for less time than now is refused with 422 unless `confirm_shorter_retention` is true. The account's webhooks get `location.updated`."),
		func(ctx context.Context, in *updateStaffLocationInput) (*staffLocationOutput, error) {
			row, err := locationRow(ctx, store, in.LocationID)
			if err != nil {
				return nil, err
			}
			b := in.Body
			if b.Name == nil && b.StateID == nil && b.Description == nil && b.About == nil && b.Address == nil &&
				!b.Coordinates.Sent && !b.Host.Sent && !b.Branding.Sent && b.NOAAStationID == nil && b.USGSSiteID == nil && !b.ProjectEndDate.Sent {
				return nil, invalid(ctx, "body", "give at least one field to change")
			}
			projectEnd, err := parseDate(ctx, "body.project_end_date", b.ProjectEndDate)
			if err != nil {
				return nil, err
			}
			// The date only decides anything for an account's cameras; there
			// it must not shorten how long photos are kept without a yes.
			if b.ProjectEndDate.Sent && row.AccountID != nil && !b.ConfirmShorterRetention {
				acct, err := store.GetAccountPlan(ctx, *row.AccountID)
				if err != nil {
					return nil, fail(ctx, http.StatusInternalServerError, "account plan lookup failed", err)
				}
				rule := plans.For(true, textPtr(acct.Plan), textPtr(acct.PhotoRetention)).Retention
				was, now := datePtr(row.ProjectEndDate), datePtr(projectEnd)
				if was == nil {
					was = datePtr(acct.ProjectEndDate)
				}
				if now == nil {
					now = datePtr(acct.ProjectEndDate)
				}
				if plans.Shorter(rule, was, rule, now) {
					return nil, shorterRetention(ctx, "an earlier project end date")
				}
			}
			arg := db.UpdateSublocationParams{
				SublocationID: row.SublocationID, Name: row.Name, Description: row.Description, StateID: row.StateID,
				HeroUrl: row.HeroUrl, HeroKind: row.HeroKind, LogoUrl: row.LogoUrl, SponsorUrl: row.SponsorUrl, SponsorLink: row.SponsorLink,
				TitleUrl: row.TitleUrl, TourismName: row.TourismName, TourismUrl: row.TourismUrl,
				About: row.About, Lat: row.Lat, Lng: row.Lng, HostName: row.HostName, HostUrl: row.HostUrl, HostSince: row.HostSince,
				Address: row.Address, NoaaStationID: pgText(row.NoaaStationID), UsgsSiteID: pgText(row.UsgsSiteID),
			}
			if b.Name != nil {
				if arg.Name = strings.TrimSpace(*b.Name); arg.Name == "" {
					return nil, invalid(ctx, "body.name", "must not be blank")
				}
			}
			if b.StateID != nil {
				arg.StateID = *b.StateID
			}
			if b.Description != nil {
				arg.Description = strings.TrimSpace(*b.Description)
			}
			if b.About != nil {
				arg.About = strings.TrimSpace(*b.About)
			}
			if b.Address != nil {
				arg.Address = strings.TrimSpace(*b.Address)
			}
			if b.Coordinates.Sent {
				arg.Lat, arg.Lng = pgtype.Float8{}, pgtype.Float8{}
				if !b.Coordinates.Null {
					arg.Lat, arg.Lng = pgFloat(&b.Coordinates.Value.Lat), pgFloat(&b.Coordinates.Value.Lng)
				}
			}
			if b.Host.Sent {
				var h *Host
				if !b.Host.Null {
					h = &b.Host.Value
				}
				if arg.HostName, arg.HostUrl, arg.HostSince, err = hostColumns(ctx, h); err != nil {
					return nil, err
				}
			}
			if b.Branding.Sent {
				var given *Branding
				if !b.Branding.Null {
					given = &b.Branding.Value
				}
				br, err := brandingOf(ctx, given)
				if err != nil {
					return nil, err
				}
				arg.HeroUrl, arg.HeroKind, arg.LogoUrl, arg.SponsorUrl, arg.SponsorLink = br.HeroURL, br.HeroKind, br.LogoURL, br.SponsorURL, br.SponsorLink
				arg.TitleUrl, arg.TourismName, arg.TourismUrl = br.TitleURL, br.TourismName, br.TourismURL
			}
			if b.NOAAStationID != nil {
				arg.NoaaStationID = pgText(strings.TrimSpace(*b.NOAAStationID))
			}
			if b.USGSSiteID != nil {
				arg.UsgsSiteID = pgText(strings.TrimSpace(*b.USGSSiteID))
			}
			err = store.UpdateSublocation(ctx, arg)
			if isForeignKeyViolation(err) {
				return nil, invalid(ctx, "body.state_id", "is not a state; see the states list")
			}
			if err != nil {
				return nil, fail(ctx, http.StatusInternalServerError, "location update failed", err)
			}
			if b.ProjectEndDate.Sent {
				if _, err := store.SetSublocationProjectEnd(ctx, db.SetSublocationProjectEndParams{SublocationID: row.SublocationID, ProjectEndDate: projectEnd}); err != nil {
					return nil, fail(ctx, http.StatusInternalServerError, "location update failed", err)
				}
			}
			d.catalogChanged(ctx)
			return d.locationChanged(ctx, row.SublocationID)
		})

	delLoc := staffOp("delete-location-as-staff", http.MethodDelete, "/staff/locations/{location_id}", "Delete a location that has no cameras",
		"Removes the location. Same rule as the account's own delete: one that still has cameras, in any status, answers 409 `conflict`. "+
			"Delete them, or move them to another location, first. (A camera left with no location would be public on its own, "+
			"even one hidden only by a private or unapproved location.) "+
			"Its events go with it. The account's webhooks get `location.deleted`. This cannot be undone.")
	delLoc.DefaultStatus = http.StatusNoContent
	huma.Register(api, delLoc, func(ctx context.Context, in *locationPath) (*struct{}, error) {
		row, err := locationRow(ctx, store, in.LocationID)
		if err != nil {
			return nil, err
		}
		if err := d.deleteEmptyLocation(ctx, row.SublocationID, "delete them or move them to another location first"); err != nil {
			return nil, err
		}
		d.catalogChanged(ctx)
		d.emit(ctx, row.AccountID, "location.deleted", map[string]any{"id": row.SublocationID, "name": row.Name})
		return nil, nil
	})

	// ── States ───────────────────────────────────────────────────────

	oneState := func(ctx context.Context, id int32) (*staffStateOutput, error) {
		rows, err := store.ListStatesStaffV1(ctx, &id)
		if err != nil {
			return nil, fail(ctx, http.StatusInternalServerError, "state lookup failed", err)
		}
		if len(rows) == 0 {
			return nil, fail(ctx, http.StatusNotFound, "state not found")
		}
		return &staffStateOutput{Body: staffState(rows[0])}, nil
	}

	huma.Register(api, staffOp("list-all-states", http.MethodGet, "/staff/states", "List the states with what staff edit",
		"Every state by name, with its editorial copy, branding and how many locations and cameras it holds in any status."),
		func(ctx context.Context, _ *struct{}) (*staffStatesOutput, error) {
			rows, err := store.ListStatesStaffV1(ctx, nil)
			if err != nil {
				return nil, fail(ctx, http.StatusInternalServerError, "state list failed", err)
			}
			out := &staffStatesOutput{}
			out.Body.Data = make([]StaffState, len(rows))
			for i, r := range rows {
				out.Body.Data[i] = staffState(r)
			}
			return out, nil
		})

	createState := staffOp("create-state", http.MethodPost, "/staff/states", "Add a state",
		"A state with that name already existing answers 409.")
	createState.DefaultStatus = http.StatusCreated
	huma.Register(api, createState, func(ctx context.Context, in *createStaffStateInput) (*staffStateOutput, error) {
		b := in.Body
		name := strings.TrimSpace(b.Name)
		if name == "" {
			return nil, invalid(ctx, "body.name", "must not be blank")
		}
		br, err := brandingOf(ctx, b.Branding)
		if err != nil {
			return nil, err
		}
		created, err := store.CreateState(ctx, db.CreateStateParams{
			Name: name, Description: strings.TrimSpace(b.Description), About: strings.TrimSpace(b.About), Upcoming: b.Upcoming,
			HeroUrl: br.HeroURL, HeroKind: br.HeroKind, LogoUrl: br.LogoURL, SponsorUrl: br.SponsorURL, SponsorLink: br.SponsorLink,
			TitleUrl: br.TitleURL, TourismName: br.TourismName, TourismUrl: br.TourismURL,
		})
		if isUniqueViolation(err) {
			return nil, fail(ctx, http.StatusConflict, "a state with that name already exists")
		}
		if err != nil {
			return nil, fail(ctx, http.StatusInternalServerError, "state insert failed", err)
		}
		d.catalogChanged(ctx)
		return oneState(ctx, created.StateID)
	})

	huma.Register(api, staffOp("update-state", http.MethodPatch, "/staff/states/{state_id}", "Edit a state",
		"Changes the fields given; a field left out is left alone. `branding` is replaced whole, and null clears it."),
		func(ctx context.Context, in *updateStaffStateInput) (*staffStateOutput, error) {
			cur, err := oneState(ctx, in.StateID)
			if err != nil {
				return nil, err
			}
			b, s := in.Body, cur.Body
			if b.Name == nil && b.Description == nil && b.About == nil && b.Upcoming == nil && !b.Branding.Sent {
				return nil, invalid(ctx, "body", "give at least one field to change")
			}
			br := s.Branding
			if b.Branding.Sent {
				var given *Branding
				if !b.Branding.Null {
					given = &b.Branding.Value
				}
				if br, err = brandingOf(ctx, given); err != nil {
					return nil, err
				}
			}
			arg := db.UpdateStateParams{
				StateID: s.ID, Name: s.Name, Description: s.Description, About: s.About, Upcoming: s.Upcoming,
				HeroUrl: br.HeroURL, HeroKind: br.HeroKind, LogoUrl: br.LogoURL, SponsorUrl: br.SponsorURL, SponsorLink: br.SponsorLink,
				TitleUrl: br.TitleURL, TourismName: br.TourismName, TourismUrl: br.TourismURL,
			}
			if b.Name != nil {
				if arg.Name = strings.TrimSpace(*b.Name); arg.Name == "" {
					return nil, invalid(ctx, "body.name", "must not be blank")
				}
			}
			if b.Description != nil {
				arg.Description = strings.TrimSpace(*b.Description)
			}
			if b.About != nil {
				arg.About = strings.TrimSpace(*b.About)
			}
			if b.Upcoming != nil {
				arg.Upcoming = *b.Upcoming
			}
			err = store.UpdateState(ctx, arg)
			if isUniqueViolation(err) {
				return nil, fail(ctx, http.StatusConflict, "a state with that name already exists")
			}
			if err != nil {
				return nil, fail(ctx, http.StatusInternalServerError, "state update failed", err)
			}
			d.catalogChanged(ctx)
			return oneState(ctx, s.ID)
		})

	delState := staffOp("delete-state", http.MethodDelete, "/staff/states/{state_id}", "Delete a state and everything in it",
		"Removes the state together with every location and every camera in it, whichever account they belong to. Streams are not stopped and no webhook is sent. This cannot be undone.")
	delState.DefaultStatus = http.StatusNoContent
	huma.Register(api, delState, func(ctx context.Context, in *statePath) (*struct{}, error) {
		n, err := store.DeleteStateByID(ctx, in.StateID)
		if err != nil {
			return nil, fail(ctx, http.StatusInternalServerError, "state delete failed", err)
		}
		if n == 0 {
			return nil, fail(ctx, http.StatusNotFound, "state not found")
		}
		d.catalogChanged(ctx)
		return nil, nil
	})
}
