package signups

import (
	"strings"
	"testing"
	"time"

	"github.com/openpost/backend/internal/appclient"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/testdb"
	"github.com/stretchr/testify/require"
)

func TestSourceNamesWhatBroughtThePerson(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		origin         Origin
		source, medium string
	}{
		"directly":                    {Origin{}, "", ""},
		"a campaign link wins":        {Origin{Source: " TikTok ", Medium: "Paid", Referrer: "www.google.com"}, "tiktok", "paid"},
		"a search in any country":     {Origin{Referrer: "www.google.com.tw"}, "google", "organic"},
		"a search at Yahoo":           {Origin{Referrer: "tw.search.yahoo.com"}, "yahoo", "organic"},
		"another service of Google":   {Origin{Referrer: "news.google.com"}, "news.google.com", "referral"},
		"another service of Yahoo":    {Origin{Referrer: "finance.yahoo.com"}, "finance.yahoo.com", "referral"},
		"back from Google's sign-in":  {Origin{Referrer: "accounts.google.com"}, "", ""},
		"back from Apple's sign-in":   {Origin{Referrer: "appleid.apple.com"}, "", ""},
		"back from Yahoo's sign-in":   {Origin{Referrer: "login.yahoo.com"}, "", ""},
		"back from a campaign's link": {Origin{Source: "youtube", Referrer: "accounts.google.com"}, "youtube", ""},
		"a mail read at Google":       {Origin{Referrer: "mail.google.com"}, "gmail", "email"},
		"a mail read at Yahoo":        {Origin{Referrer: "mail.yahoo.com"}, "yahoo mail", "email"},
		"a site's other addresses":    {Origin{Referrer: "l.facebook.com"}, "facebook", "social"},
		"an assistant, not a search":  {Origin{Referrer: "gemini.google.com"}, "gemini", "ai"},
		"an unknown site":             {Origin{Referrer: "www.some-blog.example"}, "some-blog.example", "referral"},
		"a name that only looks like": {Origin{Referrer: "notgoogle.com"}, "notgoogle.com", "referral"},
		"an address is no host":       {Origin{Referrer: "https://user@evil.example/path"}, "", ""},
	} {
		source, medium := sourceOf(test.origin.clean())
		require.Equal(t, [2]string{test.source, test.medium}, [2]string{source, medium}, name)
	}
}

func TestRecordKeepsWhatFitsAndDropsTheRest(t *testing.T) {
	t.Parallel()
	db := testdb.New(t)
	ctx := t.Context()
	stored := func(id string, origin Origin) models.UserSignUp {
		t.Helper()
		_, err := db.NewInsert().Model(&models.User{ID: id, Email: id + "@example.com", Username: id}).Exec(ctx)
		require.NoError(t, err)
		require.NoError(t, Record(ctx, db, id, "apple", Decode(origin.Encode()), time.Now()))
		var row models.UserSignUp
		require.NoError(t, db.NewSelect().Model(&row).Where("user_id = ?", id).Scan(ctx))
		return row
	}

	phone := stored("phone", Origin{Surface: appclient.IOS, Country: "tw"})
	require.Equal(t, []string{"ios", "apple", "TW"}, []string{phone.Surface, phone.Method, phone.Country})
	require.Nil(t, phone.Source, "nobody asked where the person came from")

	direct := stored("direct", Origin{Reported: true, LandingPage: "/pricing?email=a@example.com", Country: "XX"})
	require.NotNil(t, direct.Source)
	require.Empty(t, *direct.Source)
	require.Equal(t, "/pricing", direct.LandingPage, "what stands behind the path is not kept")
	require.Empty(t, direct.Country)

	searched := stored("searched", Origin{Reported: true, Source: "newsletter", Referrer: "www.reddit.com", LandingPage: "/features/"})
	require.Equal(t, []string{"newsletter", "reddit.com"}, []string{*searched.Source, searched.Referrer}, "the site stays known behind a campaign link")

	odd := stored("odd", Origin{Reported: true, Surface: "fridge", Source: strings.Repeat("ä", 500), Campaign: "a\x00b\n", LandingPage: "javascript:alert(1)"})
	require.Equal(t, appclient.Web, odd.Surface)
	require.Equal(t, strings.Repeat("ä", maxTextLength), *odd.Source)
	require.Equal(t, "ab", odd.Campaign)
	require.Empty(t, odd.LandingPage)
	require.Equal(t, Origin{}, Decode("not json"))

	_, err := db.NewDelete().Model((*models.User)(nil)).Where("id = 'odd'").Exec(ctx)
	require.NoError(t, err)
	left, err := db.NewSelect().Model((*models.UserSignUp)(nil)).Where("user_id = 'odd'").Exists(ctx)
	require.NoError(t, err)
	require.False(t, left, "it goes with the account")
}
