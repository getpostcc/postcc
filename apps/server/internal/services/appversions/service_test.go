package appversions

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/openpost/backend/internal/appclient"
	"github.com/openpost/backend/internal/config"
	"github.com/openpost/backend/internal/models"
	servicecrypto "github.com/openpost/backend/internal/services/crypto"
	"github.com/openpost/backend/internal/services/instancesettings"
	"github.com/openpost/backend/internal/testdb"
	"github.com/stretchr/testify/require"
)

func TestANewMinimumWorksWithoutARestart(t *testing.T) {
	t.Parallel()
	db := testdb.New(t)
	_, err := db.NewInsert().Model(&models.User{ID: "admin-1", Email: "admin@example.com", PasswordHash: "hash"}).Exec(t.Context())
	require.NoError(t, err)
	deployed := config.Load()
	deployed.AppIOSMinVersion = "1.0.0"
	settings := instancesettings.NewService(db, servicecrypto.NewTokenEncryptor("settings-test-key"), deployed)
	now := time.Now()
	versions := NewService(settings)
	versions.now = func() time.Time { return now }
	app := appclient.Client{Platform: appclient.IOS, Version: "1.1.0"}
	require.Equal(t, Versions{Minimum: "1.0.0", Latest: "1.0.0"}, versions.For(t.Context(), appclient.IOS))
	require.False(t, versions.Outdated(t.Context(), app))

	save := func(value string) (bool, error) {
		return settings.Save(t.Context(), "admin-1", []instancesettings.Update{{Key: config.AppIOSMinVersion, Value: &value}})
	}
	_, err = save("latest")
	require.ErrorContains(t, err, "version number")
	restart, err := save("1.2.0")
	require.NoError(t, err)
	require.False(t, restart, "the page must not ask for a restart")
	now = now.Add(time.Minute)
	require.True(t, versions.Outdated(t.Context(), app))
	require.False(t, versions.Outdated(t.Context(), appclient.Client{Platform: appclient.Android, Version: "0.1"}))
}

type failingSource struct {
	values map[string]string
	reads  int
}

func (s *failingSource) LiveValues(context.Context) (map[string]string, error) {
	s.reads++
	if s.values == nil {
		return nil, errors.New("the database is away")
	}
	return s.values, nil
}

func TestTheLastNumbersStayWhenTheDatabaseIsAway(t *testing.T) {
	t.Parallel()
	source := &failingSource{values: map[string]string{config.AppIOSMinVersion: "2.0.0"}}
	now := time.Now()
	versions := NewService(source)
	versions.now = func() time.Time { return now }
	old := appclient.Client{Platform: appclient.IOS, Version: "1.0.0"}
	for range 5 {
		require.True(t, versions.Outdated(t.Context(), old))
	}
	require.Equal(t, 1, source.reads)

	source.values = nil
	now = now.Add(time.Minute)
	for range 5 {
		require.True(t, versions.Outdated(t.Context(), old))
	}
	require.Equal(t, 2, source.reads, "a database that is away is not asked on every request")
}
