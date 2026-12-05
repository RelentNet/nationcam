package apiv1

import (
	"log/slog"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	mw "github.com/brandon-relentnet/nationcam/api/internal/middleware"
)

// ErrorResponse is the one error shape of the v1 API (docs/api-v1-conventions.md).
type ErrorResponse struct {
	status int

	Err ErrorBody `json:"error"`
}

// ErrorBody is the content of an error.
type ErrorBody struct {
	Code      string       `json:"code" doc:"Stable machine name for the kind of error" example:"not_found"`
	Message   string       `json:"message" doc:"What went wrong, for a person"`
	RequestID string       `json:"request_id,omitempty" doc:"The X-Request-Id of this request; quote it when reporting a problem"`
	Fields    []FieldError `json:"fields,omitempty" doc:"Which parts of the request were wrong; present only for validation_failed"`
}

// FieldError names one part of the request that failed a check.
type FieldError struct {
	Field   string `json:"field" doc:"Where the problem is" example:"body.name"`
	Message string `json:"message" doc:"What is wrong with it"`
}

func (e *ErrorResponse) Error() string  { return e.Err.Message }
func (e *ErrorResponse) GetStatus() int { return e.status }

// errorCode is the stable name for a status.
func errorCode(status int) string {
	switch status {
	case http.StatusBadRequest:
		return "bad_request"
	case http.StatusUnauthorized:
		return "unauthorized"
	case http.StatusForbidden:
		return "forbidden"
	case http.StatusNotFound:
		return "not_found"
	case http.StatusMethodNotAllowed:
		return "method_not_allowed"
	case http.StatusConflict:
		return "conflict"
	case http.StatusGone:
		return "gone"
	case http.StatusRequestEntityTooLarge:
		return "too_large"
	case http.StatusUnsupportedMediaType:
		return "unsupported_media_type"
	case http.StatusUnprocessableEntity:
		return "validation_failed"
	case http.StatusTooManyRequests:
		return "rate_limited"
	case http.StatusBadGateway:
		return "upstream_failed"
	case http.StatusServiceUnavailable:
		return "unavailable"
	}
	if status >= 500 {
		return "internal"
	}
	return "bad_request"
}

// newError builds the envelope. A 5xx never carries its cause: the cause is
// logged with the request id and the caller gets a fixed message.
func newError(requestID string, status int, msg string, errs ...error) huma.StatusError {
	e := &ErrorResponse{status: status, Err: ErrorBody{Code: errorCode(status), Message: msg, RequestID: requestID}}
	// 502 and 503 are the exceptions: their messages are written by this
	// package for the caller (a dependency is down), never taken from a cause.
	if status >= 500 && status != http.StatusServiceUnavailable && status != http.StatusBadGateway {
		slog.Error("internal error", "request_id", requestID, "status", status, "message", msg, "errors", errs)
		e.Err.Message = "internal error"
		return e
	}
	for _, err := range errs {
		if err == nil {
			continue
		}
		if d, ok := err.(huma.ErrorDetailer); ok {
			detail := d.ErrorDetail()
			e.Err.Fields = append(e.Err.Fields, FieldError{Field: detail.Location, Message: detail.Message})
		} else {
			e.Err.Fields = append(e.Err.Fields, FieldError{Message: err.Error()})
		}
	}
	return e
}

// installErrors makes Huma produce the envelope for every error it writes,
// its own (validation, unknown content type) and the handlers'. These are
// package-level hooks in Huma, so this is process-wide; v1 is the only Huma
// API in this process.
func installErrors() {
	huma.NewError = func(status int, msg string, errs ...error) huma.StatusError {
		return newError("", status, msg, errs...)
	}
	huma.NewErrorWithContext = func(ctx huma.Context, status int, msg string, errs ...error) huma.StatusError {
		id := ""
		if ctx != nil {
			id = mw.RequestIDFrom(ctx.Context())
		}
		return newError(id, status, msg, errs...)
	}
}

// writeRawError answers outside Huma (unknown path, wrong method) in the same
// shape.
func writeRawError(w http.ResponseWriter, r *http.Request, status int, msg string) {
	e := newError(mw.RequestIDFrom(r.Context()), status, msg).(*ErrorResponse)
	writeJSON(w, status, e)
}
