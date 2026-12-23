package handlers

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"
	"github.com/openpost/backend/internal/api/middleware"
	"github.com/openpost/backend/internal/services/lastchoices"
	"github.com/openpost/backend/internal/services/workspaceaccess"
)

type ListWorkspaceAccountLastChoicesInput struct {
	PathID string `path:"id" doc:"Workspace ID"`
}

type AccountLastChoices struct {
	SocialAccountID string         `json:"social_account_id" doc:"Connected account"`
	Settings        map[string]any `json:"settings" doc:"Destination settings the account chose on its most recent sent or scheduled post. Holds only settings that usually stay the same between posts."`
}

type ListWorkspaceAccountLastChoicesOutput struct {
	Body struct {
		Accounts []AccountLastChoices `json:"accounts" doc:"Accounts with a previous choice, ordered by account ID"`
	}
}

func (h *WorkspaceHandler) ListWorkspaceAccountLastChoices(api huma.API) {
	huma.Register(api, huma.Operation{
		OperationID: "list-workspace-account-last-choices",
		Method:      http.MethodGet,
		Path:        "/workspaces/{id}/account-last-choices",
		Summary:     "List what each connected account chose on its last post",
		Description: "Reads, from stored posts, the audience and placement settings each connected account used on its most recent sent or scheduled post, so a new post can start from them. Drafts do not count. Settings written for one post, statements about one post's content, and TikTok's viewer and interaction settings are never returned.",
		Tags:        []string{tagWorkspaces},
		Middlewares: huma.Middlewares{middleware.AuthMiddleware(api, h.auth)},
		Errors:      []int{403, 404},
	}, func(ctx context.Context, input *ListWorkspaceAccountLastChoicesInput) (*ListWorkspaceAccountLastChoicesOutput, error) {
		userID := middleware.GetUserID(ctx)
		if err := requireWorkspaceLevel(ctx, h.db, input.PathID, userID, workspaceaccess.LevelRead); err != nil {
			return nil, err
		}
		accounts, err := lastchoices.ForWorkspace(ctx, h.db, input.PathID)
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to load the accounts' last choices")
		}
		output := &ListWorkspaceAccountLastChoicesOutput{}
		output.Body.Accounts = make([]AccountLastChoices, 0, len(accounts))
		for _, account := range accounts {
			output.Body.Accounts = append(output.Body.Accounts, AccountLastChoices{
				SocialAccountID: account.SocialAccountID, Settings: account.Settings,
			})
		}
		return output, nil
	})
}
