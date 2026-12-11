package apiv1

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"
)

// CredentialOutput describes the credential a request was made with.
type CredentialOutput struct {
	Body struct {
		Kind   string `json:"kind" enum:"session,token,site" doc:"What was presented: a signed-in person's session, an account API token, or the NationCam website's own credential (not an account and not a person; it reaches only the catalogue)"`
		UserID string `json:"user_id,omitempty" doc:"The signed-in person, for a session"`
		Admin  bool   `json:"admin" doc:"Whether this is NationCam staff"`

		AccountID int32    `json:"account_id,omitempty" doc:"The account a token belongs to"`
		Scopes    []string `json:"scopes,omitempty" doc:"What a token may do"`
	}
}

func registerCredential(api huma.API) {
	huma.Register(api, huma.Operation{
		OperationID: "get-credential",
		Method:      http.MethodGet,
		Path:        "/credential",
		Summary:     "Check a credential",
		Description: "Says what the credential on this request is. Use it to confirm a token or a session works before calling anything else.",
		Tags:        []string{"Credential"},
		Security:    requires(),
	}, func(ctx context.Context, _ *struct{}) (*CredentialOutput, error) {
		p := caller(ctx)
		out := &CredentialOutput{}
		out.Body.Kind, out.Body.UserID, out.Body.Admin = p.Kind, p.UserID, p.Admin
		out.Body.AccountID, out.Body.Scopes = p.AccountID, p.Scopes
		return out, nil
	})
}
