package signupguard

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/testdb"
	"github.com/stretchr/testify/require"
	"github.com/uptrace/bun"
)

func TestIsTemporaryMatchesListedProvidersAndTheirSubdomains(t *testing.T) {
	t.Parallel()
	for _, check := range []struct {
		address string
		want    bool
	}{
		{"someone@mailinator.com", true},
		{"Someone@MAILINATOR.com ", true},
		{"someone@inbox.yopmail.com", true},
		{"someone@gmail.com", false},
		{"someone@outlook.com", false},
		{"someone@studio.example", false},
		{"someone@mailinator.example", false},
		{"someone@mailinator.com.evil", false},
		{"no-at-sign", false},
	} {
		require.Equal(t, check.want, IsTemporary(check.address), check.address)
	}
}

// Each row is one mailbox written two ways, or two mailboxes that must stay
// apart. The rule itself lives in the database; this is its contract.
func TestMailboxTakenTreatsSpellingsOfOneMailboxAsOne(t *testing.T) {
	t.Parallel()
	db := testdb.New(t)
	ctx := t.Context()
	now := time.Now().UTC()
	for i, email := range []string{"sea.side@gmail.com", "studio@example.com", "a.b@example.com"} {
		_, err := db.NewInsert().Model(&models.User{
			ID: "user-" + string(rune('a'+i)), Email: email, Username: "user" + string(rune('a'+i)), PasswordHash: "x", CreatedAt: now,
		}).Exec(ctx)
		require.NoError(t, err)
	}

	cases := []struct {
		address string
		taken   bool
	}{
		{"sea.side@gmail.com", true},
		{"SeaSide@Gmail.com", true},
		{"seaside+promo@gmail.com", true},
		{"s.e.a.s.i.d.e@googlemail.com", true},
		{"seaside2@gmail.com", false},
		{"studio+news@example.com", true},
		{" Studio@Example.com ", true},
		{"studio@example.org", false},
		{"stu.dio@example.com", false},
		{"ab@example.com", false},
		{"a.b+x@example.com", true},
		{"+tag@example.com", false},
	}
	require.Len(t, cases, 12)
	for _, tc := range cases {
		var taken bool
		err := db.RunInTx(ctx, &sql.TxOptions{}, func(txCtx context.Context, tx bun.Tx) error {
			var err error
			taken, err = MailboxTaken(txCtx, tx, tc.address)
			return err
		})
		require.NoError(t, err, tc.address)
		require.Equal(t, tc.taken, taken, tc.address)
	}
}
