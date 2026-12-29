package deliveryfailure

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/openpost/backend/internal/platform"
	"github.com/stretchr/testify/require"
)

type credentialCause struct{ error }

func (c credentialCause) CredentialCause() error { return c.error }

// Not reaching a platform while a token is renewed says nothing about the token.
func TestOnlyARefusedCredentialAsksForAReconnection(t *testing.T) {
	t.Parallel()
	for _, kind := range []platform.TransportFailureKind{
		platform.TransportFailureConnection, platform.TransportFailureTimeout, platform.TransportFailureCanceled,
	} {
		failure := Classify(credentialCause{fmt.Errorf("failed to refresh token: %w", &platform.TransportError{Kind: kind})})
		require.Equal(t, KindNetwork, failure.Kind, kind)
		require.True(t, failure.Retryable, kind)
	}
	refused := Classify(credentialCause{fmt.Errorf("failed to refresh token: %w", &platform.HTTPError{StatusCode: http.StatusBadRequest})})
	require.Equal(t, ActionReconnect, refused.Action)
	require.False(t, refused.Retryable)
}
