package handler

import "context"

type OrganizationService interface {
	AuthorizeAction(ctx context.Context, userID, organizationID, action string) error
}

type OrganizationHandler struct {
	orgService OrganizationService
}

func NewOrganizationHandler(orgService OrganizationService) *OrganizationHandler {
	return &OrganizationHandler{
		orgService: orgService,
	}
}
