// Package signupguard keeps one person from opening several accounts to
// collect the free trial more than once. It answers two questions about an
// address at sign-up: is it a throwaway inbox, and does the mailbox it
// delivers to already have an account.
//
// It applies where people sign themselves up on an instance that has a free
// trial. Accounts an operator creates are the operator's decision.
package signupguard

import (
	"context"
	_ "embed"
	"errors"
	"strings"
	"sync"

	"github.com/uptrace/bun"
)

// ErrTemporaryEmail reports an address at a throwaway inbox provider.
var ErrTemporaryEmail = errors.New("temporary email addresses cannot sign up")

// disposable_domains.txt is disposable_email_blocklist.conf from
// https://github.com/disposable-email-domains/disposable-email-domains
// (CC0 1.0), copied on 2026-12-18 at commit c08bf2d2. Replace the whole file
// to refresh it; one lower-case domain a line.
//
//go:embed disposable_domains.txt
var disposableList string

var disposableDomains = sync.OnceValue(func() map[string]struct{} {
	domains := make(map[string]struct{}, 12000)
	for line := range strings.Lines(disposableList) {
		if domain := strings.TrimSpace(line); domain != "" {
			domains[domain] = struct{}{}
		}
	}
	return domains
})

// IsTemporary reports whether the address belongs to a throwaway inbox
// provider, at the listed domain or any name under it.
func IsTemporary(email string) bool {
	at := strings.LastIndexByte(email, '@')
	if at < 0 {
		return false
	}
	domain := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(email[at+1:])), ".")
	domains := disposableDomains()
	for domain != "" {
		if _, listed := domains[domain]; listed {
			return true
		}
		_, parent, found := strings.Cut(domain, ".")
		if !found {
			return false
		}
		domain = parent
	}
	return false
}

// MailboxTaken reports whether an account already exists for the mailbox the
// address delivers to, however the address is spelled. It holds a lock on the
// mailbox until the transaction ends, so two sign-ups for one mailbox cannot
// both find it free.
func MailboxTaken(ctx context.Context, tx bun.Tx, email string) (bool, error) {
	if _, err := tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtextextended(email_identity(?), 0))", email); err != nil {
		return false, err
	}
	var taken bool
	err := tx.NewRaw("SELECT EXISTS (SELECT 1 FROM users WHERE email_identity(email) = email_identity(?))", email).Scan(ctx, &taken)
	return taken, err
}
