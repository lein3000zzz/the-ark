// Package ports holds the interfaces the core needs from the outside world.
package ports

import "context"

// DBPinger says whether the database answers.
type DBPinger interface {
	Ping(ctx context.Context) error
}
