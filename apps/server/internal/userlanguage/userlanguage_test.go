package userlanguage

import (
	"testing"
	"time"

	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/testdb"
	"github.com/stretchr/testify/require"
)

func TestFromRequestReadsTheChosenLanguageThenTheBrowsers(t *testing.T) {
	for _, test := range []struct {
		name, cookie, accept, want string
	}{
		{"the language the person chose wins", "theme=dark; PARAGLIDE_LOCALE=zh", "en-US,en;q=0.9", "zh"},
		{"the browser's first language the app has", "", "zh-CN,zh;q=0.9,en;q=0.8", "zh"},
		{"a language the app lacks is passed over", "", "nl-NL,pt-BR;q=0.8,en;q=0.5", "pt-BR"},
		{"a refused language is not a preference", "", "zh;q=0, en", "en"},
		{"a cookie the app would not accept is ignored", "PARAGLIDE_LOCALE=xx", "ja", "ja"},
		{"nothing said", "", "", ""},
	} {
		require.Equal(t, test.want, FromRequest(test.cookie, test.accept), test.name)
	}
}

func TestALanguageIsRememberedPerPerson(t *testing.T) {
	db := testdb.New(t)
	ctx := t.Context()
	now := time.Now().UTC()
	_, err := db.NewInsert().Model(&models.User{ID: "user-1", Email: "mira@example.com", CreatedAt: now}).Exec(ctx)
	require.NoError(t, err)

	require.Empty(t, Of(ctx, db, "user-1"))
	require.NoError(t, Remember(ctx, db, "user-1", "zh-CN", now))
	require.Equal(t, "zh", Of(ctx, db, "user-1"))
	require.Equal(t, "zh", OfEmail(ctx, db, "Mira@Example.com"))

	// A request that does not say a language leaves the one on record.
	require.NoError(t, Remember(ctx, db, "user-1", "", now))
	require.NoError(t, Remember(ctx, db, "user-1", "klingon", now))
	require.Equal(t, "zh", Of(ctx, db, "user-1"))

	require.NoError(t, Remember(ctx, db, "user-1", "en", now))
	require.Equal(t, "en", Of(ctx, db, "user-1"))
	require.Empty(t, OfEmail(ctx, db, "nobody@example.com"))
}
