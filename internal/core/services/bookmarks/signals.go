package bookmarks

import (
	"time"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

const day = 24 * time.Hour

// SignalsOf lists what someone may want to be told of about a probe. What is not known is left out.
func SignalsOf(snapshot domain.Snapshot) []domain.Signal {
	result := ResultOf(snapshot)

	signals := []domain.Signal{{
		Key: domain.SignalUp, Label: "Service is up",
		Kind: domain.SignalState, Value: domain.SignalOf(result.Status != domain.StatusError),
	}}

	if result.LatencyMS != nil {
		signals = append(signals, domain.Signal{
			Key: domain.SignalLatency, Label: "Response time", Unit: "ms",
			Kind: domain.SignalNumeric, Value: float64(*result.LatencyMS),
		})
	}

	if result.AssertionsPassed != nil {
		signals = append(signals, domain.Signal{
			Key: domain.SignalAssertions, Label: "Answer is as expected",
			Kind: domain.SignalState, Value: domain.SignalOf(*result.AssertionsPassed),
		})
	}

	if result.TLSExpiresAt != nil {
		signals = append(signals, domain.Signal{
			Key: domain.SignalTLSExpiry, Label: "Certificate expires", Unit: "days",
			Kind: domain.SignalExpiry, Timestamp: result.TLSExpiresAt,
			Value: result.TLSExpiresAt.Sub(snapshot.RecordedAt).Hours() / day.Hours(),
		})
	}

	return signals
}
