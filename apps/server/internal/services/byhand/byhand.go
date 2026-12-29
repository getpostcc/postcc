// Package byhand keeps chosen platforms for the person who owns the accounts.
//
// Google does not let an app hand YouTube to an AI assistant, or send videos,
// posts and replies there without the person approving each one. A request that
// no person makes in PostCC itself, one from an assistant, an access key or a
// workflow, therefore neither sees nor touches the accounts of these
// platforms. The person does that work in PostCC, where nothing changes.
package byhand

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"

	"github.com/openpost/backend/internal/capabilities"
)

// ErrWithheld is the reason behind every refusal of this package.
var ErrWithheld = errors.New("this platform is only available to a person in PostCC")

type withoutPersonKey struct{}

// platforms are the platforms this instance keeps for people. The server names
// them at start-up; until then nothing is withheld.
var platforms atomic.Pointer[[]string]

// SetPlatforms names the platforms this instance keeps for people.
func SetPlatforms(names []string) {
	kept := make([]string, 0, len(names))
	for _, name := range names {
		if name = normalize(name); name != "" && !slices.Contains(kept, name) {
			kept = append(kept, name)
		}
	}
	platforms.Store(&kept)
}

// PlatformNames returns the platforms kept for people as a reader knows them.
func PlatformNames() []string {
	kept := platforms.Load()
	if kept == nil {
		return nil
	}
	names := make([]string, 0, len(*kept))
	for _, name := range *kept {
		names = append(names, capabilities.ProviderDisplayName(name))
	}
	return names
}

// LeftToPeople reports whether this instance keeps a platform for people,
// whoever is asking.
func LeftToPeople(name string) bool {
	kept := platforms.Load()
	return kept != nil && slices.Contains(*kept, normalize(name))
}

// WithoutPerson marks work that no person does in PostCC itself.
func WithoutPerson(ctx context.Context) context.Context {
	return context.WithValue(ctx, withoutPersonKey{}, true)
}

// Withheld returns the platforms ctx may not reach, which is none when a
// person is at work.
func Withheld(ctx context.Context) []string {
	if marked, _ := ctx.Value(withoutPersonKey{}).(bool); !marked {
		return nil
	}
	if kept := platforms.Load(); kept != nil {
		return *kept
	}
	return nil
}

// Withholds reports whether ctx may not reach a platform.
func Withholds(ctx context.Context, name string) bool {
	return slices.Contains(Withheld(ctx), normalize(name))
}

// Require refuses a platform ctx may not reach.
func Require(ctx context.Context, name string) error {
	if !Withholds(ctx, name) {
		return nil
	}
	return Refusal(name)
}

// Refusal says what the person can do instead.
func Refusal(name string) error {
	label := capabilities.ProviderDisplayName(normalize(name))
	return &refusal{message: fmt.Sprintf(
		"%s is not available to AI assistants, access keys or workflows. Open PostCC and do this step for %s there yourself; the other platforms work as usual",
		label, label,
	)}
}

type refusal struct{ message string }

func (r *refusal) Error() string { return r.message }

func (r *refusal) Is(target error) bool { return target == ErrWithheld }

func normalize(name string) string {
	return strings.ToLower(strings.TrimSpace(name))
}
