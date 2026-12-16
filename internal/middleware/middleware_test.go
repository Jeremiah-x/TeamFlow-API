package middleware_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/jeremiah-x2/teamflow-api/internal/auth"
)

// type FakeOrganizationAuthorizer struct {
// 	Err            error
// 	CallCount      int
// 	UserID         string
// 	OrganizationID string
// 	Action         string
// }

// func (o *FakeOrganizationAuthorizer) AuthorizeAction(ctx context.Context, userID, organizationID, action string) error {
// 	o.CallCount++
// 	if o.Err != nil {
// 		return o.Err
// 	}

// 	return nil
// }

func TestAuthMiddleware(t *testing.T) {
	r := chi.NewRouter()
	userID := "3b84acc2-65e2-4cb0-9eda-045525aa846f"
	orgID := "3b434sds-ae11-43b0-9ere-435525aa43d3"
	secret := "my-secret"
	// fkOrgAuth = &FakeOrganizationAuthorizer{
	// 	UserID:         userID,
	// 	OrganizationID: orgID,
	// }

	token, err := auth.GenerateAccessToken(userID, secret)

	if err != nil {
		t.Fatalf("error generating jwt")
	}

	// r.Get("/organizations/{organization_id}/projects")
	req := httptest.NewRequest(http.MethodPost, "/organizations/"+orgID+"/projects", nil)
	req.Header.Set("Authorization", "Bearer "+token)

	rec := httptest.NewRecorder()

	r.ServeHTTP(rec, req)
}
