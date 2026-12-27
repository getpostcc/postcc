// Package appversions knows which versions of the phone app still work and
// which is the newest (PostCC). An administrator changes the numbers in
// Settings, and a running server picks them up within a minute.
package appversions

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/openpost/backend/internal/appclient"
	"github.com/openpost/backend/internal/config"
)

const (
	keepFor     = 30 * time.Second
	readTimeout = 3 * time.Second
)

// Source holds the numbers.
type Source interface {
	LiveValues(ctx context.Context) (map[string]string, error)
}

// Versions are the two numbers of one platform. An empty number is not set.
type Versions struct {
	Minimum string
	Latest  string
}

// Service answers from memory and reads the source again every half minute.
type Service struct {
	source Source
	now    func() time.Time

	mu     sync.Mutex
	values map[string]string
	readAt time.Time
}

// NewService reads the numbers from source. A nil source sets none.
func NewService(source Source) *Service {
	return &Service{source: source, now: time.Now}
}

// For returns the numbers of a platform. The newest version is never older than
// the oldest one that works.
func (s *Service) For(ctx context.Context, platform string) Versions {
	values := s.current(ctx)
	versions := Versions{Minimum: values[config.AppIOSMinVersion], Latest: values[config.AppIOSLatestVersion]}
	if platform == appclient.Android {
		versions = Versions{Minimum: values[config.AppAndroidMinVersion], Latest: values[config.AppAndroidLatestVersion]}
	}
	if versions.Latest == "" || appclient.Older(versions.Latest, versions.Minimum) {
		versions.Latest = versions.Minimum
	}
	return versions
}

// Outdated reports whether the app that sent a request has to be updated first.
// An app that does not say its version is let through.
func (s *Service) Outdated(ctx context.Context, app appclient.Client) bool {
	return appclient.Older(app.Version, s.For(ctx, app.Platform).Minimum)
}

// current keeps the last numbers it could read: a database that is briefly
// away must not lock every phone out, nor let an old app back in.
func (s *Service) current(ctx context.Context) map[string]string {
	if s == nil || s.source == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.readAt.IsZero() && s.now().Sub(s.readAt) < keepFor {
		return s.values
	}
	readCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), readTimeout)
	defer cancel()
	values, err := s.source.LiveValues(readCtx)
	s.readAt = s.now()
	if err != nil {
		slog.WarnContext(ctx, "failed to read the app versions", "error", err)
		return s.values
	}
	s.values = values
	return values
}
