package instancesettings

import (
	"testing"
	"time"

	"github.com/openpost/backend/internal/config"
	"github.com/openpost/backend/internal/models"
	servicecrypto "github.com/openpost/backend/internal/services/crypto"
	"github.com/openpost/backend/internal/testdb"
	"github.com/stretchr/testify/require"
)

func TestLegacyWorkflowDecisionModelAliasSurvivesUpgradeAndRetiresOnSave(t *testing.T) {
	db := testdb.New(t)
	now := time.Now().UTC()
	_, err := db.NewInsert().Model(&models.User{
		ID:           "admin-1",
		Email:        "admin@example.com",
		PasswordHash: "hash",
		CreatedAt:    now,
	}).Exec(t.Context())
	require.NoError(t, err)

	encryptor := servicecrypto.NewTokenEncryptor("settings-test-key")
	fallback := config.Load()
	svc := NewService(db, encryptor, fallback)

	// Simulate an upgraded database containing a legacy OPENPOST_WORKFLOW_DECISION_MODEL override.
	legacyEncrypted, err := svc.encrypt("typesafe/jev-1.14")
	require.NoError(t, err)
	_, err = db.NewInsert().Model(&models.InstanceSetting{
		Key:            "OPENPOST_WORKFLOW_DECISION_MODEL",
		ValueEncrypted: legacyEncrypted,
		UpdatedByID:    "admin-1",
		CreatedAt:      now,
		UpdatedAt:      now,
	}).Exec(t.Context())
	require.NoError(t, err)

	// ApplyStored populates both canonical and legacy fields.
	applied := *fallback
	require.NoError(t, svc.ApplyStored(t.Context(), &applied))
	require.Equal(t, "typesafe/jev-1.14", applied.EffectiveDecisionModel())
	require.Equal(t, "typesafe/jev-1.14", applied.WorkflowDecisionModel)

	// List surfaces the legacy override under the canonical OPENPOST_DECISION_MODEL setting.
	states, err := svc.List(t.Context())
	require.NoError(t, err)
	var decisionState *State
	for i := range states {
		if states[i].Definition.Key == "OPENPOST_DECISION_MODEL" {
			decisionState = &states[i]
			break
		}
	}
	require.NotNil(t, decisionState)
	require.Equal(t, "database", decisionState.Source)
	require.True(t, decisionState.DatabaseOverride)
	require.Equal(t, "typesafe/jev-1.14", decisionState.Value)

	// Saving OPENPOST_DECISION_MODEL retires the legacy row and takes precedence.
	nextModel := "typesafe/jev-1.15"
	pending, err := svc.Save(t.Context(), "admin-1", []Update{{Key: "OPENPOST_DECISION_MODEL", Value: &nextModel}})
	require.NoError(t, err)
	require.True(t, pending)

	legacyCount, err := db.NewSelect().Model((*models.InstanceSetting)(nil)).Where("key = ?", "OPENPOST_WORKFLOW_DECISION_MODEL").Count(t.Context())
	require.NoError(t, err)
	require.Zero(t, legacyCount)

	reapplied := *fallback
	require.NoError(t, svc.ApplyStored(t.Context(), &reapplied))
	require.Equal(t, "typesafe/jev-1.15", reapplied.EffectiveDecisionModel())
}

// The versions of the phone app are changed while the server runs (PostCC).
func TestLiveSettingsWorkWithoutARestart(t *testing.T) {
	db := testdb.New(t)
	_, err := db.NewInsert().Model(&models.User{ID: "admin-1", Email: "admin@example.com", PasswordHash: "hash", CreatedAt: time.Now().UTC()}).Exec(t.Context())
	require.NoError(t, err)
	t.Setenv(config.AppIOSMinVersion, "1.0.0")
	cfg := config.Load()
	svc := NewService(db, servicecrypto.NewTokenEncryptor("settings-test-key"), cfg)
	svc.CaptureRuntime(cfg)

	values, err := svc.LiveValues(t.Context())
	require.NoError(t, err)
	require.Equal(t, map[string]string{
		config.AppIOSMinVersion: "1.0.0", config.AppIOSLatestVersion: "", config.AppAndroidMinVersion: "", config.AppAndroidLatestVersion: "",
	}, values, "nothing but the live settings, from the environment until one is saved")

	raised := "1.2.0"
	pending, err := svc.Save(t.Context(), "admin-1", []Update{{Key: config.AppIOSMinVersion, Value: &raised}})
	require.NoError(t, err)
	require.False(t, pending, "no restart is asked for")
	values, err = svc.LiveValues(t.Context())
	require.NoError(t, err)
	require.Equal(t, "1.2.0", values[config.AppIOSMinVersion])

	for _, wrong := range []string{"newest", "1.2.0-beta", "v1"} {
		_, err = svc.Save(t.Context(), "admin-1", []Update{{Key: config.AppIOSMinVersion, Value: &wrong}})
		require.Error(t, err, wrong)
	}
}
