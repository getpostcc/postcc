package handlers

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/openpost/backend/internal/api/middleware"
	"github.com/openpost/backend/internal/services/providerreadiness"
)

// hostedPlatforms are the platforms PostCC's own service opens to customers, in
// the order the phone app shows them; its first page has room for four. The web
// app keeps the same set (hostedPlatforms in account-presentation.ts).
var hostedPlatforms = []string{
	"youtube", "tiktok", "instagram", "facebook", "x", "threads", "linkedin", "pinterest",
	"bluesky", "mastodon", "discord", "telegram",
	"dribbble", "kick", "tumblr", "twitch", "whop",
}

const (
	openPlatformsKeepFor = time.Minute
	openPlatformsTimeout = 3 * time.Second
)

// openPlatforms remembers what everybody can connect. The question goes to the
// database once per platform, and every visitor's first request asks it.
type openPlatforms struct {
	read func(ctx context.Context) ([]string, bool)

	mu      sync.Mutex
	list    []string
	askedAt time.Time
}

// OpenPlatforms returns a function that lists the platforms everybody can
// connect on PostCC's own service. It answers from memory, and nil while it has
// no answer yet.
func (h *OAuthHandler) OpenPlatforms() func(ctx context.Context) []string {
	return (&openPlatforms{read: h.readOpenPlatforms}).current
}

// current answers at once with the last list and renews an old one behind it.
// Only the first request waits.
func (o *openPlatforms) current(ctx context.Context) []string {
	o.mu.Lock()
	list, first := o.list, o.askedAt.IsZero()
	fresh := !first && time.Since(o.askedAt) < openPlatformsKeepFor
	if !fresh {
		o.askedAt = time.Now()
	}
	o.mu.Unlock()
	switch {
	case fresh:
		return list
	case first:
		return o.renew(ctx)
	}
	go o.renew(ctx)
	return list
}

// renew keeps the last list when the database is briefly away.
func (o *openPlatforms) renew(ctx context.Context) []string {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), openPlatformsTimeout)
	defer cancel()
	list, known := o.read(ctx)
	o.mu.Lock()
	defer o.mu.Unlock()
	if known {
		o.list = list
	}
	return o.list
}

// readOpenPlatforms reports false when it could not find out.
func (h *OAuthHandler) readOpenPlatforms(ctx context.Context) ([]string, bool) {
	// Asked for nobody in particular: a platform that is open to chosen people
	// only is not open, whoever's request comes first.
	ctx = context.WithValue(ctx, middleware.UserIDKey, "")
	open := map[string]bool{}
	for _, provider := range h.providerAvailability(ctx) {
		if !slices.Contains(hostedPlatforms, provider.Platform) {
			continue
		}
		if slices.Contains(provider.Readiness.Blockers, providerreadiness.Blocker{Code: providerreadiness.BlockerReadinessUnavailable}) {
			return nil, false
		}
		open[provider.Platform] = open[provider.Platform] || provider.Configured
	}
	list := []string{}
	for _, name := range hostedPlatforms {
		if open[name] {
			list = append(list, name)
		}
	}
	return list, true
}
