package identity

import (
	"testing"

	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/signups"
	"github.com/stretchr/testify/require"
)

// What the visitor brought waits while they are at the sign-in service. Only a
// new account records it; signing in again changes nothing.
func TestOIDCSignUpRemembersWhereThePersonCameFrom(t *testing.T) {
	t.Parallel()
	fake := newFakeOIDCIssuer(t)
	service, db := newIdentityTestService(t, fake)
	signIn := func(origin signups.Origin) *Completion {
		t.Helper()
		result, err := service.Begin(t.Context(), BeginInput{ProviderID: EnvironmentProviderID, Intent: models.OIDCIntentLogin, Origin: origin})
		require.NoError(t, err)
		fake.configureAuthorization(result.AuthorizationURL)
		completion, err := service.Complete(t.Context(), EnvironmentProviderID, stateOf(t, result), "authorization-code", result.BrowserBinding)
		require.NoError(t, err)
		return completion
	}

	first := signIn(signups.Origin{Reported: true, Referrer: "www.google.de", LandingPage: "/channels/youtube/", Country: "DE"})
	require.True(t, first.NewUser)
	again := signIn(signups.Origin{Reported: true, Source: "ad", LandingPage: "/pricing/"})
	require.False(t, again.NewUser)

	var rows []models.UserSignUp
	require.NoError(t, db.NewSelect().Model(&rows).Scan(t.Context()))
	require.Len(t, rows, 1)
	require.Equal(t, first.User.ID, rows[0].UserID)
	require.Equal(t, "google", *rows[0].Source)
	require.Equal(t, []string{"web", signups.MethodSSO, "organic", "google.de", "/channels/youtube/", "DE"},
		[]string{rows[0].Surface, rows[0].Method, rows[0].Medium, rows[0].Referrer, rows[0].LandingPage, rows[0].Country})
}
