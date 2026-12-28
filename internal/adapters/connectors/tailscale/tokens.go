package tailscale

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/lein3000zzz/the-ark/internal/adapters/connectors/rest"
)

// renewBefore is how long before its end a token is replaced, so that none ends on the way. One
// that is short-lived is used for half of its time.
const (
	renewBefore = 5 * time.Minute
	maxLifetime = 24 * time.Hour
)

var (
	errNoToken   = errors.New("it answered without a token: check the address")
	errNoDevices = errors.New("it answered without a list of devices: check the address")
)

type tokenKey [sha256.Size]byte

// keyOf names what a token was given out for. Another secret for the same client is another key:
// whoever enters a wrong one must not get by with the token of the right one.
func keyOf(cfg config, given secret) tokenKey {
	return sha256.Sum256([]byte(strings.Join([]string{cfg.BaseURL, given.ClientID, given.ClientSecret}, "\x00")))
}

type token struct {
	value string
	until time.Time
}

// tokens are what OAuth clients were given, kept in memory until shortly before they expire.
type tokens struct {
	mu    sync.Mutex
	known map[tokenKey]token
}

func newTokens() *tokens { return &tokens{known: map[tokenKey]token{}} }

func (t *tokens) get(key tokenKey, now time.Time) (string, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()

	found, ok := t.known[key]

	return found.value, ok && now.Before(found.until)
}

// put keeps a token, and forgets those that are over: their clients may be gone.
func (t *tokens) put(key tokenKey, value string, lifetime time.Duration, now time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()

	for other, known := range t.known {
		if !now.Before(known.until) {
			delete(t.known, other)
		}
	}

	t.known[key] = token{value: value, until: now.Add(lifetime - min(renewBefore, lifetime/2))}
}

// drop forgets a token that was refused, unless another one has taken its place already.
func (t *tokens) drop(cfg config, given secret, value string) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if key := keyOf(cfg, given); t.known[key].value == value {
		delete(t.known, key)
	}
}

// bearer returns what to send with a request, and whether it is a token from before.
func (d *Driver) bearer(ctx context.Context, cfg config, given secret) (value string, cached bool, err error) {
	if cfg.AuthMode == authAPIKey {
		return given.APIKey, false, nil
	}

	key := keyOf(cfg, given)
	if value, ok := d.tokens.get(key, d.now()); ok {
		return value, true, nil
	}

	var answer struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int64  `json:"expires_in"`
	}

	err = d.client.Do(ctx, rest.Request{
		Method: http.MethodPost,
		URL:    cfg.BaseURL + apiPath + "/oauth/token",
		Form: url.Values{
			"grant_type":    {"client_credentials"},
			"client_id":     {given.ClientID},
			"client_secret": {given.ClientSecret},
		},
		Secrets: []string{given.ClientSecret},
	}, &answer)
	if err != nil {
		return "", false, fmt.Errorf("sign in as the OAuth client: %w", err)
	}

	if answer.AccessToken == "" {
		return "", false, fmt.Errorf("sign in as the OAuth client: %w", errNoToken)
	}

	// Without a lifetime it is used once.
	if answer.ExpiresIn > 0 {
		lifetime := time.Duration(min(answer.ExpiresIn, int64(maxLifetime/time.Second))) * time.Second
		d.tokens.put(key, answer.AccessToken, lifetime, d.now())
	}

	return answer.AccessToken, false, nil
}
