// Package github reads the releases of The Ark from GitHub.
package github

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/lein3000zzz/the-ark/internal/adapters/connectors/rest"
	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
	"github.com/lein3000zzz/the-ark/internal/semver"
)

const (
	// pageSize is how many releases are looked at, the latest first. The newest version is among
	// them, unless as many fixes for older ones came after it.
	pageSize = 50

	timeout = 15 * time.Second

	maxNotes = 20_000
	maxTitle = 200
)

var _ ports.ReleaseSource = (*Releases)(nil)

// Options is what Releases needs.
type Options struct {
	// APIURL is the address of GitHub's API, without a slash at the end.
	APIURL string
	// Repo is the repository, as owner/name.
	Repo string
	// Token is needed for a private repository.
	Token string
}

// Releases reads the releases of one repository.
type Releases struct {
	opts   Options
	client *rest.Client
}

// New returns Releases.
func New(opts Options) *Releases { return &Releases{opts: opts, client: rest.NewClient(nil, false)} }

type release struct {
	Tag         string    `json:"tag_name"`
	Name        string    `json:"name"`
	Body        string    `json:"body"`
	Draft       bool      `json:"draft"`
	Prerelease  bool      `json:"prerelease"`
	URL         string    `json:"html_url"`
	PublishedAt time.Time `json:"published_at"`
}

// Latest returns the stable release with the highest version. Tags that are not like v1.2.3 are
// passed over.
func (r *Releases) Latest(ctx context.Context) (domain.Release, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	request := rest.Request{
		Method: http.MethodGet,
		URL:    fmt.Sprintf("%s/repos/%s/releases?per_page=%d", r.opts.APIURL, r.opts.Repo, pageSize),
		Header: http.Header{},
	}
	if r.opts.Token != "" {
		request.Authorization = "Bearer " + r.opts.Token
		request.Secrets = []string{r.opts.Token}
	}

	var releases []release
	if err := r.client.Do(ctx, request, &releases); err != nil {
		return domain.Release{}, r.explain(err, request.Header)
	}

	latest, ok := newest(releases)
	if !ok {
		return domain.Release{}, domain.ErrNoRelease
	}

	return latest, nil
}

func newest(releases []release) (domain.Release, bool) {
	var (
		best  semver.Version
		found release
		ok    bool
	)

	for _, candidate := range releases {
		version, valid := semver.FromTag(candidate.Tag)
		if !valid || version.Prerelease() || candidate.Draft || candidate.Prerelease {
			continue
		}

		if !ok || semver.Compare(version, best) > 0 {
			best, found, ok = version, candidate, true
		}
	}

	if !ok {
		return domain.Release{}, false
	}

	title := cut(strings.TrimSpace(found.Name), maxTitle)
	if title == "" {
		title = found.Tag
	}

	address := found.URL
	if !strings.HasPrefix(address, "https://") && !strings.HasPrefix(address, "http://") {
		address = ""
	}

	return domain.Release{
		Version:     best.String(),
		Tag:         found.Tag,
		Title:       title,
		Notes:       cut(strings.ReplaceAll(found.Body, "\r\n", "\n"), maxNotes),
		URL:         address,
		PublishedAt: found.PublishedAt.UTC(),
	}, true
}

func cut(text string, limit int) string {
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}

	return string(runes[:limit]) + "…"
}

// explain says what to do about an answer that is not the releases.
func (r *Releases) explain(err error, header http.Header) error {
	switch {
	case rest.IsStatus(err, http.StatusUnauthorized):
		return errors.New("GitHub refuses ARK_GITHUB_TOKEN: it is wrong or has expired")
	case header.Get("X-Ratelimit-Remaining") == "0", rest.IsStatus(err, http.StatusTooManyRequests):
		return errors.New("GitHub has had too many requests from this address: ARK_GITHUB_TOKEN raises the limit")
	case rest.IsStatus(err, http.StatusNotFound) && r.opts.Token == "":
		return fmt.Errorf("GitHub shows no repository %s: a private one needs ARK_GITHUB_TOKEN", r.opts.Repo)
	case rest.IsStatus(err, http.StatusNotFound):
		return fmt.Errorf("GitHub shows no repository %s to ARK_GITHUB_TOKEN: it may not read its contents", r.opts.Repo)
	default:
		return fmt.Errorf("GitHub cannot be asked: %w", err)
	}
}
