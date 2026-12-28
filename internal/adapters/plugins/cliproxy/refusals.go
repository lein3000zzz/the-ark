package cliproxy

import (
	"crypto/sha256"
	"sync"
	"time"
)

// refusalPause is how long a key that was refused is not tried again by the regular polls. The
// proxy counts wrong keys until there was none for two hours, which it looks at once an hour. After
// five of them it refuses the right key as well.
const refusalPause = 4 * time.Hour

type refusalKey [sha256.Size]byte

// refusals are the keys that were refused lately. They are kept as hashes, in memory alone.
type refusals struct {
	mu    sync.Mutex
	until map[refusalKey]time.Time
}

func newRefusals() *refusals { return &refusals{until: map[refusalKey]time.Time{}} }

func keyOf(s *session) refusalKey { return sha256.Sum256([]byte(s.config.BaseURL + "\x00" + s.key)) }

func (r *refusals) add(s *session) {
	r.mu.Lock()
	defer r.mu.Unlock()

	for other, until := range r.until {
		if !s.now.Before(until) {
			delete(r.until, other)
		}
	}

	r.until[keyOf(s)] = s.now.Add(refusalPause)
}

func (r *refusals) drop(s *session) {
	r.mu.Lock()
	defer r.mu.Unlock()

	delete(r.until, keyOf(s))
}

// get says until when not to try, if there is such a time.
func (r *refusals) get(s *session) (time.Time, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	until, ok := r.until[keyOf(s)]

	return until, ok && s.now.Before(until)
}
