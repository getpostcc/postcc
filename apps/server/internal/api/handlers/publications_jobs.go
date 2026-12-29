package handlers

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/openpost/backend/internal/jobregistry"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/lifecycle"
	"github.com/openpost/backend/internal/services/organizationguard"
	"github.com/openpost/backend/internal/services/providerreadiness"
	"github.com/openpost/backend/internal/services/providerwrite"
	"github.com/openpost/backend/internal/services/publicationauth"
	"github.com/openpost/backend/internal/services/reconnectwait"
	"github.com/openpost/backend/internal/telemetry"
	"github.com/uptrace/bun"
)

func (h *PublicationHandler) resolveScheduledPublicationRunAtTx(
	ctx context.Context,
	tx bun.Tx,
	publication *models.Publication,
	now time.Time,
) (time.Time, int, error) {
	randomDelayMinutes := publication.RandomDelayMinutes
	if !publication.RandomDelayExplicit {
		var workspace struct {
			RandomDelayMinutes int `bun:"random_delay_minutes"`
		}
		if err := tx.NewSelect().TableExpr("workspaces").Column("random_delay_minutes").
			Where("id = ?", publication.WorkspaceID).Scan(ctx, &workspace); err != nil {
			return time.Time{}, 0, fmt.Errorf("load Workspace random delay: %w", err)
		}
		randomDelayMinutes = workspace.RandomDelayMinutes
	}
	runAt, err := resolveFuturePostRunAt(publication.ScheduledAt, randomDelayMinutes, now)
	return runAt, randomDelayMinutes, err
}

func resolveFuturePostRunAt(scheduledAt time.Time, randomDelayMinutes int, now time.Time) (time.Time, error) {
	now = now.UTC()
	if !scheduledAt.After(now) {
		return time.Time{}, errPublicationScheduleFuture
	}
	if randomDelayMinutes > 0 {
		const maxDurationMinutes = (1<<63 - 1) / int64(time.Minute)
		delayMinutes := int64(randomDelayMinutes)
		if delayMinutes > maxDurationMinutes {
			return time.Time{}, errPublicationScheduleFuture
		}
		earliestRunAt := scheduledAt.Add(-time.Duration(delayMinutes) * time.Minute)
		if !earliestRunAt.After(now) {
			return time.Time{}, errPublicationScheduleFuture
		}
	}
	actualRunAt := applyRandomDelay(scheduledAt, randomDelayMinutes)
	if !actualRunAt.After(now) {
		return time.Time{}, errPublicationScheduleFuture
	}
	return actualRunAt, nil
}

func applyRandomDelay(scheduledAt time.Time, randomDelayMinutes int) time.Time {
	if randomDelayMinutes <= 0 {
		return scheduledAt
	}
	maxOffset := 2*randomDelayMinutes + 1
	randomOffset := secureRandomInt(maxOffset) - randomDelayMinutes
	return scheduledAt.Add(time.Duration(randomOffset) * time.Minute)
}

func secureRandomInt(n int) int {
	if n <= 1 {
		return 0
	}
	var buf [8]byte
	if _, err := rand.Read(buf[:]); err == nil {
		return int(binary.BigEndian.Uint64(buf[:]) % uint64(n))
	}
	return int(time.Now().UnixNano() % int64(n))
}

func (h *PublicationHandler) queuePublicationNowExpected(
	ctx context.Context,
	publicationID string,
	expectedRevision int,
	intents ...providerreadiness.ExecutionIntent,
) (publicationEnqueueResult, error) {
	return h.queuePublicationWithRunAt(ctx, publicationID, expectedRevision, publicationauth.PolicyImmediate, normalizedReadinessIntent(intents), func(_ *models.Publication, now time.Time) (time.Time, error) {
		return now, nil
	})
}

//nolint:gocyclo // Queue creation, revision checks, schedule state, and rendition state must commit as one transition.
func (h *PublicationHandler) queuePublicationWithRunAt(
	ctx context.Context,
	publicationID string,
	expectedRevision int,
	policyMode string,
	intent providerreadiness.ExecutionIntent,
	resolveRunAt func(*models.Publication, time.Time) (time.Time, error),
) (publicationEnqueueResult, error) {
	if h.beforeQueueTransaction != nil {
		if err := h.beforeQueueTransaction(ctx); err != nil {
			return publicationEnqueueResult{}, err
		}
	}
	var result publicationEnqueueResult
	err := h.db.RunInTx(ctx, &sql.TxOptions{}, func(txCtx context.Context, tx bun.Tx) error {
		var err error
		result, err = h.queuePublicationWithRunAtTx(
			txCtx, tx, publicationID, expectedRevision, policyMode, intent, resolveRunAt,
		)
		return err
	})
	if err != nil {
		return publicationEnqueueResult{}, err
	}
	return result, nil
}

//nolint:gocyclo // Queue creation, revision checks, schedule state, and rendition state must commit as one transition.
func (h *PublicationHandler) queuePublicationWithRunAtTx(
	ctx context.Context,
	tx bun.Tx,
	publicationID string,
	expectedRevision int,
	policyMode string,
	intent providerreadiness.ExecutionIntent,
	resolveRunAt func(*models.Publication, time.Time) (time.Time, error),
) (publicationEnqueueResult, error) {
	operation := providerreadiness.OperationPublishImmediate
	if policyMode == publicationauth.PolicyScheduled {
		operation = providerreadiness.OperationPublishScheduled
	}
	publication, err := h.loadEditablePublicationTx(ctx, tx, publicationID)
	if err != nil {
		return publicationEnqueueResult{}, err
	}
	if expectedRevision > 0 && publication.Revision != expectedRevision {
		return publicationEnqueueResult{}, h.publicationRevisionConflict(ctx, tx, publication, expectedRevision)
	}
	issues, err := h.validatePublicationByIDWithDB(ctx, tx, publicationID)
	if err != nil {
		return publicationEnqueueResult{}, err
	}
	if err := publicationValidationError(issues); err != nil {
		return publicationEnqueueResult{}, err
	}
	if err := h.requirePublicationReadinessWithDB(ctx, tx, publication, operation, intent, true); err != nil {
		return publicationEnqueueResult{}, err
	}
	now := time.Now().UTC()
	runAt, err := resolveRunAt(publication, now)
	if err != nil {
		return publicationEnqueueResult{}, err
	}
	previousRandomDelayMinutes := publication.RandomDelayMinutes
	if policyMode == publicationauth.PolicyScheduled && !publication.ScheduledAt.IsZero() && runAt.Equal(publication.ScheduledAt) {
		var randomDelayMinutes int
		runAt, randomDelayMinutes, err = h.resolveScheduledPublicationRunAtTx(ctx, tx, publication, now)
		if err != nil {
			return publicationEnqueueResult{}, err
		}
		publication.RandomDelayMinutes = randomDelayMinutes
	} else {
		publication.RandomDelayMinutes = 0
	}
	if err := requirePublicationWithinReach(ctx, tx, publication.ID); err != nil {
		return publicationEnqueueResult{}, err
	}
	if err := requirePlanToSend(ctx, tx, publication.WorkspaceID); err != nil {
		return publicationEnqueueResult{}, err
	}
	if err := h.requireCoveredAccounts(ctx, tx, publication); err != nil {
		return publicationEnqueueResult{}, err
	}
	if err := planFailedDestinationsTx(ctx, tx, publicationID, now); err != nil {
		return publicationEnqueueResult{}, err
	}
	result := publicationEnqueueResult{}
	if policyMode == publicationauth.PolicyScheduled {
		charged, chargeErr := h.publicationScheduleUsageChargedForOffset(ctx, tx, publication, previousRandomDelayMinutes)
		if chargeErr != nil {
			return publicationEnqueueResult{}, chargeErr
		}
		if !charged {
			if err := h.recordScheduledPublicationUsageWithDB(ctx, tx, publication.WorkspaceID, publication.ScheduledAt); err != nil {
				return publicationEnqueueResult{}, err
			}
		}
		result.JobID, err = h.replacePublicationJobWithIntentTx(ctx, tx, publicationID, runAt, intent)
	} else {
		result.JobID, err = h.replaceImmediatePublicationJobWithIntentTx(ctx, tx, publicationID, runAt, intent)
	}
	if err != nil {
		return publicationEnqueueResult{}, err
	}
	if err := h.markPublicationQueuedTx(ctx, tx, publication, runAt, now); err != nil {
		return publicationEnqueueResult{}, err
	}
	result.Renditions, err = h.loadRenditionActionOutcomes(ctx, tx, publicationID)
	if err != nil {
		return publicationEnqueueResult{}, err
	}
	activation := &models.WorkspaceActivation{
		ID: "activation:" + publication.WorkspaceID, WorkspaceID: publication.WorkspaceID,
		PublicationID: publication.ID, CreatedAt: now,
	}
	insert, err := tx.NewInsert().Model(activation).On("CONFLICT (workspace_id) DO NOTHING").Exec(ctx)
	if err != nil {
		return publicationEnqueueResult{}, err
	}
	affected, err := insert.RowsAffected()
	if err != nil {
		return publicationEnqueueResult{}, err
	}
	result.NewlyActivated = affected == 1
	if !result.NewlyActivated {
		if err := tx.NewSelect().Model(activation).Where("workspace_id = ?", publication.WorkspaceID).Scan(ctx); err != nil {
			return publicationEnqueueResult{}, err
		}
	}
	result.ActivationID = activation.ID
	result.ActivationPublicationID = activation.PublicationID
	if result.NewlyActivated {
		event := &models.ProductAnalyticsEvent{
			ID: activation.ID, WorkspaceID: publication.WorkspaceID,
			Name: telemetry.EventWorkspaceActivated, CreatedAt: now,
		}
		if _, err := tx.NewInsert().Model(event).Exec(ctx); err != nil {
			return publicationEnqueueResult{}, err
		}
	}
	eventType := lifecycle.EventPublishQueued
	eventMessage := "Publication queued for publishing"
	if policyMode == publicationauth.PolicyScheduled {
		eventType = lifecycle.EventScheduled
		eventMessage = "Publication scheduled"
	}
	if _, err := lifecycle.NewService(tx).Record(ctx, lifecycle.EventInput{
		WorkspaceID: publication.WorkspaceID, PublicationID: publication.ID,
		Type: eventType, Status: lifecycle.StatusStarted, Message: eventMessage,
		Metadata:       map[string]any{"job_id": result.JobID, "run_at": runAt.UTC().Format(time.RFC3339Nano)},
		IdempotencyKey: eventType + ":" + result.JobID, CreatedAt: now,
	}); err != nil {
		return publicationEnqueueResult{}, err
	}
	return result, nil
}

// publicationScheduleUsageCharged reports whether the locked Publication is
// already queued under a scheduled authorization for the same UTC month, which
// already reserved its monthly scheduled-post usage. Same-month reschedules
// replace that job without a new charge; cross-month reschedules and immediate
// queues check and charge the destination month.
func (h *PublicationHandler) publicationScheduleUsageCharged(ctx context.Context, db bun.IDB, publication *models.Publication) (bool, error) {
	return h.publicationScheduleUsageChargedForOffset(ctx, db, publication, publication.RandomDelayMinutes)
}

func (h *PublicationHandler) publicationScheduleUsageChargedForOffset(ctx context.Context, db bun.IDB, publication *models.Publication, randomDelayMinutes int) (bool, error) {
	if publication.Status != models.PublicationStatusScheduled || publication.ScheduledAt.IsZero() {
		return false, nil
	}
	var authorizedTimes []time.Time
	err := db.NewSelect().TableExpr("jobs AS charged_job").
		ColumnExpr("charged_authorization.scheduled_at").
		Join("JOIN publication_authorizations AS charged_authorization ON charged_authorization.job_id = charged_job.id").
		Where(aliasedPrimaryPublishPublicationJobWhere("charged_job"), jobTypePublishPublication, publication.ID).
		Where("charged_job.status = ?", jobStatusPending).
		Where("charged_authorization.policy_mode IN (?)", bun.List([]string{
			publicationauth.PolicyScheduled, publicationauth.PolicyLegacyScheduled,
		})).
		Scan(ctx, &authorizedTimes)
	if err != nil {
		return false, err
	}
	target := publication.ScheduledAt
	offset := time.Duration(randomDelayMinutes) * time.Minute
	for _, authorizedAt := range authorizedTimes {
		// Reconstruct the nominal scheduled month from the randomized run time.
		nominal := authorizedAt.Add(-offset)
		if nominal.Year() == target.Year() && nominal.Month() == target.Month() {
			return true, nil
		}
	}
	return false, nil
}

func (h *PublicationHandler) loadRenditionActionOutcomes(
	ctx context.Context,
	db bun.IDB,
	publicationID string,
) ([]RenditionActionOutcome, error) {
	var renditions []models.Rendition
	if err := db.NewSelect().Model(&renditions).
		Where("publication_id = ?", publicationID).
		Order("position ASC", "id ASC").
		Scan(ctx); err != nil {
		return nil, err
	}
	deliveries, err := providerwrite.LoadCurrentDeliveries(ctx, db, []string{publicationID})
	if err != nil {
		return nil, err
	}
	outcomes := make([]RenditionActionOutcome, 0, len(renditions))
	for _, rendition := range renditions {
		outcome := RenditionActionOutcome{
			ID: rendition.ID, SocialAccountID: rendition.SocialAccountID,
			TargetKey: rendition.TargetKey, Platform: rendition.Platform, Status: rendition.Status,
		}
		if delivery, ok := deliveries[rendition.ID]; ok {
			outcome.Delivery = providerDeliveryResponse(delivery)
			if outcome.Delivery.RecoveryAction == providerwrite.RecoveryRetry &&
				rendition.Status != models.RenditionStatusFailed {
				outcome.Delivery.RecoveryAction = providerwrite.RecoveryNone
			}
		}
		outcomes = append(outcomes, outcome)
	}
	return outcomes, nil
}

func (h *PublicationHandler) replacePublicationJobTx(ctx context.Context, tx bun.Tx, publicationID string, runAt time.Time) (string, error) {
	return h.replacePublicationJobWithIntentTx(ctx, tx, publicationID, runAt, providerreadiness.ExecutionIntentProduction)
}

func (h *PublicationHandler) replacePublicationJobWithIntentTx(
	ctx context.Context,
	tx bun.Tx,
	publicationID string,
	runAt time.Time,
	intent providerreadiness.ExecutionIntent,
) (string, error) {
	return h.replacePublicationJobsTx(ctx, tx, publicationID, runAt, true, publicationauth.PolicyScheduled, intent)
}

func (h *PublicationHandler) replaceImmediatePublicationJobWithIntentTx(
	ctx context.Context,
	tx bun.Tx,
	publicationID string,
	runAt time.Time,
	intent providerreadiness.ExecutionIntent,
) (string, error) {
	return h.replacePublicationJobsTx(ctx, tx, publicationID, runAt, false, publicationauth.PolicyImmediate, intent)
}

//nolint:gocyclo // Queue replacement, overrides, jobs, receipts, and publication state must commit atomically.
func (h *PublicationHandler) replacePublicationJobsTx(
	ctx context.Context,
	tx bun.Tx,
	publicationID string,
	runAt time.Time,
	useScheduleOverrides bool,
	policyMode string,
	intent providerreadiness.ExecutionIntent,
) (string, error) {
	if err := lockOrganizationForPublicationMutationTx(ctx, tx, publicationID); err != nil {
		return "", err
	}
	if err := lockPublicationMutationTx(ctx, tx, publicationID); err != nil {
		return "", err
	}
	if err := h.lockActivePrimaryPublicationJobsTx(ctx, tx, publicationID); err != nil {
		return "", err
	}
	if err := h.rejectProcessingPrimaryPublicationJobTx(ctx, tx, publicationID); err != nil {
		return "", err
	}
	if policyMode == publicationauth.PolicyImmediate {
		if err := h.rejectDueImmediatePublicationJobTx(ctx, tx, publicationID); err != nil {
			return "", err
		}
	}
	if err := h.rejectProtectedPrimaryPublicationJobTx(ctx, tx, publicationID); err != nil {
		return "", err
	}
	if err := h.deletePendingPrimaryPublicationJobsTx(ctx, tx, publicationID); err != nil {
		return "", err
	}
	var publication models.Publication
	if err := tx.NewSelect().Model(&publication).Where("id = ?", publicationID).Scan(ctx); err != nil {
		return "", err
	}
	actor := publicationAuthorizationActor(ctx, publication.CreatedByID)
	batchID := uuid.NewString()
	// Published destinations are complete. Their past overrides neither block
	// rescheduling nor receive another write.
	var pending []models.Rendition
	if err := tx.NewSelect().Model(&pending).
		Where("publication_id = ? AND status <> ?", publicationID, models.RenditionStatusPublished).
		Order("position ASC", "id ASC").Scan(ctx); err != nil {
		return "", err
	}
	unclear, err := unclearDestinations(ctx, tx, publicationID)
	if err != nil {
		return "", err
	}
	pending = slices.DeleteFunc(pending, func(rendition models.Rendition) bool { return unclear[rendition.ID] })
	if len(pending) == 0 && len(unclear) > 0 {
		return "", retryEligibilityError(lifecycle.ErrRetryNeedsRecovery)
	}
	targets := make([]publicationauth.JobTarget, 0, len(pending))
	if useScheduleOverrides && slices.ContainsFunc(pending, func(rendition models.Rendition) bool { return !rendition.ScheduleOverride.IsZero() }) {
		firstJobID := ""
		for _, rendition := range pending {
			renditionRunAt := runAt
			if !rendition.ScheduleOverride.IsZero() {
				renditionRunAt = rendition.ScheduleOverride
			}
			if !renditionRunAt.After(time.Now().UTC()) {
				return "", errPublicationScheduleFuture
			}
			jobID, err := insertPublicationJobTx(ctx, tx, publicationID, rendition.ID, batchID, renditionRunAt, intent)
			if err != nil {
				return "", err
			}
			targets = append(targets, publicationauth.JobTarget{JobID: jobID, RenditionID: rendition.ID, RunAt: renditionRunAt})
			if firstJobID == "" {
				firstJobID = jobID
			}
		}
		if _, _, err := publicationauth.CreateBatch(ctx, tx, publicationauth.BatchInput{
			BatchID: batchID, PublicationID: publicationID, Actor: actor,
			Action: publicationauth.ActionPublish, PolicyMode: policyMode,
			ExecutionIntent: string(intent), ConfirmedAt: time.Now().UTC(), Targets: targets,
		}); err != nil {
			return "", err
		}
		return firstJobID, nil
	}
	jobID, err := insertPublicationJobTx(ctx, tx, publicationID, "", batchID, runAt, intent)
	if err != nil {
		return "", err
	}
	for _, rendition := range pending {
		targets = append(targets, publicationauth.JobTarget{JobID: jobID, RenditionID: rendition.ID, RunAt: runAt})
	}
	if _, _, err := publicationauth.CreateBatch(ctx, tx, publicationauth.BatchInput{
		BatchID: batchID, PublicationID: publicationID, Actor: actor,
		Action: publicationauth.ActionPublish, PolicyMode: policyMode,
		ExecutionIntent: string(intent), ConfirmedAt: time.Now().UTC(),
		Targets: targets,
	}); err != nil {
		return "", err
	}
	return jobID, nil
}

// lockOrganizationForPublicationMutationTx is the first lock of every
// Publication mutation. Lock order is organizations -> publications -> jobs ->
// renditions -> social_accounts, matching organizationguard job producers.
func lockOrganizationForPublicationMutationTx(ctx context.Context, tx bun.Tx, publicationID string) error {
	var organizationID string
	if err := tx.NewSelect().TableExpr("publications AS publication").ColumnExpr("workspace.organization_id").Join("JOIN workspaces AS workspace ON workspace.id = publication.workspace_id").Where("publication.id = ?", publicationID).Scan(ctx, &organizationID); err != nil {
		// A missing Publication is reported by the Publication lock that follows.
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		return err
	}
	if strings.TrimSpace(organizationID) == "" {
		return nil
	}
	if err := organizationguard.LockOrganization(ctx, tx, organizationID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("organization changed while scheduling the Publication")
		}
		return err
	}
	return nil
}

func insertPublicationJobTx(
	ctx context.Context,
	tx bun.Tx,
	publicationID, renditionID, authorizationBatchID string,
	runAt time.Time,
	intent providerreadiness.ExecutionIntent,
) (string, error) {
	// Callers hold the Organization, Publication and primary job locks.
	payload := map[string]string{
		"publication_id":             publicationID,
		"authorization_batch_id":     authorizationBatchID,
		"authorization_scheduled_at": runAt.UTC().Format(time.RFC3339Nano),
		"readiness_intent":           string(normalizedReadinessIntent([]providerreadiness.ExecutionIntent{intent})),
	}
	if renditionID != "" {
		payload["rendition_id"] = renditionID
	}
	job, _, err := jobregistry.Enqueue(ctx, tx, jobregistry.Spec{Type: jobTypePublishPublication, Payload: mustJSON(payload), RunAt: runAt})
	if err != nil {
		return "", err
	}
	return job.ID, nil
}

// lockPrimaryPublicationQueueTx serializes Publication mutations on the
// Publication row. FOR NO KEY UPDATE excludes other mutators while child rows
// that reference the Publication can still be inserted.
func lockPrimaryPublicationQueueTx(ctx context.Context, tx bun.Tx, publicationID string) error {
	var lockedID string
	return tx.NewSelect().
		TableExpr("publications").
		Column("id").
		Where("id = ?", publicationID).
		For("NO KEY UPDATE").
		Scan(ctx, &lockedID)
}

func (h *PublicationHandler) lockActivePrimaryPublicationJobsTx(ctx context.Context, tx bun.Tx, publicationID string) error {
	var jobIDs []string
	return tx.NewSelect().
		Model((*models.Job)(nil)).
		Column("id").
		Where(primaryPublishPublicationJobWhere(), jobTypePublishPublication, publicationID).
		Where("status IN (?)", bun.List([]string{jobStatusPending, jobStatusProcessing, "failed"})).
		Order("id ASC").
		For("UPDATE").
		Scan(ctx, &jobIDs)
}

// deletePendingPrimaryPublicationJobsTx takes back every planned delivery of a
// post, those that wait for their account to be reconnected included.
func (h *PublicationHandler) deletePendingPrimaryPublicationJobsTx(ctx context.Context, tx bun.Tx, publicationID string) error {
	if _, err := tx.NewDelete().
		Model((*models.Job)(nil)).
		Where(primaryPublishPublicationJobWhere(), jobTypePublishPublication, publicationID).
		Where("status = ?", jobStatusPending).
		Exec(ctx); err != nil {
		return err
	}
	return reconnectwait.End(ctx, tx, publicationID)
}

func (h *PublicationHandler) rejectProcessingPrimaryPublicationJobTx(ctx context.Context, tx bun.Tx, publicationID string) error {
	count, err := tx.NewSelect().
		Model((*models.Job)(nil)).
		Where(primaryPublishPublicationJobWhere(), jobTypePublishPublication, publicationID).
		Where("status = ?", jobStatusProcessing).
		Count(ctx)
	if err != nil {
		return err
	}
	if count > 0 {
		return errPublicationAlreadyProcessing
	}
	return nil
}

// rejectDueImmediatePublicationJobTx refuses to publish a post again while the
// same revision is about to go out, such as when two phones press Publish
// together. A delivery that waits to be retried can still be sent at once.
func (h *PublicationHandler) rejectDueImmediatePublicationJobTx(ctx context.Context, tx bun.Tx, publicationID string) error {
	due, err := tx.NewSelect().
		TableExpr("jobs AS due_job").
		Join("JOIN publication_authorizations AS due_authorization ON due_authorization.job_id = due_job.id").
		Join("JOIN publications AS due_publication ON due_publication.id = due_authorization.publication_id").
		Where(aliasedPrimaryPublishPublicationJobWhere("due_job"), jobTypePublishPublication, publicationID).
		Where("due_job.status = ? AND due_job.attempts = 0 AND due_job.run_at <= ?", jobStatusPending, time.Now().UTC()).
		Where("due_authorization.policy_mode = ?", publicationauth.PolicyImmediate).
		Where("due_authorization.publication_revision = due_publication.revision").
		Exists(ctx)
	if err != nil {
		return err
	}
	if due {
		return errPublicationAlreadyProcessing
	}
	return nil
}

// rejectPendingPrimaryPublicationJobTx keeps one destination from being sent by
// two jobs. The job of a destination that waits for its account sends no other,
// so it does not count.
func (h *PublicationHandler) rejectPendingPrimaryPublicationJobTx(ctx context.Context, tx bun.Tx, publicationID string) error {
	count, err := tx.NewSelect().
		Model((*models.Job)(nil)).
		Where(primaryPublishPublicationJobWhere(), jobTypePublishPublication, publicationID).
		Where("status = ?", jobStatusPending).
		Where("COALESCE(payload ->> 'waiting_since', '') = ''").
		Count(ctx)
	if err != nil {
		return err
	}
	if count > 0 {
		return errPublicationAlreadyProcessing
	}
	return nil
}

func (h *PublicationHandler) rejectUnresolvedPublicationTargetsTx(
	ctx context.Context,
	tx bun.Tx,
	publicationID string,
	renditionIDs []string,
) error {
	unclear, err := unclearDestinations(ctx, tx, publicationID)
	if err != nil {
		return err
	}
	if slices.ContainsFunc(renditionIDs, func(id string) bool { return unclear[id] }) {
		return errPublicationAlreadyProcessing
	}
	return nil
}

// unclearDestinations names the destinations of a post that must not be sent
// again by themselves, because nobody can say whether the platform has what
// was sent to it last.
func unclearDestinations(ctx context.Context, db bun.IDB, publicationID string) (map[string]bool, error) {
	var attempts []models.ProviderWriteAttempt
	if err := db.NewSelect().Model(&attempts).
		Where("publication_id = ? AND rendition_id IS NOT NULL", publicationID).
		Where("(status IN (?) OR (status = ? AND operation = ?))", bun.List([]string{
			providerwrite.StatusSending, providerwrite.StatusAmbiguous,
		}), providerwrite.StatusAccepted, "publish").
		Scan(ctx); err != nil {
		return nil, err
	}
	return unclearAttemptDestinations(ctx, db, attempts)
}

// unclearAttemptDestinations picks the destinations with an attempt that is
// in flight or uncertain. Provider acceptance is durable before the local
// published status, so an accepted attempt counts as well while its exact
// subject is not stored as published. Accepted earlier segments of a partially
// published thread are expected and do not count.
func unclearAttemptDestinations(ctx context.Context, db bun.IDB, attempts []models.ProviderWriteAttempt) (map[string]bool, error) {
	unclear := map[string]bool{}
	var accepted []models.ProviderWriteAttempt
	var renditionIDs []string
	for _, attempt := range attempts {
		if attempt.Status != providerwrite.StatusAccepted {
			unclear[attempt.RenditionID] = true
			continue
		}
		accepted = append(accepted, attempt)
		renditionIDs = append(renditionIDs, attempt.RenditionID)
	}
	if len(accepted) == 0 {
		return unclear, nil
	}
	renditionStatus := map[string]string{}
	segmentsByRendition := map[string][]models.RenditionSegment{}
	if renditionIDs = uniqueNonEmpty(renditionIDs); len(renditionIDs) > 0 {
		var renditions []models.Rendition
		if err := db.NewSelect().Model(&renditions).Column("id", "status").
			Where("id IN (?)", bun.List(renditionIDs)).
			Scan(ctx); err != nil {
			return nil, err
		}
		for _, rendition := range renditions {
			renditionStatus[rendition.ID] = rendition.Status
		}
		var segments []models.RenditionSegment
		if err := db.NewSelect().Model(&segments).Column("id", "rendition_id", "status").
			Where("rendition_id IN (?)", bun.List(renditionIDs)).
			Scan(ctx); err != nil {
			return nil, err
		}
		for _, segment := range segments {
			segmentsByRendition[segment.RenditionID] = append(segmentsByRendition[segment.RenditionID], segment)
		}
	}
	for _, attempt := range accepted {
		if !acceptedPublicationAttemptSubjectPublished(attempt, renditionStatus, segmentsByRendition) {
			unclear[attempt.RenditionID] = true
		}
	}
	return unclear, nil
}

func acceptedPublicationAttemptSubjectPublished(
	attempt models.ProviderWriteAttempt,
	renditionStatus map[string]string,
	segmentsByRendition map[string][]models.RenditionSegment,
) bool {
	status, renditionExists := renditionStatus[attempt.RenditionID]
	authorizationID := strings.TrimSpace(attempt.AuthorizationID)
	if authorizationID == "" {
		// Pre-receipt attempts do not encode a target we can safely distinguish.
		// Only a fully persisted rendition proves that replay is unnecessary.
		return renditionExists && status == models.RenditionStatusPublished
	}
	if attempt.OperationID == strings.Join([]string{
		"authorization", authorizationID, attempt.RenditionID, "publish",
	}, ":") {
		return renditionExists && status == models.RenditionStatusPublished
	}
	for _, segment := range segmentsByRendition[attempt.RenditionID] {
		if attempt.OperationID != strings.Join([]string{
			"authorization", authorizationID, segment.ID, "publish",
		}, ":") {
			continue
		}
		return segment.Status == models.RenditionStatusPublished
	}
	// A canonical accepted publish with an unknown subject cannot safely mint a
	// new authorization identity.
	return false
}

// rejectProtectedPrimaryPublicationJobTx keeps edits and reschedules away from
// a pending primary job that holds any in-flight, uncertain, or accepted
// provider write attempt. What a failed job left behind does not stop them:
// destinations something was sent to keep their rows, and the unclear ones are
// not planned again.
func (h *PublicationHandler) rejectProtectedPrimaryPublicationJobTx(ctx context.Context, tx bun.Tx, publicationID string) error {
	attempts, err := h.loadProtectedPrimaryPublicationAttemptsTx(ctx, tx, publicationID, jobStatusPending)
	if err != nil {
		return err
	}
	if len(attempts) > 0 {
		return errPublicationAlreadyProcessing
	}
	return nil
}

// rejectUnpublishedProtectedPrimaryPublicationJobTx blocks deletion only while
// a pending or failed primary job has an in-flight/uncertain attempt or an
// accepted write whose exact rendition or segment is not yet persisted as
// published. Partially published failed posts remain deletable.
func (h *PublicationHandler) rejectUnpublishedProtectedPrimaryPublicationJobTx(ctx context.Context, tx bun.Tx, publicationID string) error {
	attempts, err := h.loadProtectedPrimaryPublicationAttemptsTx(ctx, tx, publicationID, jobStatusPending, "failed")
	if err != nil {
		return err
	}
	return rejectUnpublishedProtectedAttemptsTx(ctx, tx, attempts)
}

func (h *PublicationHandler) loadProtectedPrimaryPublicationAttemptsTx(ctx context.Context, tx bun.Tx, publicationID string, jobStatuses ...string) ([]models.ProviderWriteAttempt, error) {
	var attempts []models.ProviderWriteAttempt
	if err := tx.NewSelect().TableExpr("jobs AS protected_job").
		ColumnExpr("protected_attempt.*").
		Join("JOIN provider_write_attempts AS protected_attempt ON protected_attempt.job_id = protected_job.id").
		Where(aliasedPrimaryPublishPublicationJobWhere("protected_job"), jobTypePublishPublication, publicationID).
		Where("protected_job.status IN (?)", bun.List(jobStatuses)).
		Where("protected_attempt.status IN (?)", bun.List([]string{
			providerwrite.StatusSending,
			providerwrite.StatusAmbiguous,
			providerwrite.StatusAccepted,
		})).
		OrderExpr("protected_attempt.id ASC").
		Scan(ctx, &attempts); err != nil {
		return nil, err
	}
	return attempts, nil
}

// rejectUnpublishedProtectedAttemptsTx rejects any in-flight or uncertain
// attempt, and any accepted attempt whose exact subject is not yet persisted
// as published.
func rejectUnpublishedProtectedAttemptsTx(ctx context.Context, tx bun.Tx, attempts []models.ProviderWriteAttempt) error {
	unclear, err := unclearAttemptDestinations(ctx, tx, attempts)
	if err != nil {
		return err
	}
	if len(unclear) > 0 {
		return errPublicationAlreadyProcessing
	}
	return nil
}

func (h *PublicationHandler) clearPublicationScheduleTx(ctx context.Context, tx bun.Tx, publicationID string, updatedAt time.Time) error {
	if err := lockPublicationMutationTx(ctx, tx, publicationID); err != nil {
		return err
	}
	if err := h.lockActivePrimaryPublicationJobsTx(ctx, tx, publicationID); err != nil {
		return err
	}
	if err := h.rejectProcessingPrimaryPublicationJobTx(ctx, tx, publicationID); err != nil {
		return err
	}
	if err := h.rejectProtectedPrimaryPublicationJobTx(ctx, tx, publicationID); err != nil {
		return err
	}
	if err := h.deletePendingPrimaryPublicationJobsTx(ctx, tx, publicationID); err != nil {
		return err
	}
	if _, err := tx.NewUpdate().
		Model((*models.Rendition)(nil)).
		Set("status = ?", models.RenditionStatusDraft).
		Set("schedule_override = NULL").
		Set("updated_at = ?", updatedAt).
		Where("publication_id = ?", publicationID).
		Where("status = ?", models.RenditionStatusScheduled).
		Exec(ctx); err != nil {
		return err
	}
	return nil
}

func (h *PublicationHandler) markPublicationQueuedTx(
	ctx context.Context,
	tx bun.Tx,
	publication *models.Publication,
	runAt time.Time,
	updatedAt time.Time,
) error {
	publicationID := publication.ID
	publication.ActualRunAt = runAt
	if _, err := tx.NewUpdate().Model((*models.Publication)(nil)).
		Set("status = ?", models.PublicationStatusScheduled).
		Set("actual_run_at = ?", runAt).
		Set("held_at = NULL").
		Set("random_delay_minutes = ?", publication.RandomDelayMinutes).
		Set("updated_at = ?", updatedAt).
		Where("id = ?", publicationID).
		Exec(ctx); err != nil {
		return err
	}
	if _, err := tx.NewUpdate().Model((*models.Rendition)(nil)).
		Set("status = ?", models.RenditionStatusScheduled).
		Set("updated_at = ?", updatedAt).
		Where("publication_id = ?", publicationID).
		Where("status NOT IN (?)", bun.List([]string{models.RenditionStatusPublished, models.RenditionStatusPublishing, models.RenditionStatusFailed})).
		Exec(ctx); err != nil {
		return err
	}
	return nil
}

// planFailedDestinationsTx puts the failed destinations of a post in line when
// the post gets a new time. Like a retry of all of them, it leaves the unclear
// ones for their author to look into.
func planFailedDestinationsTx(ctx context.Context, tx bun.Tx, publicationID string, now time.Time) error {
	unclear, err := unclearDestinations(ctx, tx, publicationID)
	if err != nil {
		return err
	}
	var failed []string
	if err := tx.NewSelect().Model((*models.Rendition)(nil)).Column("id").
		Where("publication_id = ? AND status = ?", publicationID, models.RenditionStatusFailed).
		Scan(ctx, &failed); err != nil {
		return err
	}
	_, err = sendDestinationsAgainTx(ctx, tx, slices.DeleteFunc(failed, func(id string) bool { return unclear[id] }), now)
	return err
}

// sendDestinationsAgainTx puts failed destinations back in line, for a retry
// as for a new time. The parts that are out stay marked in their rows, so only
// the rest is sent, below the last one that is out.
func sendDestinationsAgainTx(ctx context.Context, tx bun.Tx, renditionIDs []string, now time.Time) (int64, error) {
	if len(renditionIDs) == 0 {
		return 0, nil
	}
	result, err := tx.NewUpdate().Model((*models.Rendition)(nil)).
		Set("status = ?", models.RenditionStatusScheduled).
		Set("error_retry_at = NULL").
		// A time of its own that passed would keep the post from a new one.
		Set("schedule_override = CASE WHEN schedule_override > ? THEN schedule_override END", now).
		Set("updated_at = ?", now).
		Where("id IN (?) AND status = ?", bun.List(renditionIDs), models.RenditionStatusFailed).
		Exec(ctx)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}
