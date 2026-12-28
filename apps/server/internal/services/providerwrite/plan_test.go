package providerwrite

import (
	"context"
	"testing"
	"time"

	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/platform"
	"github.com/openpost/backend/internal/services/disabledaccounts/disabledtest"
	"github.com/openpost/backend/internal/services/entitlements"
	"github.com/stretchr/testify/require"
)

// The last gate before a platform. Whatever a way in forgot to ask, a write
// that sends something stops here while no plan runs. The rule is the
// process's, so this test does not run in parallel.
func TestNothingIsSentWithoutAPlanWhateverTheWayIn(t *testing.T) {
	db := newProviderWriteTestDB(t)
	for _, row := range []any{
		&models.Organization{ID: "org-1", Name: "Launch"},
		&models.Workspace{ID: "workspace-1", OrganizationID: "org-1", Name: "Launch"},
	} {
		_, err := db.NewInsert().Model(row).Exec(t.Context())
		require.NoError(t, err)
	}
	plans := entitlements.NewSubscriptionService(db, entitlements.NewCloudBootstrapService()).WithoutPlan(map[entitlements.LimitKey]int64{})
	entitlements.RequirePlanToPublish(&entitlements.Publishing{Plans: plans})
	t.Cleanup(func() { entitlements.RequirePlanToPublish(nil) })
	service := New(db)
	write := func(operationID, operation, publicationID string) (bool, error) {
		input := providerWriteTestInput(t, operationID)
		input.Operation = operation
		if publicationID != "" {
			input.PublicationID, input.RenditionID, input.AuthorizationID = publicationID, "rendition-"+operationID, "authorization-"+operationID
		}
		sent := false
		_, err := service.Execute(t.Context(), input, func(_ context.Context, control *Control) (platform.PublishResult, error) {
			if err := control.Begin(platform.PublishResult{RetrySafety: platform.PublishRetryNever}); err != nil {
				return platform.PublishResult{}, err
			}
			sent = true
			return platform.AcceptedPublishResult("external-" + operationID), nil
		}, nil)
		return sent, err
	}

	for _, operation := range []string{"publish", "thread_reply", "engagement_reply", "message_send", "follow", "repost", "something_new"} {
		sent, err := write("without-"+operation, operation, "")
		require.False(t, sent, operation)
		require.True(t, entitlements.IsPlanRequired(err), "%s: %v", operation, err)
	}
	for operation := range tidying {
		sent, err := write("without-"+operation, operation, "")
		require.NoError(t, err, operation)
		require.True(t, sent, "taking something back needs no plan: %s", operation)
	}

	// A post of which a part went out while the plan ran is finished.
	_, err := db.NewInsert().Model(&models.BillingSubscription{
		OrganizationID: "org-1", Provider: "paddle", ProviderCustomerID: "ctm_1", ProviderSubscriptionID: "sub_1",
		Status: "active", PlanID: "founder", EntitlementSnapshot: `{"limits":{}}`,
	}).Exec(t.Context())
	require.NoError(t, err)
	sent, err := write("first-part", "publish", "publication-1")
	require.NoError(t, err)
	require.True(t, sent)
	_, err = db.NewUpdate().Model((*models.BillingSubscription)(nil)).Set("status = 'canceled'").Where("TRUE").Exec(t.Context())
	require.NoError(t, err)
	sent, err = write("second-part", "publish", "publication-1")
	require.NoError(t, err)
	require.True(t, sent, "half a thread is worse than one post more than was paid for")
	sent, _ = write("another-post", "publish", "publication-2")
	require.False(t, sent)
}

// A post that has begun is not finished when its owner is disabled: not the
// part that nobody sent yet, and not the one a platform already holds. What
// went out before is still confirmed.
func TestADisabledOwnerStopsAPostHalfway(t *testing.T) {
	t.Parallel()
	db := newProviderWriteTestDB(t)
	for _, row := range []any{
		&models.User{ID: "owner", Email: "owner@example.com"},
		&models.Organization{ID: "org-1", Name: "Launch"},
		&models.OrganizationMember{OrganizationID: "org-1", UserID: "owner", Role: models.OrganizationRoleOwner},
		&models.Workspace{ID: "workspace-1", OrganizationID: "org-1", Name: "Launch"},
	} {
		_, err := db.NewInsert().Model(row).Exec(t.Context())
		require.NoError(t, err)
	}
	service := New(db)
	now := time.Now().UTC()
	service.now = func() time.Time { return now }
	held := func(state string) platform.PublishResult {
		return platform.PublishResult{
			SubmissionState: platform.PublishSubmissionPending, ProviderState: state, ProviderReference: "container-1",
			RetrySafety: platform.PublishRetryReconcileOnly, ReconcileAfter: time.Minute,
		}
	}
	sent, asked, out := 0, 0, false
	afterwards := func(*Control) {}
	write := func(operationID string) error {
		now = now.Add(time.Hour)
		input := providerWriteTestInput(t, operationID)
		input.PublicationID, input.RenditionID, input.AuthorizationID = "publication-1", "rendition-"+operationID, "authorization-"+operationID
		_, err := service.Execute(t.Context(), input, func(_ context.Context, control *Control) (platform.PublishResult, error) {
			if err := control.Begin(held("made")); err != nil {
				return platform.PublishResult{}, err
			}
			sent++
			return held("made"), nil
		}, nil, func(_ context.Context, control *Control, _ string) (platform.PublishResult, error) {
			if out {
				return platform.AcceptedPublishResult("external-1"), nil
			}
			if err := control.Checkpoint(held("asked")); err != nil {
				return held("made"), err
			}
			asked++
			afterwards(control)
			return held("asked"), nil
		})
		return err
	}
	pending := func(err error) {
		t.Helper()
		_, waits := IsPending(err)
		require.True(t, waits, "%v", err)
	}

	pending(write("first"))
	require.Equal(t, 1, sent)
	disabledtest.Set(t, db, "owner", true)

	var refusal *entitlements.PlanRequiredError
	require.ErrorAs(t, write("second"), &refusal)
	require.True(t, refusal.AccountDisabled)
	require.Equal(t, 1, sent, "the next part of the same post stays here")
	pending(write("first"))
	require.Zero(t, asked, "the platform is not asked to publish what it holds")
	require.Equal(t, "made", latestProviderWriteAttempt(t, db, "first").ProviderState)

	disabledtest.Set(t, db, "owner", false)
	afterwards = func(control *Control) {
		disabledtest.Set(t, db, "owner", true)
		require.NoError(t, control.Checkpoint(held("answered")), "how a step went is kept, whoever is disabled since")
		require.Equal(t, "answered", latestProviderWriteAttempt(t, db, "first").ProviderState)
	}
	pending(write("first"))
	require.Equal(t, 1, asked)
	out = true
	require.NoError(t, write("first"), "what is out is out, whoever is disabled since")
	require.Equal(t, 1, sent)
}

// Two posts read alike when only the space around their words differs.
func TestOtherWritesCompareTheWordsNotTheLineBreaksAroundThem(t *testing.T) {
	t.Parallel()
	db := newProviderWriteTestDB(t)
	now := time.Now().UTC()
	insert := func(rows ...any) {
		for _, row := range rows {
			_, err := db.NewInsert().Model(row).Exec(t.Context())
			require.NoError(t, err)
		}
	}
	insert(
		&models.SocialAccount{ID: "account-1", WorkspaceID: "workspace-1", Platform: "x", AccountID: "42", AccessTokenEnc: []byte("t")},
		&models.Rendition{ID: "own", Body: "Hello"},
	)
	same := map[string]bool{"Hello\r\n": true, "\n\tHello  ": true, "Hello\nthere": false}
	for body := range same {
		insert(&models.Rendition{ID: "rendition-" + body, PublicationID: "publication-" + body, Body: body}, &models.ProviderWriteAttempt{
			ID: body, OperationID: body, AttemptNumber: 1, WorkspaceID: "workspace-1", SocialAccountID: "account-1",
			AuthorizationID: "authorization-" + body, PublicationID: "publication-" + body, RenditionID: "rendition-" + body,
			TargetKey: "x", Provider: "x", Operation: "publish", ExternalID: body, PayloadFingerprint: "sha256:" + body,
			Status: StatusAccepted, SubmissionState: string(platform.PublishSubmissionAccepted), RetrySafety: string(platform.PublishRetryNever),
			CreatedAt: now, UpdatedAt: now,
		})
	}
	control := &Control{service: New(db), attempt: &models.ProviderWriteAttempt{OperationID: "mine", SocialAccountID: "account-1", RenditionID: "own", Provider: "x"}}
	writes, err := control.otherWrites(t.Context(), now.Add(-time.Minute))
	require.NoError(t, err)
	found := map[string]bool{}
	for _, write := range writes {
		found[write.ExternalID] = write.SameWords
	}
	require.Equal(t, same, found)
}
