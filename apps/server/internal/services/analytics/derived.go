package analytics

import "github.com/openpost/backend/internal/platform"

// reportedOnlyProviders is the one list of providers whose measurements may be
// shown as the provider reported them, and not turned into anything new.
// YouTube's API Services Developer Policies rule out new or derived metrics
// (III.E.4.h) and adding up channels of different owners (III.E.2.a), and its
// guide to them rules out combining YouTube numbers with another platform's.
//
// For such a provider PostCC calculates no engagement total, rate, change,
// daily increase, score, ranking or suggestion. Clients are told through
// reported_only and never keep a list of their own.
var reportedOnlyProviders = map[string]bool{"youtube": true}

// ReportedOnly reports whether a provider's measurements must stay as reported.
func ReportedOnly(provider string) bool { return reportedOnlyProviders[provider] }

// Tally adds up one metric over measurements of several accounts. Numbers of a
// reported-only provider never join another account's: they make the total
// only when they are all there is and belong to one account. Otherwise they
// are left out and counted in Excluded.
type Tally struct {
	shared   MetricSummary
	reported map[string]MetricSummary
}

// Add counts one measurement of an account.
func (t *Tally) Add(provider, accountID string, value int64) {
	if !ReportedOnly(provider) {
		t.shared.Value += value
		t.shared.Measured++
		return
	}
	if t.reported == nil {
		t.reported = map[string]MetricSummary{}
	}
	own := t.reported[accountID]
	own.Value += value
	own.Measured++
	t.reported[accountID] = own
}

// Summary is the total under the rule above.
func (t *Tally) Summary() MetricSummary {
	if t.shared.Measured == 0 && len(t.reported) == 1 {
		for _, own := range t.reported {
			own.ReportedOnly = true
			return own
		}
	}
	total := t.shared
	for _, own := range t.reported {
		total.Excluded += own.Measured
	}
	return total
}

// derivableContent keeps the content whose measurements may be compared.
func derivableContent(content []ContentOverview) []ContentOverview {
	kept := make([]ContentOverview, 0, len(content))
	for _, item := range content {
		if !ReportedOnly(item.Platform) {
			kept = append(kept, item)
		}
	}
	return kept
}

// contentEngagement is the engagement total of one published output, and
// whether there is one: a total PostCC adds up itself does not exist for a
// reported-only provider.
func contentEngagement(item ContentOverview) (int64, bool) {
	if ReportedOnly(item.Platform) {
		return 0, false
	}
	values := compatibleContentValues(item.Metrics, item.MetricMetadata)
	return platform.EngagementTotal(values), platform.HasEngagementMetric(values)
}
