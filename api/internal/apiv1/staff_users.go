package apiv1

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/brandon-relentnet/nationcam/api/internal/db"
	mw "github.com/brandon-relentnet/nationcam/api/internal/middleware"
)

// Directory is the sign-in provider's own list of people and roles, read
// through its management connection. nil when that connection is not
// configured: the three operations then answer 503.
type Directory interface {
	// Users returns one page of people (page counts from 1) and how many
	// there are in all.
	Users(ctx context.Context, page, pageSize int) (users []StaffUser, total int, err error)
	Stats(ctx context.Context) (StaffUserStats, error)
	Roles(ctx context.Context) ([]StaffRole, error)
}

// StaffUser is a person as the sign-in provider knows them.
type StaffUser struct {
	ID           string     `json:"id" doc:"The id memberships and created_by fields carry"`
	Name         string     `json:"name"`
	Email        string     `json:"email"`
	CreatedAt    *time.Time `json:"created_at,omitempty"`
	LastSignInAt *time.Time `json:"last_sign_in_at,omitempty" doc:"Absent for someone who has never signed in"`
	Roles        []string   `json:"roles" doc:"The names of the roles they hold"`
}

// StaffUserStats counts the people who can sign in.
type StaffUserStats struct {
	Total  int `json:"total"`
	New7d  int `json:"new_7d" doc:"Signed up in the last 7 days"`
	New30d int `json:"new_30d" doc:"Signed up in the last 30 days"`
	Admins int `json:"admins" doc:"People holding a role that grants the admin scope"`
}

// StaffRole is a role at the sign-in provider.
type StaffRole struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	IsDefault   bool     `json:"is_default" doc:"Given to everyone who signs up"`
	UserCount   int      `json:"user_count"`
	Scopes      []string `json:"scopes" doc:"The permissions the role grants"`
}

type staffUsersInput struct {
	Limit  int    `query:"limit" minimum:"1" maximum:"200" default:"50" doc:"How many to return. Keep it the same from page to page"`
	Cursor string `query:"cursor" doc:"The next_cursor of the previous page; leave out for the first page"`
}

type staffUsersOutput struct {
	Body struct {
		Data       []StaffUser `json:"data"`
		NextCursor string      `json:"next_cursor,omitempty" doc:"Pass as cursor to get the next page; absent on the last page"`
		Total      int         `json:"total" doc:"How many people there are in all"`
	}
}

type staffUserStatsOutput struct{ Body StaffUserStats }

type staffRolesOutput struct {
	Body struct {
		Data []StaffRole `json:"data"`
	}
}

// streamLeft records a stream a staff delete could not remove.
func streamLeft(ctx context.Context, row db.ListCamerasV1Row, err error) {
	slog.Warn("v1 staff: camera deleted but its stream was left on the streaming server",
		"request_id", mw.RequestIDFrom(ctx), "camera_id", row.VideoID, "stream_id", row.StreamID.String, "error", err)
}

func registerStaffUsers(api huma.API, d Deps) {
	const whenOff = " Answers 503 when the connection to the sign-in provider is not set up, and 502 when the provider cannot be reached. Answers are reused for about a minute."

	directory := func(ctx context.Context) (Directory, error) {
		if d.Directory == nil {
			return nil, fail(ctx, http.StatusServiceUnavailable, "the connection to the sign-in provider is not set up on this server")
		}
		return d.Directory, nil
	}
	unreachable := func(ctx context.Context, err error) error {
		slog.Error("v1 staff: sign-in provider call failed", "request_id", mw.RequestIDFrom(ctx), "error", err)
		return fail(ctx, http.StatusBadGateway, "the sign-in provider could not be asked")
	}

	huma.Register(api, staffOp("list-users", http.MethodGet, "/staff/users", "List the people who can sign in",
		"The sign-in provider's users with the roles each holds."+whenOff),
		func(ctx context.Context, in *staffUsersInput) (*staffUsersOutput, error) {
			dir, err := directory(ctx)
			if err != nil {
				return nil, err
			}
			// The provider pages by number; the cursor carries the next page.
			after, err := decodeCursor(ctx, in.Cursor)
			if err != nil {
				return nil, err
			}
			limit := in.Limit
			if limit == 0 {
				limit = defaultPageSize
			}
			page := int(after) + 1
			users, total, err := dir.Users(ctx, page, limit)
			if err != nil {
				return nil, unreachable(ctx, err)
			}
			out := &staffUsersOutput{}
			out.Body.Data, out.Body.Total = users, total
			if out.Body.Data == nil {
				out.Body.Data = []StaffUser{}
			}
			if len(users) == limit && page*limit < total {
				out.Body.NextCursor = encodeCursor(int32(page))
			}
			return out, nil
		})

	huma.Register(api, staffOp("get-user-stats", http.MethodGet, "/staff/users/stats", "Count the people who can sign in",
		"How many there are, how many are new, and how many are staff."+whenOff),
		func(ctx context.Context, _ *struct{}) (*staffUserStatsOutput, error) {
			dir, err := directory(ctx)
			if err != nil {
				return nil, err
			}
			stats, err := dir.Stats(ctx)
			if err != nil {
				return nil, unreachable(ctx, err)
			}
			return &staffUserStatsOutput{Body: stats}, nil
		})

	huma.Register(api, staffOp("list-roles", http.MethodGet, "/staff/roles", "List the sign-in provider's roles",
		"Every role with how many people hold it and the permissions it grants."+whenOff),
		func(ctx context.Context, _ *struct{}) (*staffRolesOutput, error) {
			dir, err := directory(ctx)
			if err != nil {
				return nil, err
			}
			roles, err := dir.Roles(ctx)
			if err != nil {
				return nil, unreachable(ctx, err)
			}
			out := &staffRolesOutput{}
			if out.Body.Data = roles; roles == nil {
				out.Body.Data = []StaffRole{}
			}
			return out, nil
		})
}
