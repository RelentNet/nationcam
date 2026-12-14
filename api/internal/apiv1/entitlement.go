package apiv1

import (
	"context"
	"fmt"
	"net/http"

	"github.com/brandon-relentnet/nationcam/api/internal/billing"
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
// What an account gets is plans.Resolve's answer (its plan, as far as its
// billing state leaves it: a frozen account has nothing paid); this only
// reads the camera's account and words the refusal.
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
	svc := billing.OfPlan(r).Resolve(d.now())
	spec := svc.Spec
	if !spec.Paid {
		if !svc.PrivateOn {
			// The plan is there but the account is not in service (DAN-627).
			return refuse(spec, fmt.Sprintf("camera %d's account is not in service: paid settings are off until its bill is paid", cam.VideoID))
		}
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
// is stored, or the fastest its account is entitled to when that is slower.
func (d Deps) effectiveCaptureMinutes(r db.ListCamerasV1Row) int {
	return plans.EffectiveCaptureMinutes(int(r.CaptureIntervalMinutes), d.cameraService(r).Spec)
}
