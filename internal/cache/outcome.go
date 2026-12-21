package cache

// Outcome is the result of refreshing one cached source.
type Outcome string

const (
	// Fresh means the last successful refresh is recent; nothing was fetched.
	Fresh Outcome = "fresh"
	// Unchanged means the content matched the published generation.
	Unchanged Outcome = "unchanged"
	// Published means a new generation is current.
	Published Outcome = "published"
	// Busy means another sync holds the source's lock.
	Busy   Outcome = "busy"
	Failed Outcome = "failed"
)
