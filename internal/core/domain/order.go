package domain

import (
	"cmp"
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

// ByPosition returns the list in the order of the positions in it. What has none counts as being
// where it is.
func ByPosition[T any](list []T, position func(T) *int) []T {
	type item struct {
		value    T
		position int
	}

	items := make([]item, len(list))

	for i, value := range list {
		items[i] = item{value: value, position: i}

		if at := position(value); at != nil {
			items[i].position = *at
		}
	}

	slices.SortStableFunc(items, func(a, b item) int { return cmp.Compare(a.position, b.position) })

	sorted := make([]T, len(items))
	for i, item := range items {
		sorted[i] = item.value
	}

	return sorted
}
