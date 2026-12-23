package main

import (
	"testing"

	"github.com/openpost/backend/internal/config"
	"github.com/stretchr/testify/require"
)

func TestProviderCertificationWaiverIsCheckedAtStartUp(t *testing.T) {
	t.Setenv("OPENPOST_PROVIDER_CERTIFICATION_WAIVED", "")
	unset := config.Load()
	require.Empty(t, unset.ProviderCertificationWaived, "no provider is waived unless the operator names it")
	require.NoError(t, validateProviderCertificationWaiver(unset))

	t.Setenv("OPENPOST_PROVIDER_CERTIFICATION_WAIVED", "Telegram")
	waived := config.Load()
	require.Equal(t, []string{"telegram"}, waived.ProviderCertificationWaived)
	require.NoError(t, validateProviderCertificationWaiver(waived))

	t.Setenv("OPENPOST_PROVIDER_CERTIFICATION_WAIVED", "telegram, pinterest")
	err := validateProviderCertificationWaiver(config.Load())
	require.ErrorContains(t, err, "OPENPOST_PROVIDER_CERTIFICATION_WAIVED")
	require.ErrorContains(t, err, "pinterest")
}
