package notifications

import (
	"context"
	_ "embed"
	"encoding/json"
	"strings"
	"sync"

	"github.com/openpost/backend/internal/productbrand"
	"github.com/openpost/backend/internal/userlanguage"
	"github.com/uptrace/bun"
)

// PostCC: the letter to somebody whose account an operator turned off, in
// every language the app is offered in (userlanguage). It is a letter alone:
// they cannot sign in to read a notice. A test holds that no language misses a
// text.
//
//go:embed account_letter.json
var accountLetterFile []byte

var loadAccountLetter = sync.OnceValue(func() map[string]map[string]string {
	languages := map[string]map[string]string{}
	if err := json.Unmarshal(accountLetterFile, &languages); err != nil {
		return map[string]map[string]string{}
	}
	return languages
})

// AccountDisabledFacts is what the letter says beside that the account is off.
type AccountDisabledFacts struct {
	// Reason is the models.User DisabledReason.
	Reason string
	// Held says that nothing goes out from an organization of theirs.
	Held bool
	// PlanStopped says that a plan of theirs is not charged for any more.
	PlanStopped bool
	// A phone store keeps charging until its customer cancels there.
	BoughtInAppStore, BoughtInGooglePlay bool
}

func (facts AccountDisabledFacts) letter(language string) (title, body string) {
	words, found := loadAccountLetter()[language]
	if !found {
		words = loadAccountLetter()["en"]
	}
	paragraphs := []string{words["off"], words["reason."+facts.Reason]}
	for _, part := range []struct {
		said bool
		key  string
	}{
		{facts.Held, "held"}, {facts.PlanStopped, "plan_stopped"},
		{facts.BoughtInAppStore, "app_store"}, {facts.BoughtInGooglePlay, "google_play"},
	} {
		if part.said {
			paragraphs = append(paragraphs, words[part.key])
		}
	}
	paragraphs = append(paragraphs, strings.ReplaceAll(words["data"], "{email}", productbrand.SupportEmail), words["contact"])
	return words["title"], strings.Join(paragraphs, "\n\n")
}

// TellAccountDisabled queues the letter in the caller's transaction.
func (s *Service) TellAccountDisabled(ctx context.Context, tx bun.Tx, userID string, facts AccountDisabledFacts) error {
	if s.email == nil {
		return nil
	}
	title, body := facts.letter(userlanguage.Of(ctx, tx, userID))
	return s.enqueueEmailWithDB(ctx, tx, createInput{UserID: userID, Type: TypeAccessChanged, Title: title, Body: body})
}
