package apiv1

import (
	"context"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/brandon-relentnet/nationcam/api/internal/billing"
	"github.com/brandon-relentnet/nationcam/api/internal/db"
	"github.com/brandon-relentnet/nationcam/api/internal/plans"
)

// Plans and photo retention (DAN-586). What a plan gives is decided by
// internal/plans and nowhere else; this file only shows it and lets staff
// say which plan an account is on.

// Plan is one plan an account can be on.
type Plan struct {
	ID                    string `json:"id" enum:"essential,pro,premium"`
	Name                  string `json:"name" example:"Pro"`
	PhotoRetention        string `json:"photo_retention" enum:"standard,project_plus_1y,3y,permanent" doc:"How long the plan keeps a camera's photos. standard: every photo for 14 days, then one a day (the one nearest noon) for a year. project_plus_1y: every photo until one year after the project's end date. 3y: every photo for three years. permanent: every photo, for good"`
	FastestCaptureMinutes int    `json:"fastest_capture_minutes" doc:"The shortest time between two photos the plan allows, in minutes"`
	MonthlyCents          int    `json:"monthly_cents" doc:"What one camera costs for one month on this plan, in cents of the currency get-billing-config names" example:"22900"`
	WeatherRecording      bool   `json:"weather_recording" doc:"Whether the weather at the plan's locations is recorded with the photos: a model reading for the site, the nearest measured station, satellite-detected lightning and weather alerts, kept for good"`
}

// AccountPlan is the plan an account is on, as its members see it.
type AccountPlan struct {
	ID                    string `json:"id" enum:"essential,pro,premium"`
	Name                  string `json:"name" example:"Pro"`
	PhotoRetention        string `json:"photo_retention" enum:"standard,project_plus_1y,3y,permanent" doc:"How long this account's photos are kept. Usually the plan's own rule; NationCam can set a different one for an account"`
	ProjectEndDate        string `json:"project_end_date,omitempty" format:"date" doc:"The day the account's project ends, as YYYY-MM-DD; absent while it is running. A location can have its own date" example:"2027-03-31"`
	FastestCaptureMinutes int    `json:"fastest_capture_minutes" doc:"The shortest time between two photos the plan allows, in minutes"`
}

type listPlansOutput struct {
	Body struct {
		Data []Plan `json:"data"`
	}
}

// textPtr is a nullable text column as the plans package takes it.
func textPtr(t pgtype.Text) *string {
	if !t.Valid {
		return nil
	}
	return &t.String
}

// datePtr is a nullable date column as a time, nil for NULL.
func datePtr(d pgtype.Date) *time.Time {
	if !d.Valid {
		return nil
	}
	return &d.Time
}

// dateString is a nullable date column as YYYY-MM-DD, "" for NULL.
func dateString(d pgtype.Date) string {
	if !d.Valid {
		return ""
	}
	return d.Time.Format(time.DateOnly)
}

// parseDate reads an optional YYYY-MM-DD field: null (or an empty string)
// clears the date.
func parseDate(ctx context.Context, field string, o optional[string]) (pgtype.Date, error) {
	if o.Null || o.Value == "" {
		return pgtype.Date{}, nil
	}
	t, err := time.Parse(time.DateOnly, o.Value)
	if err != nil {
		return pgtype.Date{}, invalid(ctx, field, "must be a date, YYYY-MM-DD, or null")
	}
	return pgtype.Date{Time: t, Valid: true}, nil
}

// accountPlan is the plan part of an account, nil when it has no plan (or
// one this build does not know).
func accountPlan(r db.GetAccountPlanRow) *AccountPlan {
	spec := plans.For(true, textPtr(r.Plan), textPtr(r.PhotoRetention))
	p, ok := plans.Lookup(spec.Plan)
	if !ok {
		return nil
	}
	return &AccountPlan{ID: p.ID, Name: p.Name, PhotoRetention: spec.Retention,
		ProjectEndDate: dateString(r.ProjectEndDate), FastestCaptureMinutes: spec.FastestCaptureMinutes}
}

// planOf fills the parts of the account shape that come from its plan and
// its billing: the plan, where it stands, and its camera limits.
func (d Deps) planOf(ctx context.Context, store Store, accountID int32, acct *Account) error {
	r, err := store.GetAccountPlan(ctx, accountID)
	if err != nil {
		return fail(ctx, http.StatusInternalServerError, "account plan lookup failed", err)
	}
	now := d.now()
	acct.Plan, acct.Billing = accountPlan(r), billingSummary(r, now)
	rule := billing.CreationOf(r, d.Limits, now)
	acct.Limits = accountLimits(rule)
	// Over its seats: said to the account's admins, who can do something
	// about it (the same people who see the seats in its billing).
	if s := rule.Seats; s.Over() && acct.Role == "admin" {
		acct.Billing.OverSeats = &OverSeats{Seats: s.Paid, Cameras: s.Used, Message: s.Message()}
	}
	return nil
}

func registerPlans(api huma.API) {
	huma.Register(api, huma.Operation{
		OperationID: "list-plans",
		Method:      http.MethodGet,
		Path:        "/plans",
		Summary:     "List the plans an account can be on",
		Description: "What each plan gives and costs: how long photos are kept, how often a camera can be photographed, and the price of one camera for one month. " +
			"An account's own plan is on the account (see the list of accounts); only NationCam staff change it. Needs a credential but no particular scope.",
		Tags:     []string{"Accounts"},
		Security: requires(),
	}, func(context.Context, *struct{}) (*listPlansOutput, error) {
		out := &listPlansOutput{}
		for _, p := range plans.All() {
			out.Body.Data = append(out.Body.Data, Plan{ID: p.ID, Name: p.Name, PhotoRetention: p.PhotoRetention, FastestCaptureMinutes: p.FastestCaptureMinutes, MonthlyCents: p.MonthlyCents, WeatherRecording: p.WeatherRecording})
		}
		return out, nil
	})
}
