package handlers

import (
	"context"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/openpost/backend/internal/api/middleware"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/postingplans"
	"github.com/openpost/backend/internal/services/workspaceaccess"
)

type RescheduleHeldPostsInput struct {
	Body struct {
		WorkspaceID string `json:"workspace_id" minLength:"1" doc:"Workspace ID"`
		PlanID      string `json:"plan_id,omitempty" doc:"Posting plan whose free times are filled; the default plan when omitted"`
	}
}

type RescheduledPost struct {
	PublicationID string `json:"publication_id"`
	Title         string `json:"title,omitempty"`
	ScheduledAt   string `json:"scheduled_at,omitempty" doc:"The new time (UTC). Absent when the post could not be placed."`
	Error         string `json:"error,omitempty" doc:"Why the post still waits"`
}

type RescheduleHeldPostsOutput struct {
	Body struct {
		Timezone string            `json:"timezone" doc:"Workspace time zone"`
		Posts    []RescheduledPost `json:"posts" doc:"The posts of this request, in the order in which they were planned before"`
		Left     int64             `json:"left" doc:"Held posts that are not in this answer yet. Ask again for them."`
	}
}

func (h *PublicationHandler) registerHeldPosts(api huma.API) {
	huma.Register(api, huma.Operation{
		OperationID: "reschedule-held-posts",
		Method:      http.MethodPost,
		Path:        "/publications/held/reschedule",
		Summary:     "Give held posts the next free times",
		Description: "A post whose time came while no plan was running is held: nothing of it was sent. This places up to 20 of a Workspace's held posts one after another in the free times of a posting plan, in the order they were planned, and schedules them again. It needs a running plan.",
		Tags:        []string{tagPublications},
		Middlewares: huma.Middlewares{middleware.RequestMetadataMiddleware(), middleware.AuthMiddleware(api, h.auth)},
		Errors:      []int{402, 403, 404, 409},
	}, h.rescheduleHeldPosts)
}

func (h *PublicationHandler) rescheduleHeldPosts(ctx context.Context, input *RescheduleHeldPostsInput) (*RescheduleHeldPostsOutput, error) {
	userID := middleware.GetUserID(ctx)
	if err := requireExternalDelegatedScope(ctx, "publications:schedule"); err != nil {
		return nil, err
	}
	if err := requireWorkspaceLevel(ctx, h.db, input.Body.WorkspaceID, userID, workspaceaccess.LevelEdit); err != nil {
		return nil, err
	}
	if err := requirePlanToSend(ctx, h.db, input.Body.WorkspaceID); err != nil {
		return nil, publicationMutationHTTPError(err, "failed to check the plan")
	}
	workspace, location, err := loadPlanWorkspace(ctx, h.db, input.Body.WorkspaceID)
	if err != nil {
		return nil, err
	}
	var held []models.Publication
	total, err := h.db.NewSelect().Model(&held).
		Where("workspace_id = ? AND status = ? AND held_at IS NOT NULL", workspace.ID, models.PublicationStatusScheduled).
		OrderExpr("scheduled_at ASC, id ASC").Limit(postingplans.MaxPlacements).ScanAndCount(ctx)
	if err != nil {
		return nil, huma.Error500InternalServerError("failed to load the posts that wait")
	}
	output := &RescheduleHeldPostsOutput{}
	output.Body.Timezone = location.String()
	output.Body.Posts = make([]RescheduledPost, 0, len(held))
	output.Body.Left = total - int64(len(held))
	for index := range held {
		post := &held[index]
		result := RescheduledPost{PublicationID: post.ID, Title: post.Title}
		at, err := h.rescheduleHeldPost(ctx, userID, post, workspace, location, input.Body.PlanID)
		if err != nil {
			result.Error = publicationMutationHTTPError(err, "failed to schedule the post").Error()
		} else {
			result.ScheduledAt = at.UTC().Format(time.RFC3339)
		}
		output.Body.Posts = append(output.Body.Posts, result)
	}
	return output, nil
}

// rescheduleHeldPost saves the next free time on a post, which queues it again.
func (h *PublicationHandler) rescheduleHeldPost(ctx context.Context, userID string, post *models.Publication, workspace models.Workspace, location *time.Location, planID string) (time.Time, error) {
	var accountIDs []string
	if err := h.db.NewSelect().Model((*models.Rendition)(nil)).Column("social_account_id").
		Where("publication_id = ? AND status <> ?", post.ID, models.RenditionStatusPublished).
		OrderExpr("position ASC, id ASC").Scan(ctx, &accountIDs); err != nil {
		return time.Time{}, err
	}
	if planID == "" {
		planID = postingplans.DefaultPlanID
	}
	placed, err := postingplans.Place(ctx, h.db, postingplans.PlaceInput{
		WorkspaceID: workspace.ID, PlanID: planID, AccountIDs: accountIDs, Count: 1, After: time.Now(), Location: location,
		DelayMinutes: workspace.RandomDelayMinutes, ExcludePublicationID: post.ID,
	})
	if err != nil {
		return time.Time{}, postingPlanError(err)
	}
	placement := placed.Placements[0]
	schedules := []PublicationDestinationSchedule{}
	if !placement.SameTime() {
		for _, destination := range placement.Destinations {
			schedules = append(schedules, PublicationDestinationSchedule{SocialAccountID: destination.AccountID, ScheduledAt: destination.At})
		}
	}
	err = h.publicationApplication().Update(ctx, userID, post.ID, PublicationUpdateBody{
		ExpectedRevision: post.Revision, ScheduledAt: &placement.At, DestinationSchedules: &schedules,
	})
	return placement.At, err
}
