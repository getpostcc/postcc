package diagnostics

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
)

// Sender limits keep diagnostic delivery independent of application health:
// bounded memory, short timeouts, backoff, and no reliance on the
// application database.
const (
	defaultQueueSize          = 256
	defaultSendsPerHour       = 120
	defaultSendTimeout        = 5 * time.Second
	defaultStartupSendTimeout = 2 * time.Second
	maxReportBodyBytes        = 64 << 10
	summaryTickInterval       = time.Minute
	// deliveryTries is one a minute: Discord takes few messages at once and may
	// be away for a while.
	deliveryTries  = 15
	stopSendBudget = 3 * time.Second
)

// Config is the complete diagnostics contract. Reporting is enabled by
// default and delivers to the operator's own Discord channel or to the receiver
// they name; without either nothing is sent. The
// OPENPOST_DIAGNOSTICS_ENABLED=false environment value is a hard
// kill-switch that wins over every other setting.
type Config struct {
	// Enabled is the operator's opt-in. The OPENPOST_DIAGNOSTICS_ENABLED=false
	// environment value is a hard kill-switch that wins over every other
	// setting.
	Enabled bool
	// EnvDisabled is true when the environment explicitly disables reporting
	// (OPENPOST_DIAGNOSTICS_ENABLED=false). It wins over Enabled.
	EnvDisabled bool
	// ReceiverURL is the endpoint of a diagnostics receiver. PostCC has none
	// built in, and it wins over DiscordWebhookURL.
	ReceiverURL string
	// DiscordWebhookURL takes the reports of this instance to its operator's
	// own Discord channel when there is no receiver (PostCC). It is a secret.
	DiscordWebhookURL string
	// InstallationIDFile persists the random installation ID without the
	// application database. Empty means the reporting decision is unknown
	// and nothing is sent.
	InstallationIDFile string
	Version            string
	Revision           string
	DBDriver           string
	StorageDriver      string
	// QueueSize bounds in-memory reports; SendsPerHour caps delivery.
	// Zero values select defaults.
	QueueSize    int
	SendsPerHour int
	HTTPClient   *http.Client
	Now          func() time.Time
}

// Status is the browser-safe surface: whether the browser may report
// through its own instance, plus the build it runs against. It carries no
// receiver URL, tokens, or installation identifiers. The type name is
// unique across the API so Huma schema registration cannot collide.
type Status struct {
	Enabled  bool   `json:"enabled"`
	Version  string `json:"version"`
	Revision string `json:"revision"`
}

// Reporter collects, deduplicates, and delivers diagnostic reports without
// blocking application work. The zero value is a disabled no-op reporter.
type Reporter struct {
	mu             sync.Mutex
	config         Config
	installationID string
	decided        bool
	dedupe         *Deduplicator
	queue          []queued
	queueSize      int
	// sendCount and peopleCount are the deliveries of this hour, all and those
	// that came from people.
	sendCount   int
	peopleCount int
	windowStart time.Time
	peopleFlood floodGuard
	serverFlood floodGuard
	stop        chan struct{}
	stopped     chan struct{}
	// sending ends stopSendBudget after Close, with whatever is still under way.
	sending     context.Context
	stopSending context.CancelFunc
	client      *http.Client
	now         func() time.Time
}

// NewReporter resolves the reporting decision from env-level configuration
// only, so it can be constructed before the application database exists.
// When the decision cannot be established (no installation ID persistence),
// the reporter is disabled and Report is a no-op.
func NewReporter(config Config) *Reporter {
	now := config.Now
	if now == nil {
		now = time.Now
	}
	client := config.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: defaultSendTimeout}
	}
	queueSize := config.QueueSize
	if queueSize <= 0 {
		queueSize = defaultQueueSize
	}
	sending, stopSending := context.WithCancel(context.Background())
	reporter := &Reporter{
		config:      config,
		dedupe:      NewDeduplicator(),
		queueSize:   queueSize,
		sending:     sending,
		stopSending: stopSending,
		windowStart: now().UTC().Truncate(time.Hour),
		stop:        make(chan struct{}),
		stopped:     make(chan struct{}),
		client:      client,
		now:         now,
	}
	reporter.reconfigureLocked()
	go reporter.run()
	return reporter
}

// DisabledReporter returns a reporter that never sends. Use it when the
// diagnostics subsystem itself cannot be constructed.
func DisabledReporter() *Reporter {
	reporter := &Reporter{
		dedupe:      NewDeduplicator(),
		stop:        make(chan struct{}),
		stopped:     make(chan struct{}),
		sending:     context.Background(),
		stopSending: func() {},
		now:         time.Now,
		client:      &http.Client{Timeout: defaultSendTimeout},
	}
	close(reporter.stopped)
	return reporter
}

func (r *Reporter) reconfigureLocked() {
	if r.config.EnvDisabled {
		r.decided = false
		r.installationID = ""
		r.clearLocked()
		return
	}
	if !r.config.Enabled || (strings.TrimSpace(r.config.ReceiverURL) == "" && !r.config.direct()) {
		r.decided = false
		r.installationID = ""
		r.clearLocked()
		return
	}
	id, err := LoadOrCreateInstallationID(r.config.InstallationIDFile)
	if err != nil && r.config.direct() {
		// The operator's own channel needs no lasting name for this instance.
		id, err = NewInstallationID()
	}
	if err != nil {
		// The decision cannot be established without a persisted
		// installation ID (for example, before storage is available).
		// Do not send.
		r.decided = false
		r.installationID = ""
		r.clearLocked()
		return
	}
	r.decided = true
	r.installationID = id
}

// Enabled reports whether collection currently results in delivery.
func (r *Reporter) Enabled() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.decided
}

// PublicConfig exposes the browser-safe reporting switch.
func (r *Reporter) PublicConfig() Status {
	r.mu.Lock()
	defer r.mu.Unlock()
	return Status{
		Enabled:  r.decided,
		Version:  r.config.Version,
		Revision: r.config.Revision,
	}
}

// SetEnabled flips the runtime switch (for a future instance-settings UI).
// The environment kill-switch always wins. Disabling clears pending reports.
func (r *Reporter) SetEnabled(enabled bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.config.EnvDisabled {
		enabled = false
	}
	r.config.Enabled = enabled
	r.reconfigureLocked()
}

// Report collects one failure. It sanitizes, validates, deduplicates, and
// enqueues without blocking; a full queue drops the incoming report. It is
// safe to call when disabled.
func (r *Reporter) Report(report Report) {
	now := r.now().UTC()
	r.mu.Lock()
	if !r.decided || r.pausedLocked(report.Surface, now) {
		r.mu.Unlock()
		return
	}
	report.InstallationID = r.installationID
	report.Version = r.config.Version
	report.Revision = r.config.Revision
	if report.DBDriver == "" {
		report.DBDriver = r.config.DBDriver
	}
	if report.StorageDriver == "" {
		report.StorageDriver = r.config.StorageDriver
	}
	if report.FirstSeen.IsZero() {
		report.FirstSeen = now
	}
	if report.LastSeen.IsZero() || report.LastSeen.Before(report.FirstSeen) {
		report.LastSeen = now
	}
	SanitizeReport(&report)
	if err := ValidateReport(report); err != nil {
		r.mu.Unlock()
		log.Printf("diagnostics report rejected: %v", err)
		return
	}
	decision, deliverable := r.dedupe.Observe(report)
	if decision == DedupeAggregate {
		r.mu.Unlock()
		return
	}
	r.enqueueLocked(deliverable, now)
	r.mu.Unlock()
}

// ReportStartupFailureSync is the early reporting boundary for failures that
// happen before the application database exists (database initialization,
// migrations). It performs one best-effort synchronous POST with a short
// timeout and never panics, logs credentials, or blocks shutdown for long.
// SIGKILL and abrupt shutdowns cannot be caught, so delivery is best-effort.
func (r *Reporter) ReportStartupFailureSync(operation, errorCode string) {
	r.mu.Lock()
	decided := r.decided
	installationID := r.installationID
	config := r.config
	r.mu.Unlock()
	if !decided {
		return
	}
	report := Report{
		InstallationID: installationID,
		Version:        config.Version,
		Revision:       config.Revision,
		Surface:        SurfaceBackend,
		Operation:      operation,
		ErrorCode:      errorCode,
		DBDriver:       config.DBDriver,
		StorageDriver:  config.StorageDriver,
		FirstSeen:      r.now().UTC(),
		LastSeen:       r.now().UTC(),
	}
	SanitizeReport(&report)
	if err := ValidateReport(report); err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), defaultStartupSendTimeout)
	defer cancel()
	_ = config.deliver(ctx, r.client, report)
}

// Flush delivers pending reports synchronously with the normal per-report
// timeouts, stopping at the hourly cap or a ten-second budget. It exists so
// tests can assert delivery deterministically.
func (r *Reporter) Flush() {
	r.sendPending(r.now().Add(10 * time.Second))
}

// Close stops the background sender. It delivers what still waits, because it
// is about this process and nobody else tells it, and takes stopSendBudget at
// most.
func (r *Reporter) Close() error {
	r.mu.Lock()
	select {
	case <-r.stop:
		r.mu.Unlock()
		return nil
	default:
		close(r.stop)
	}
	r.mu.Unlock()
	budget := time.AfterFunc(stopSendBudget, r.stopSending)
	<-r.stopped
	budget.Stop()
	r.stopSending()
	return nil
}

func (r *Reporter) clearLocked() {
	r.queue = nil
	if r.dedupe != nil {
		r.dedupe.Reset()
	}
}

func (r *Reporter) run() {
	defer close(r.stopped)
	ticker := time.NewTicker(summaryTickInterval)
	defer ticker.Stop()
	for {
		select {
		case <-r.stop:
			r.sendPending(r.now().Add(stopSendBudget))
			return
		case <-ticker.C:
			r.enqueueSummaries()
			r.sendPending(time.Time{})
		}
	}
}

func (r *Reporter) enqueueSummaries() {
	r.mu.Lock()
	if !r.decided {
		r.mu.Unlock()
		return
	}
	summaries := r.dedupe.PendingSummaries()
	for _, summary := range summaries {
		summary.InstallationID = r.installationID
		summary.Version = r.config.Version
		summary.Revision = r.config.Revision
		if err := ValidateReport(summary); err != nil {
			continue
		}
		r.enqueueLocked(summary, r.now().UTC())
	}
	r.mu.Unlock()
}

// sendPending delivers what waits until the hour is used up or a delivery
// fails; the report then goes back and the next minute tries again.
func (r *Reporter) sendPending(deadline time.Time) {
	for {
		next, config, ok := r.dequeueForSend(deadline)
		if !ok {
			return
		}
		ctx, cancel := context.WithTimeout(r.sending, defaultSendTimeout)
		err := config.deliver(ctx, r.client, next.Report)
		cancel()
		if err != nil {
			log.Printf("diagnostics delivery failed: %v", err)
			r.putBack(next)
			return
		}
	}
}

func (r *Reporter) dequeueForSend(deadline time.Time) (queued, Config, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.decided || len(r.queue) == 0 {
		return queued{}, Config{}, false
	}
	now := r.now().UTC()
	if now.Sub(r.windowStart) >= time.Hour {
		r.windowStart = now.Truncate(time.Hour)
		r.sendCount, r.peopleCount = 0, 0
	}
	limit := r.config.SendsPerHour
	if limit <= 0 {
		limit = defaultSendsPerHour
	}
	if r.sendCount >= limit || (!deadline.IsZero() && now.After(deadline)) {
		return queued{}, Config{}, false
	}
	// The server's own errors go first, and those of people take half of the
	// hour at most, so that made-up ones never hold the server's up.
	index := slices.IndexFunc(r.queue, func(waiting queued) bool { return !fromPeople(waiting.Surface) })
	if index < 0 {
		if r.peopleCount >= max(limit/2, 1) {
			return queued{}, Config{}, false
		}
		index = 0
		r.peopleCount++
	}
	next := r.queue[index]
	r.queue = slices.Delete(r.queue, index, index+1)
	r.sendCount++
	return next, r.config, true
}

// putBack returns a report that was not delivered to the head of the queue. It
// does not count against the hour, and is given up after deliveryTries.
func (r *Reporter) putBack(report queued) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sendCount = max(r.sendCount-1, 0)
	if fromPeople(report.Surface) {
		r.peopleCount = max(r.peopleCount-1, 0)
	}
	report.tries++
	if r.decided && report.tries < deliveryTries {
		r.queue = slices.Insert(r.queue, 0, report)
	}
}

// direct reports whether reports go straight to the operator's own Discord
// channel. No public receiver has to be open for that.
func (c Config) direct() bool {
	return strings.TrimSpace(c.ReceiverURL) == "" && strings.TrimSpace(c.DiscordWebhookURL) != ""
}

func (c Config) deliver(ctx context.Context, client *http.Client, report Report) error {
	if c.direct() {
		return postDiscordReport(ctx, client, strings.TrimSpace(c.DiscordWebhookURL), report)
	}
	return postReport(ctx, client, strings.TrimRight(c.ReceiverURL, "/"), report)
}

// postReport delivers one envelope to the OpenPost-owned diagnostics
// receiver. Only the diagnostic envelope crosses the boundary: never the
// browser's cookies, authorization headers, referrer, or client IP.
//
// Receiver contract (for the standalone ingestion service): accept
// POST {receiver}/v1/reports with a JSON diagnostics.Report body, validate
// every field against the same allowlist, enforce payload limits and global
// quotas, and forward accepted events to the dedicated PostHog diagnostics
// project. Treat all incoming reports as untrusted; the installation ID is
// a counting aid, not authentication.
func postReport(ctx context.Context, client *http.Client, receiver string, report Report) error {
	body, err := json.Marshal(report)
	if err != nil {
		return fmt.Errorf("encode diagnostics report: %w", err)
	}
	if len(body) > maxReportBodyBytes {
		return fmt.Errorf("diagnostics report exceeds %d bytes", maxReportBodyBytes)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, receiver, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("build diagnostics request: %w", err)
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := client.Do(request)
	if err != nil {
		return fmt.Errorf("deliver diagnostics report: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return fmt.Errorf("diagnostics receiver returned %d", response.StatusCode)
	}
	return nil
}

// DefaultInstallationIDFile returns the default state-file path for the
// installation ID, honoring OPENPOST_DIAGNOSTICS_STATE_FILE first.
func DefaultInstallationIDFile() string {
	if override := strings.TrimSpace(os.Getenv("OPENPOST_DIAGNOSTICS_STATE_FILE")); override != "" {
		return override
	}
	if dir, err := os.UserCacheDir(); err == nil && dir != "" {
		return dir + "/openpost/diagnostics-installation-id"
	}
	return "/var/lib/openpost/diagnostics-installation-id"
}
