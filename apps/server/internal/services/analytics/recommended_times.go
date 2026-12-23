package analytics

import (
	"context"
	"sort"
	"time"

	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/platform"
)

const (
	// RecommendedTimeBasisOwn marks an hour at which the chosen accounts'
	// earlier posts did better than those accounts usually do.
	RecommendedTimeBasisOwn = "own"
	// RecommendedTimeBasisCommon marks a customary hour, offered when the
	// accounts' own results say nothing yet.
	RecommendedTimeBasisCommon = "common"

	recommendedTimeCount = 3
	// Results older than this say little about the audience an account has now.
	recommendedTimesWindow = 90 * 24 * time.Hour
	// A post's lifetime totals are still climbing in its first days. Comparing
	// it before they settle would make every recent hour look weak.
	recommendedTimesSettle = 72 * time.Hour
	// Below this an account has too few measured posts to compare with each
	// other.
	recommendedTimesMinimumPosts = 10
	// An hour needs at least this many posts of its own; one lucky post is
	// not a pattern.
	recommendedTimesMinimumPerHour = 2
	// A score is the mean standing of an hour's posts among their account's
	// posts, between 0 and 1, where 0.5 is the account's usual result. This
	// many imagined usual posts are added to every hour so that a thin hour
	// stays close to usual.
	recommendedTimesPrior = 2.0
	// An hour is recommended only when it is clearly above usual.
	recommendedTimesMinimumScore = 0.55
	// Recommended hours stay at least this far apart on the clock.
	recommendedTimesSpacingHours = 2
	// A time closer than this is no use to someone still filling in a post.
	recommendedTimesLead = 15 * time.Minute
)

// derivedScoringExcluded lists providers whose measurements may be shown but
// not turned into anything new. YouTube's API Services Developer Policies
// (III.E.4, "must not ... access or use API Data to create new or derived data
// or metrics") rule out scoring hours from YouTube view counts, so a YouTube
// channel is offered customary hours until YouTube grants that use.
var derivedScoringExcluded = map[string]bool{"youtube": true}

// RecommendedTime is one upcoming moment to schedule a post at.
type RecommendedTime struct {
	At    time.Time `json:"at" doc:"The next time this hour comes round, on the hour"`
	Basis string    `json:"basis" enum:"own,common" doc:"own: earlier posts of the chosen accounts did better than usual at this hour. common: a customary hour, offered when their own results say nothing yet."`
}

// RecommendedTimes are the times offered for one set of accounts.
type RecommendedTimes struct {
	TimeZone string            `json:"time_zone" doc:"IANA name of the Workspace time zone the hours were compared in"`
	Sample   int               `json:"sample" doc:"Measured posts of the chosen accounts that were compared. Zero when none could be."`
	Times    []RecommendedTime `json:"times" doc:"Upcoming times, soonest first"`
}

// RecommendedTimesOptions narrows the accounts and supplies the customary
// hours of the day (0-23, in the Workspace time zone) used as a fallback.
type RecommendedTimesOptions struct {
	AccountIDs  []string
	CommonHours []int
}

type timedResult struct {
	publishedAt time.Time
	value       int64
}

// RecommendedTimes suggests when to schedule the next post for the given
// accounts, or for every active account of the Workspace when none is named.
// It reads stored measurements only and never calls a provider.
func (s *Service) RecommendedTimes(ctx context.Context, workspaceID string, options RecommendedTimesOptions) (RecommendedTimes, error) {
	now := s.now()
	location, err := s.workspaceLocation(ctx, workspaceID)
	if err != nil {
		return RecommendedTimes{}, err
	}
	results, err := s.loadTimedResults(ctx, workspaceID, options.AccountIDs, now)
	if err != nil {
		return RecommendedTimes{}, err
	}
	hours, sample := recommendedOwnHours(results, location)
	times := make([]RecommendedTime, 0, recommendedTimeCount)
	chosen := make([]int, 0, recommendedTimeCount)
	for _, hour := range hours {
		chosen = append(chosen, hour)
		times = append(times, RecommendedTime{At: nextTimeAtHour(now, location, hour), Basis: RecommendedTimeBasisOwn})
	}
	for _, hour := range options.CommonHours {
		if len(times) == recommendedTimeCount {
			break
		}
		if hour < 0 || hour > 23 || !hourKeepsSpacing(hour, chosen) {
			continue
		}
		chosen = append(chosen, hour)
		times = append(times, RecommendedTime{At: nextTimeAtHour(now, location, hour), Basis: RecommendedTimeBasisCommon})
	}
	sort.SliceStable(times, func(i, j int) bool { return times[i].At.Before(times[j].At) })
	return RecommendedTimes{TimeZone: location.String(), Sample: sample, Times: times}, nil
}

// loadTimedResults returns, per account, when each settled post went out and
// how it did. An account is measured by one signal throughout, so its posts
// compare with each other: how often they were seen when most of its posts
// report that, otherwise how many people acted on them.
func (s *Service) loadTimedResults(ctx context.Context, workspaceID string, accountIDs []string, now time.Time) (map[string][]timedResult, error) {
	activeAccounts, accountByID, err := s.loadOverviewAccounts(ctx, workspaceID)
	if err != nil {
		return nil, err
	}
	eligible := scorableAccountIDs(activeAccounts, accountIDs)
	results := map[string][]timedResult{}
	if len(eligible) == 0 {
		return results, nil
	}
	content, err := s.loadManagedContent(ctx, workspaceID, now.Add(-recommendedTimesWindow), now.Add(-recommendedTimesSettle), eligible, accountByID, now)
	if err != nil {
		return nil, err
	}
	content, err = s.loadStoredInsightContent(ctx, workspaceID, content)
	if err != nil {
		return nil, err
	}
	seen := map[string][]timedResult{}
	acted := map[string][]timedResult{}
	for _, item := range content {
		if item.PublishedAt.IsZero() {
			continue
		}
		if visibility := projectedVisibility(item); visibility != nil {
			seen[item.AccountID] = append(seen[item.AccountID], timedResult{publishedAt: item.PublishedAt, value: visibility.Value})
		}
		if values := compatibleContentValues(item.Metrics, item.MetricMetadata); platform.HasEngagementMetric(values) {
			acted[item.AccountID] = append(acted[item.AccountID], timedResult{publishedAt: item.PublishedAt, value: platform.EngagementTotal(values)})
		}
	}
	for _, id := range eligible {
		measured := seen[id]
		if len(acted[id]) > len(measured) {
			measured = acted[id]
		}
		if len(measured) >= recommendedTimesMinimumPosts {
			results[id] = measured
		}
	}
	return results, nil
}

// scorableAccountIDs keeps the active accounts that were asked for (all of
// them when none was named) and whose results may be scored.
func scorableAccountIDs(activeAccounts []models.SocialAccount, accountIDs []string) []string {
	wanted := map[string]bool{}
	for _, id := range normalizedOverviewAccountIDs("", accountIDs) {
		wanted[id] = true
	}
	eligible := make([]string, 0, len(activeAccounts))
	for _, account := range activeAccounts {
		if len(wanted) > 0 && !wanted[account.ID] {
			continue
		}
		if derivedScoringExcluded[account.Platform] {
			continue
		}
		eligible = append(eligible, account.ID)
	}
	return eligible
}

// recommendedOwnHours picks the hours of the day at which the accounts' posts
// stood above their usual result, best first, and reports how many posts were
// compared. Each post is placed among its own account's posts (0 for the
// weakest, 1 for the strongest), so a large account does not drown a small one
// and one runaway post counts no more than "the best".
func recommendedOwnHours(results map[string][]timedResult, location *time.Location) ([]int, int) {
	var standing, weight [24]float64
	var posts [24]int
	sample := 0
	for _, measured := range results {
		if len(measured) < 2 {
			continue
		}
		sample += len(measured)
		for index, place := range standings(measured) {
			hour := measured[index].publishedAt.In(location).Hour()
			posts[hour]++
			standing[hour] += place
			weight[hour]++
			// Neighbouring hours share an audience; they count at half weight.
			for _, near := range []int{(hour + 23) % 24, (hour + 1) % 24} {
				standing[near] += place / 2
				weight[near] += 0.5
			}
		}
	}
	type candidate struct {
		hour  int
		score float64
	}
	candidates := make([]candidate, 0, 24)
	for hour := range 24 {
		if posts[hour] < recommendedTimesMinimumPerHour {
			continue
		}
		score := (standing[hour] + recommendedTimesPrior*0.5) / (weight[hour] + recommendedTimesPrior)
		if score >= recommendedTimesMinimumScore {
			candidates = append(candidates, candidate{hour: hour, score: score})
		}
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		if candidates[i].score != candidates[j].score {
			return candidates[i].score > candidates[j].score
		}
		return candidates[i].hour < candidates[j].hour
	})
	hours := make([]int, 0, recommendedTimeCount)
	for _, item := range candidates {
		if len(hours) == recommendedTimeCount {
			break
		}
		if hourKeepsSpacing(item.hour, hours) {
			hours = append(hours, item.hour)
		}
	}
	return hours, sample
}

// standings places each result among the others: 0 for the lowest value, 1 for
// the highest, equal values sharing the middle of their places.
func standings(measured []timedResult) []float64 {
	order := make([]int, len(measured))
	for index := range order {
		order[index] = index
	}
	sort.SliceStable(order, func(i, j int) bool { return measured[order[i]].value < measured[order[j]].value })
	places := make([]float64, len(measured))
	last := float64(len(measured) - 1)
	for start := 0; start < len(order); {
		end := start
		for end+1 < len(order) && measured[order[end+1]].value == measured[order[start]].value {
			end++
		}
		shared := float64(start+end) / 2 / last
		for position := start; position <= end; position++ {
			places[order[position]] = shared
		}
		start = end + 1
	}
	return places
}

func hourKeepsSpacing(hour int, chosen []int) bool {
	for _, other := range chosen {
		distance := (hour - other + 24) % 24
		if distance > 12 {
			distance = 24 - distance
		}
		if distance < recommendedTimesSpacingHours {
			return false
		}
	}
	return true
}

// nextTimeAtHour is the next time the clock in location shows hour:00 with
// enough room left to finish the post.
func nextTimeAtHour(now time.Time, location *time.Location, hour int) time.Time {
	local := now.In(location)
	next := time.Date(local.Year(), local.Month(), local.Day(), hour, 0, 0, 0, location)
	if next.Before(now.Add(recommendedTimesLead)) {
		next = time.Date(local.Year(), local.Month(), local.Day()+1, hour, 0, 0, 0, location)
	}
	return next.UTC()
}
