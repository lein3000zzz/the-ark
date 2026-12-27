package ports

import (
	"context"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

// ReleaseSource knows which versions of The Ark there are.
type ReleaseSource interface {
	// Latest returns the newest stable release, or domain.ErrNoRelease. Other errors are for
	// the admin to read.
	Latest(ctx context.Context) (domain.Release, error)
}

// Updater replaces the containers of this installation. It runs apart from them, so that it
// outlives an update.
type Updater interface {
	// Configured says whether there is one. If not, the others return domain.ErrNoUpdater.
	Configured() bool
	// Status returns the latest update, or an error that wraps domain.ErrUpdaterFailed.
	Status(ctx context.Context) (domain.UpdateJob, error)
	// Apply starts an update and does not wait for it. While one is running, it returns
	// domain.ErrUpdating.
	Apply(ctx context.Context, version string) (domain.UpdateJob, error)
}
