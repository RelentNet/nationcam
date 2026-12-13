package apiv1

import (
	"context"
	"fmt"
	"net/http"

	"github.com/brandon-relentnet/nationcam/api/internal/db"
	"github.com/brandon-relentnet/nationcam/api/internal/plans"
)

// entitled is the one gate in front of every paid setting (DAN-585). It says
// whether a camera's plan gives what is being asked for, and answers 403 when
// it does not:
//
//   - the camera has no account (a camera NationCam runs itself, public or
//     not), or its account has no plan: nothing paid, whatever is asked;
//   - its account's plan does not cover the need (Essential asked for a photo
//     a minute).
//
// What a plan gives is plans.For's answer; this only reads the camera's
// account and words the refusal.
//
// Staff do not bypass it. The gate is about what the camera is entitled to,
// not who is asking, and staff are the ones who would otherwise switch a paid
// feature on for a free camera by mistake. It takes the camera row, so it can
// only run after the caller was allowed to see the camera (oneCamera): the
// refusal tells them nothing they could not already read.
//
// Callers today: set-camera-capture-interval for anything faster than the
// standard interval. Any later paid operation (time-lapse export, share
// links) calls it the same way with its own Need.
func (d Deps) entitled(ctx context.Context, cam db.ListCamerasV1Row, need plans.Need) (plans.Spec, error) {
	refuse := func(spec plans.Spec, why string) (plans.Spec, error) {
		return spec, fail(ctx, http.StatusForbidden, why)
	}
	notPaid := fmt.Sprintf("camera %d is not on a paid plan: ", cam.VideoID)
	if cam.AccountID == nil {
		return refuse(plans.For(false, nil, nil), notPaid+"it has no account")
	}
	r, err := d.Store.GetAccountPlan(ctx, *cam.AccountID)
	if isNotFound(err) { // the account went away since the camera was read
		return refuse(plans.For(false, nil, nil), notPaid+"it has no account")
	}
	if err != nil {
		return plans.Spec{}, fail(ctx, http.StatusInternalServerError, "account plan lookup failed", err)
	}
	spec := plans.For(true, textPtr(r.Plan), textPtr(r.PhotoRetention))
	if !spec.Paid {
		if spec.Plan != "" {
			return refuse(spec, notPaid+"its account's plan is not one this server knows")
		}
		return refuse(spec, notPaid+"its account has no plan")
	}
	if ok, why := spec.Covers(need); !ok {
		return refuse(spec, why)
	}
	return spec, nil
}

// effectiveCaptureMinutes is how often a camera is really photographed: what
// is stored, or its plan's fastest when that is slower.
func effectiveCaptureMinutes(r db.ListCamerasV1Row) int {
	return plans.EffectiveCaptureMinutes(int(r.CaptureIntervalMinutes),
		plans.For(r.AccountID != nil, textPtr(r.AccountPlan), nil))
}
