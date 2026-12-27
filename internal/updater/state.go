package updater

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/lein3000zzz/the-ark/internal/updater/protocol"
)

const (
	stateFile = "status.json"

	maxLog = 16 * 1024
	// flushEvery is how often the log goes to the disk while something writes to it.
	flushEvery = time.Second
)

// State keeps the latest update in a directory, which the updater and the container that does
// the update share. So it outlives both.
type State struct{ path string }

// NewState returns the State in a directory.
func NewState(dir string) State { return State{path: filepath.Join(dir, stateFile)} }

// Load returns the latest update. Before the first, it is idle.
func (s State) Load() (protocol.Status, error) {
	raw, err := os.ReadFile(s.path)
	if errors.Is(err, fs.ErrNotExist) {
		return protocol.Status{State: protocol.StateIdle}, nil
	}

	if err != nil {
		return protocol.Status{}, fmt.Errorf("read the state: %w", err)
	}

	var status protocol.Status
	if json.Unmarshal(raw, &status) != nil || status.State == "" {
		// A damaged file must not keep updates from ever running again.
		return protocol.Status{State: protocol.StateIdle}, nil //nolint:nilerr // See above.
	}

	return status, nil
}

// Save replaces the latest update.
func (s State) Save(status protocol.Status) error {
	raw, err := json.Marshal(status)
	if err != nil {
		return fmt.Errorf("write the state: %w", err)
	}

	temporary, err := writeBeside(s.path, string(raw), nil)
	if err != nil {
		return err
	}

	if err := os.Rename(temporary, s.path); err != nil {
		return errors.Join(fmt.Errorf("write the state: %w", err), os.Remove(temporary))
	}

	return nil
}

// journal is the status of a running update, which it saves as it changes. It takes the output
// of what the update runs, and keeps the end of it.
type journal struct {
	state State

	mu      sync.Mutex
	status  protocol.Status
	log     []byte
	flushed time.Time
	failure error
}

func (j *journal) Write(p []byte) (int, error) {
	j.mu.Lock()
	defer j.mu.Unlock()

	j.log = append(j.log, p...)
	if over := len(j.log) - maxLog; over > 0 {
		j.log = append(j.log[:0], j.log[over:]...)
	}

	if time.Since(j.flushed) >= flushEvery {
		j.save()
	}

	return len(p), nil
}

// change changes the status and saves it.
func (j *journal) change(change func(*protocol.Status)) {
	j.mu.Lock()
	defer j.mu.Unlock()

	change(&j.status)
	j.save()
}

// save keeps the first failure. An update does not stop for it.
func (j *journal) save() {
	j.flushed = time.Now()
	j.status.LogTail = printable(j.log)

	if err := j.state.Save(j.status); err != nil && j.failure == nil {
		j.failure = err
	}
}

// printable leaves out half a character at the start, and what would move a cursor.
func printable(raw []byte) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return -1
		}

		return r
	}, strings.ToValidUTF8(string(raw), ""))
}
