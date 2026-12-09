package queue

import "time"

// Per recipient domain, the queue keeps two things in memory (lost on
// restart, which is harmless):
//
//   - how many deliveries to the domain run at once, at most
//     domainParallel: a domain whose servers do not answer then holds at
//     most that many workers, and mail to every other domain keeps going;
//   - that its servers could not be reached: when every address the last
//     attempt tried failed to connect (refused, unreachable, timed out),
//     other due messages for the domain are moved to the end of that time
//     without connecting (outcome deferred). This is not counted as an
//     attempt, and the five days until giving up count as before, so a
//     message is never held back longer than that; the mark ends after
//     domainDownFor, and the next attempt connects again.
const (
	domainParallel = 2
	domainDownFor  = 5 * time.Minute
)

// errDial marks a failure to open the connection to a receiving server.
type errDial struct{ err error }

func (e *errDial) Error() string { return e.err.Error() }
func (e *errDial) Unwrap() error { return e.err }

// domainDown reports until when the servers of domain are taken to be
// unreachable.
func (q *Queue) domainDown(domain string) (time.Time, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	until, ok := q.down[domain]
	if !ok {
		return time.Time{}, false
	}
	if !q.now().Before(until) {
		delete(q.down, domain)
		return time.Time{}, false
	}
	return until, true
}

// setDomainDown marks the servers of domain as unreachable for
// domainDownFor, or clears the mark.
func (q *Queue) setDomainDown(domain string, down bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if down {
		q.down[domain] = q.now().Add(domainDownFor)
	} else {
		delete(q.down, domain)
	}
}
