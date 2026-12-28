package diagnostics

import (
	"slices"
	"time"
)

// Whoever has an account can send made-up reports, and each new one is a
// message to our channel. When too many different ones come at once, reports
// from that side are not taken for a while, and one message says so. The side
// of people and the side of the server are counted apart, so that made-up
// reports never hide the server's own.
const (
	floodLimit  = 30
	floodWindow = 10 * time.Minute
	floodPause  = time.Hour
)

// queued is a report that waits to be delivered.
type queued struct {
	Report
	// tries is how often its delivery has failed.
	tries int
}

type floodGuard struct {
	started time.Time
	count   int
	until   time.Time
}

func fromPeople(surface string) bool { return surface == SurfaceBrowser }

func (r *Reporter) guardLocked(surface string) *floodGuard {
	if fromPeople(surface) {
		return &r.peopleFlood
	}
	return &r.serverFlood
}

// Paused reports whether reports of a surface are not taken for now.
func (r *Reporter) Paused(surface string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.pausedLocked(surface, r.now().UTC())
}

func (r *Reporter) pausedLocked(surface string, now time.Time) bool {
	return now.Before(r.guardLocked(surface).until)
}

// enqueueLocked queues one message, or the notice that a pause begins. What
// people made up and still waits goes; what the server saw first says what
// broke and stays.
func (r *Reporter) enqueueLocked(report Report, now time.Time) {
	guard := r.guardLocked(report.Surface)
	if now.Before(guard.until) {
		return
	}
	if now.Sub(guard.started) >= floodWindow {
		guard.started, guard.count = now, 0
	}
	guard.count++
	if guard.count > floodLimit {
		*guard = floodGuard{until: now.Add(floodPause)}
		if fromPeople(report.Surface) {
			r.queue = slices.DeleteFunc(r.queue, func(waiting queued) bool { return fromPeople(waiting.Surface) })
		}
		report = Report{
			InstallationID: report.InstallationID, Version: report.Version, Revision: report.Revision,
			Surface: report.Surface, Operation: "diagnostics", ErrorCode: CodeReportsPaused,
			FirstSeen: now, LastSeen: now,
		}
	}
	if len(r.queue) >= r.queueSize && (fromPeople(report.Surface) || !r.makeRoomLocked()) {
		return
	}
	r.queue = append(r.queue, queued{Report: report})
}

// makeRoomLocked takes the newest report of people out of a full queue, for one
// of the server's own.
func (r *Reporter) makeRoomLocked() bool {
	for index, waiting := range slices.Backward(r.queue) {
		if fromPeople(waiting.Surface) {
			r.queue = slices.Delete(r.queue, index, index+1)
			return true
		}
	}
	return false
}
