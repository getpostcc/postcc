package disabledaccounts_test

import (
	"context"
	"testing"
	"time"

	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/disabledaccounts"
	"github.com/openpost/backend/internal/services/disabledaccounts/disabledtest"
	"github.com/openpost/backend/internal/testdb"
	"github.com/stretchr/testify/require"
	"github.com/uptrace/bun"
)

func TestWorkspaceStopsOnlyWhenEveryOwnerIsDisabled(t *testing.T) {
	t.Parallel()
	ctx, now := t.Context(), time.Now().UTC()
	db := testdb.New(t)
	for _, row := range []any{
		&[]models.User{{ID: "owner", Email: "owner@example.com"}, {ID: "member", Email: "member@example.com"}},
		&models.Organization{ID: "org", Name: "Acme", CreatedAt: now, UpdatedAt: now},
		&[]models.OrganizationMember{{OrganizationID: "org", UserID: "owner", Role: models.OrganizationRoleOwner}, {OrganizationID: "org", UserID: "member", Role: models.OrganizationRoleMember}},
		&models.Workspace{ID: "workspace", OrganizationID: "org", Name: "Acme"},
	} {
		_, err := db.NewInsert().Model(row).Exec(ctx)
		require.NoError(t, err)
	}
	stopped := func(disabled ...string) bool {
		_, err := db.NewUpdate().Model((*models.User)(nil)).Set("disabled_at = NULL, disabled_reason = NULL").Where("TRUE").Exec(ctx)
		require.NoError(t, err)
		for _, userID := range disabled {
			disabledtest.Set(t, db, userID, true)
		}
		off, err := disabledaccounts.Workspace(ctx, db, "workspace")
		require.NoError(t, err)
		return off
	}
	require.False(t, stopped())
	require.False(t, stopped("member"), "someone else's team keeps posting")
	require.True(t, stopped("owner"))

	_, err := db.NewUpdate().Model((*models.OrganizationMember)(nil)).Set("role = ?", models.OrganizationRoleOwner).Where("user_id = 'member'").Exec(ctx)
	require.NoError(t, err)
	require.False(t, stopped("owner"), "the other owner still runs it")
	require.True(t, stopped("owner", "member"))
}

// The terms let us act at once for four reasons only.
func TestAnAccountIsNotDisabledWithoutAReason(t *testing.T) {
	t.Parallel()
	db := testdb.New(t)
	_, err := db.NewInsert().Model(&models.User{ID: "person", Email: "person@example.com"}).Exec(t.Context())
	require.NoError(t, err)
	write := func(change string) error {
		_, err := db.ExecContext(t.Context(), "UPDATE users SET "+change)
		return err
	}
	require.ErrorContains(t, write("disabled_at = now()"), "users_disabled_for_a_reason")
	require.ErrorContains(t, write("disabled_at = now(), disabled_reason = 'other'"), "check constraint")
	for _, reason := range []string{"abuse", "security", "legal", "payment_fraud"} {
		require.NoError(t, write("disabled_at = now(), disabled_reason = '"+reason+"'"))
		require.ErrorContains(t, write("disabled_at = NULL"), "users_disabled_for_a_reason", "the reason goes with it")
		require.NoError(t, write("disabled_at = NULL, disabled_reason = NULL"))
	}
}

// The console's functions name every schema and search none.
func TestSessionsEndWhoeverWritesTheColumn(t *testing.T) {
	t.Parallel()
	db, now := testdb.New(t), time.Now().UTC()
	for _, row := range []any{
		&models.User{ID: "person", Email: "person@example.com"},
		&models.UserSession{ID: "session", UserID: "person", ExpiresAt: now.Add(time.Hour), CreatedAt: now, LastUsedAt: now},
	} {
		_, err := db.NewInsert().Model(row).Exec(t.Context())
		require.NoError(t, err)
	}
	require.NoError(t, db.RunInTx(t.Context(), nil, func(ctx context.Context, tx bun.Tx) error {
		_, err := tx.ExecContext(ctx, "SET LOCAL search_path = ''")
		require.NoError(t, err)
		_, err = tx.ExecContext(ctx, "UPDATE public.users SET disabled_at = now(), disabled_reason = 'security'")
		return err
	}))
	var session models.UserSession
	require.NoError(t, db.NewSelect().Model(&session).Where("id = 'session'").Scan(t.Context()))
	require.False(t, session.RevokedAt.IsZero())
}
