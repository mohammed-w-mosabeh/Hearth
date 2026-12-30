package proto

import "time"

// CycleStart is the date the billing cycle holding now began: the last
// startDay, or the last day of a month too short to have it.
func CycleStart(now time.Time, startDay int64) time.Time {
	at := func(y int, m time.Month) time.Time {
		last := time.Date(y, m+1, 0, 0, 0, 0, 0, now.Location()).Day()
		return time.Date(y, m, min(int(startDay), last), 0, 0, 0, 0, now.Location())
	}
	if s := at(now.Year(), now.Month()); !s.After(now) {
		return s
	}
	prev := time.Date(now.Year(), now.Month(), 0, 0, 0, 0, 0, now.Location())
	return at(prev.Year(), prev.Month())
}
