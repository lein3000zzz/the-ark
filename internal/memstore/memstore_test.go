package memstore_test

import (
	"testing"

	"github.com/lein3000zzz/the-ark/internal/core/ports"
	"github.com/lein3000zzz/the-ark/internal/memstore"
	"github.com/lein3000zzz/the-ark/internal/storetest"
)

func TestStore(t *testing.T) {
	t.Parallel()

	storetest.Run(t, func(*testing.T) ports.Store { return memstore.New() })
}
