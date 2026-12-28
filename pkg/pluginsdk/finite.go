package pluginsdk

import (
	"math"
	"slices"
)

// finite takes out of a result what is no number, such as a division by zero. JSON has nothing for it, and
// one of them must not cost all the others.
func finite(result any) any {
	switch result := result.(type) {
	case PollResult:
		result.Samples = slices.DeleteFunc(slices.Clone(result.Samples), func(sample Sample) bool { return !isNumber(sample.Value) })

		return result
	case []Signal:
		return slices.DeleteFunc(slices.Clone(result), func(signal Signal) bool { return !isNumber(signal.Value) })
	case []Block:
		return finiteBlocks(result)
	case EmbedView:
		result.Blocks = finiteBlocks(result.Blocks)

		return result
	default:
		return result
	}
}

func isNumber(value float64) bool { return !math.IsNaN(value) && !math.IsInf(value, 0) }

func numberOrNone(value *float64) *float64 {
	if value == nil || !isNumber(*value) {
		return nil
	}

	return value
}

// finiteBlocks leaves the blocks that it is given as they are, as they are those of the plugin.
func finiteBlocks(blocks []Block) []Block {
	blocks = slices.Clone(blocks)

	for i := range blocks {
		block := &blocks[i]

		block.Meters = slices.Clone(block.Meters)
		for j := range block.Meters {
			block.Meters[j].Pct = numberOrNone(block.Meters[j].Pct)
		}

		if block.Chart != nil {
			chart := *block.Chart

			chart.Series = slices.Clone(chart.Series)
			for j := range chart.Series {
				chart.Series[j].Values = slices.Clone(chart.Series[j].Values)
				for k, value := range chart.Series[j].Values {
					chart.Series[j].Values[k] = numberOrNone(value)
				}
			}

			block.Chart = &chart
		}

		block.Tabs = slices.Clone(block.Tabs)
		for j := range block.Tabs {
			block.Tabs[j].Blocks = finiteBlocks(block.Tabs[j].Blocks)
		}
	}

	return blocks
}
