package handlers

import (
	"context"
	"errors"
	"net/http"

	"github.com/openpost/backend/internal/deliveryfailure"
	"github.com/openpost/backend/internal/services/disabledaccounts"
	"github.com/openpost/backend/internal/services/entitlements"
	publicationservice "github.com/openpost/backend/internal/services/publications"
	"github.com/uptrace/bun"
)

// problemPlanRequired is the code of a request that was refused because it
// sends something and no plan is running. The app answers it by offering the
// plans and repeats the request once one has started.
const problemPlanRequired = deliveryfailure.CodePlanRequired

// planRequired turns the refusal of entitlements.MayPublish, wherever in err it
// is, into the answer every way in gives: 402 with the same code and sentence.
// It returns nil when err says anything else.
func planRequired(err error) error {
	var required *entitlements.PlanRequiredError
	if !errors.As(err, &required) {
		return nil
	}
	if required.AccountDisabled {
		return newProblem(http.StatusConflict, disabledaccounts.Code, required.Error())
	}
	return newProblem(http.StatusPaymentRequired, problemPlanRequired, required.Error())
}

// requirePlanToSend refuses a request that sends something from a Workspace
// without a running plan.
func requirePlanToSend(ctx context.Context, db bun.IDB, workspaceID string) error {
	err := entitlements.MayPublish(ctx, db, workspaceID)
	if err == nil {
		return nil
	}
	if refusal := planRequired(err); refusal != nil {
		return refusal
	}
	return publicationservice.NewError(publicationservice.ErrorTemporaryUnavailable, errors.New("failed to check the plan"))
}
