package handlers

import (
	"context"
	"net/http"
	"strings"

	"github.com/danielgtaylor/huma/v2"
	"github.com/openpost/backend/internal/api/middleware"
	analyticsservice "github.com/openpost/backend/internal/services/analytics"
)

type GetRecommendedTimesInput struct {
	WorkspaceID string `query:"workspace_id" required:"true" doc:"Workspace ID"`
	AccountIDs  string `query:"account_ids" doc:"Optional comma-separated social account IDs the post will go to. Every active account of the Workspace when empty."`
}

type GetRecommendedTimesOutput struct {
	Body analyticsservice.RecommendedTimes
}

// commonPostingHours are the customary hours offered when an account's own
// results say nothing yet: the same ones the weekly posting schedule suggests
// for three posts a day.
func commonPostingHours() []int {
	slots := suggestionTemplates[3]
	hours := make([]int, 0, len(slots))
	for _, slot := range slots {
		hours = append(hours, slot.Hour)
	}
	return hours
}

func (h *AnalyticsHandler) registerRecommendedTimesRoute(api huma.API) {
	huma.Register(api, huma.Operation{
		OperationID: "get-recommended-posting-times",
		Method:      http.MethodGet,
		Path:        "/analytics/recommended-times",
		Summary:     "Suggest when to schedule the next post",
		Description: "Returns up to three upcoming times in the Workspace time zone. A time is marked own when earlier posts of the chosen accounts did better than those accounts usually do at that hour, judged from stored results of the last 90 days; an account needs at least 10 measured posts that have been out for three days. Otherwise customary hours are returned and marked common. YouTube results are never scored. Reads stored results only.",
		Tags:        []string{tagAnalytics},
		Middlewares: huma.Middlewares{middleware.AuthMiddleware(api, h.auth)},
		Errors:      []int{403, 500},
	}, func(ctx context.Context, input *GetRecommendedTimesInput) (*GetRecommendedTimesOutput, error) {
		if err := h.requireWorkspaceAccess(ctx, input.WorkspaceID, false); err != nil {
			return nil, err
		}
		times, err := h.service.RecommendedTimes(ctx, input.WorkspaceID, analyticsservice.RecommendedTimesOptions{
			AccountIDs:  strings.Split(input.AccountIDs, ","),
			CommonHours: commonPostingHours(),
		})
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to load recommended times")
		}
		return &GetRecommendedTimesOutput{Body: times}, nil
	})
}
