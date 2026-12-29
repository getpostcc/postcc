package main

import (
	"context"
	"testing"
	"time"

	"github.com/openpost/backend/internal/api/middleware"
	"github.com/openpost/backend/internal/config"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/testdb"
	"github.com/stretchr/testify/require"
)

func TestLimitedProvidersAreCheckedAtStartUp(t *testing.T) {
	t.Setenv("OPENPOST_LIMITED_PROVIDERS", "TikTok, pinterest")
	t.Setenv("OPENPOST_LIMITED_PROVIDER_ACCOUNTS", "Reviewer@example.com other@example.com")
	cfg := config.Load()
	require.Equal(t, []string{"tiktok", "pinterest"}, cfg.LimitedProviders)
	require.Equal(t, []string{"reviewer@example.com", "other@example.com"}, cfg.LimitedProviderAccounts)
	require.NoError(t, validateLimitedProviders(cfg))

	t.Setenv("OPENPOST_LIMITED_PROVIDERS", "tiktok, pintrest")
	err := validateLimitedProviders(config.Load())
	require.ErrorContains(t, err, "OPENPOST_LIMITED_PROVIDERS")
	require.ErrorContains(t, err, "pintrest")
}

func TestOnlyNamedVerifiedMembersMayConnectLimitedProviders(t *testing.T) {
	t.Parallel()
	db := testdb.New(t)
	for _, user := range []models.User{
		{ID: "reviewer", Email: "Reviewer@example.com", EmailVerifiedAt: time.Now()},
		{ID: "unverified", Email: "owner@example.com"},
		{ID: "stranger", Email: "stranger@example.com", EmailVerifiedAt: time.Now()},
	} {
		_, err := db.NewInsert().Model(&user).Exec(t.Context())
		require.NoError(t, err)
	}
	may := mayConnectLimitedProviders(db, []string{"reviewer@example.com", "owner@example.com"})
	as := func(userID string) context.Context {
		return context.WithValue(t.Context(), middleware.UserIDKey, userID)
	}
	require.True(t, may(as("reviewer")))
	require.False(t, may(as("unverified")), "anyone can claim an address")
	require.False(t, may(as("stranger")))
	require.False(t, may(as("deleted")))
	require.False(t, may(t.Context()))
	require.False(t, mayConnectLimitedProviders(db, nil)(as("reviewer")))
}

func TestYouTubeIsLeftToPeopleUnlessTheServerSaysOtherwise(t *testing.T) {
	t.Setenv("OPENPOST_PERSON_ONLY_PROVIDERS", "")
	cfg := config.Load()
	require.Equal(t, []string{"youtube"}, cfg.PersonOnlyProviders)
	require.NoError(t, validatePersonOnlyProviders(cfg))

	t.Setenv("OPENPOST_PERSON_ONLY_PROVIDERS", "none")
	cfg = config.Load()
	require.Empty(t, cfg.PersonOnlyProviders)
	require.NoError(t, validatePersonOnlyProviders(cfg))

	t.Setenv("OPENPOST_PERSON_ONLY_PROVIDERS", "YouTube, tiktock")
	err := validatePersonOnlyProviders(config.Load())
	require.ErrorContains(t, err, "OPENPOST_PERSON_ONLY_PROVIDERS")
	require.ErrorContains(t, err, "tiktock")
}
