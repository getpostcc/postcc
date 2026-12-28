package handlers

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/openpost/backend/internal/services/milestones"
)

type GetInstanceMilestonesInput struct {
	Weeks int `query:"weeks" default:"12" minimum:"1" maximum:"52" doc:"How many weeks to return, the running one included"`
}

type InstanceMilestoneCohort struct {
	WeekStart        string `json:"week_start" format:"date" doc:"The Monday the week starts on, UTC"`
	Client           string `json:"client" enum:"web,ios,android,other" doc:"The client these people signed up with"`
	SignedUp         int    `json:"signed_up" doc:"People who signed up that week"`
	ConnectedAccount int    `json:"connected_account" doc:"How many of them have connected an account since"`
	WrotePost        int    `json:"wrote_post" doc:"How many of them have written a post since"`
	StartedTrial     int    `json:"started_trial" doc:"How many of them have started a trial since"`
	Published        int    `json:"published" doc:"How many of them have had a post published since"`
}

type InstanceMilestonesResponse struct {
	Cohorts []InstanceMilestoneCohort `json:"cohorts" doc:"Newest week first; weeks and clients without a sign-up are left out"`
}

type GetInstanceMilestonesOutput struct {
	Body InstanceMilestonesResponse
}

func (h *InstanceAdminHandler) registerMilestonesRoute(api huma.API, authMiddleware func(huma.Context, func(huma.Context))) {
	huma.Register(api, huma.Operation{
		OperationID: "get-instance-milestones",
		Method:      http.MethodGet,
		Path:        "/admin/milestones",
		Summary:     "Count how far new users come",
		Description: "Groups the people who signed up by week and client and counts how many of them have reached each step since: a connected account, a first post, a trial and a published post. Accounts that an administrator created and accounts that were deleted are not counted. Requires an instance-admin browser session.",
		Tags:        []string{"Admin"},
		Middlewares: huma.Middlewares{authMiddleware},
		Errors:      []int{401, 403},
	}, h.getMilestones)
}

func (h *InstanceAdminHandler) getMilestones(ctx context.Context, input *GetInstanceMilestonesInput) (*GetInstanceMilestonesOutput, error) {
	if err := requireBrowserSessionInstanceAdmin(ctx, h.db); err != nil {
		return nil, err
	}
	cohorts, err := milestones.Weekly(ctx, h.db, input.Weeks, h.now())
	if err != nil {
		return nil, huma.Error500InternalServerError("failed to count the steps of new users")
	}
	out := &GetInstanceMilestonesOutput{}
	out.Body.Cohorts = make([]InstanceMilestoneCohort, len(cohorts))
	for index, cohort := range cohorts {
		out.Body.Cohorts[index] = InstanceMilestoneCohort{
			WeekStart: cohort.Week.UTC().Format("2006-01-02"), Client: cohort.Client,
			SignedUp: cohort.SignedUp, ConnectedAccount: cohort.ConnectedAccount, WrotePost: cohort.WrotePost,
			StartedTrial: cohort.StartedTrial, Published: cohort.Published,
		}
	}
	return out, nil
}
