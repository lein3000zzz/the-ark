package domain

import (
	"slices"

	"github.com/google/uuid"
)

// Arrange puts what there is in the wanted order. What the wanted order leaves out follows in
// the order it had: it may be newer than the page that was rearranged.
func Arrange(current, wanted []uuid.UUID) ([]uuid.UUID, error) {
	order := make([]uuid.UUID, 0, len(current))

	for _, id := range wanted {
		if !slices.Contains(current, id) {
			return nil, ErrNotFound
		}

		if slices.Contains(order, id) {
			return nil, Invalid("the order names something twice")
		}

		order = append(order, id)
	}

	for _, id := range current {
		if !slices.Contains(order, id) {
			order = append(order, id)
		}
	}

	return order, nil
}
