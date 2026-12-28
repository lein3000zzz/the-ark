package pluginsdk_test

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net"
	"os"
	"regexp"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"

	"github.com/lein3000zzz/the-ark/pkg/pluginsdk"
)

// weather has no more than a connector must.
type weather struct{ capabilities []pluginsdk.Capability }

func (w *weather) Manifest() pluginsdk.Manifest {
	return pluginsdk.Manifest{ID: "weather", Name: "Weather", Category: pluginsdk.CategoryConnector, Capabilities: w.capabilities}
}

type weatherConfig struct {
	City string `json:"city"`
	Days int    `json:"days"`
}

func (*weather) ValidateConfig(raw json.RawMessage) error {
	return pluginsdk.Decode(raw, "config", &weatherConfig{})
}
func (*weather) ValidateSecret(json.RawMessage) error { return nil }

func (*weather) Test(context.Context, json.RawMessage, json.RawMessage) (pluginsdk.TestResult, error) {
	return pluginsdk.TestResult{Message: "It is there"}, nil
}

func (*weather) Poll(context.Context, json.RawMessage, json.RawMessage) (pluginsdk.PollResult, error) {
	return pluginsdk.PollResult{Samples: []pluginsdk.Sample{{Key: "a", Value: 1}, {Key: "b", Value: math.NaN()}}}, nil
}

// acting can do things as well.
type acting struct{ weather }

// RenderPage has either a number that is none in it, or far too much.
func (*acting) RenderPage(payload json.RawMessage, _ pluginsdk.Connector) []pluginsdk.Block {
	if len(payload) > 0 {
		return make([]pluginsdk.Block, 300_000)
	}

	none, one := math.Inf(1), 1.0

	return []pluginsdk.Block{{Type: pluginsdk.BlockTabs, Tabs: []pluginsdk.Tab{{Blocks: []pluginsdk.Block{
		{Type: pluginsdk.BlockMeters, Meters: []pluginsdk.Meter{{Pct: &none}, {Pct: &one}}},
		{Type: pluginsdk.BlockChart, Chart: &pluginsdk.Chart{Series: []pluginsdk.Series{{Values: []*float64{&none, &one}}}}},
	}}}}}
}

func (*acting) RenderWidget(string, json.RawMessage, pluginsdk.Connector, json.RawMessage) []pluginsdk.Block {
	return nil
}

func (*acting) ActionAllowed(string, json.RawMessage) bool { return true }

func (*acting) DescribeAction(pluginsdk.ActionRequest) (pluginsdk.ActionDescription, error) {
	return pluginsdk.ActionDescription{Harmless: true, Refusal: pluginsdk.ErrNotRead}, nil
}

func (*acting) ExecuteAction(context.Context, pluginsdk.ActionRequest) (pluginsdk.ActionResult, error) {
	return pluginsdk.ActionResult{Message: "Half of it"}, errors.New("the rest did not work")
}

func (*acting) RenderBadge(kind string, _ pluginsdk.Snapshot, _ json.RawMessage, _ pluginsdk.EmbedConfig) (pluginsdk.Badge, bool) {
	return pluginsdk.Badge{Value: "sunny"}, kind == "weather_now"
}

func connect(t *testing.T, plugin pluginsdk.Plugin) *pluginsdk.Client {
	t.Helper()

	const buffer = 1024 * 1024

	listener, server := bufconn.Listen(buffer), grpc.NewServer()
	pluginsdk.Register(server, plugin)

	go func() { _ = server.Serve(listener) }()

	t.Cleanup(server.Stop)

	conn, err := grpc.NewClient("passthrough:///plugin", grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return listener.DialContext(ctx) }))
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })

	return pluginsdk.NewClient(conn)
}

func TestClient(t *testing.T) {
	t.Parallel()

	ctx, client := t.Context(), connect(t, &acting{})

	manifest, methods, err := client.Manifest(ctx)
	require.NoError(t, err)
	assert.Equal(t, "weather", manifest.ID)
	assert.Contains(t, methods, "DescribeAction")
	assert.NotContains(t, methods, "Endpoint")

	_, err = client.Endpoint(ctx, json.RawMessage(`{}`))
	require.ErrorIs(t, err, pluginsdk.ErrUnsupported)

	result, err := client.ExecuteAction(ctx, pluginsdk.ActionRequest{})
	require.EqualError(t, err, "the rest did not work")
	assert.Equal(t, "Half of it", result.Message, "along with the error")

	about, err := client.DescribeAction(ctx, pluginsdk.ActionRequest{})
	require.NoError(t, err)
	assert.True(t, about.Harmless)
	require.ErrorIs(t, about.Refusal, pluginsdk.ErrNotRead)

	poll, err := client.Poll(ctx, nil, nil)
	require.NoError(t, err, "one number that is none does not cost the others")
	assert.Equal(t, []pluginsdk.Sample{{Key: "a", Value: 1}}, poll.Samples)

	blocks, err := client.RenderPage(ctx, nil, pluginsdk.Connector{})
	require.NoError(t, err)

	inner := blocks[0].Tabs[0].Blocks
	assert.Nil(t, inner[0].Meters[0].Pct)
	assert.InDelta(t, 1, *inner[0].Meters[1].Pct, 0)
	assert.Nil(t, inner[1].Chart.Series[0].Values[0])

	_, err = client.RenderPage(ctx, json.RawMessage(`{}`), pluginsdk.Connector{})
	require.ErrorContains(t, err, "too much", "it would take up a hundred times as much here")

	badge, ok, err := client.RenderBadge(ctx, "weather_now", pluginsdk.Snapshot{}, nil, pluginsdk.EmbedConfig{})
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, "sunny", badge.Value)

	_, ok, err = client.RenderBadge(ctx, "other", pluginsdk.Snapshot{}, nil, pluginsdk.EmbedConfig{})
	require.NoError(t, err)
	assert.False(t, ok)
}

func TestCheck(t *testing.T) {
	t.Parallel()

	require.NoError(t, pluginsdk.Check(&weather{capabilities: []pluginsdk.Capability{pluginsdk.CapabilityPoll}}))
	require.ErrorContains(t, pluginsdk.Check(&weather{capabilities: []pluginsdk.Capability{pluginsdk.CapabilitySearch}}), "SearchItems")
	require.ErrorContains(t, pluginsdk.Check(&weather{capabilities: []pluginsdk.Capability{"fly"}}), "fly")
}

func TestDecode(t *testing.T) {
	t.Parallel()

	var config weatherConfig
	require.NoError(t, pluginsdk.Decode(json.RawMessage(`{"city":"Oslo","days":3}`), "config", &config))
	assert.Equal(t, weatherConfig{City: "Oslo", Days: 3}, config)

	for raw, says := range map[string]string{
		`{"token":"hunter2"}`: `no field "token"`, `{"City":"hunter2"}`: `no field "City"`, `{"days":"hunter2"}`: `"days" in the config is of the wrong type`,
		`[]`: "must be an object", `{} {}`: "must be an object", ``: "must be an object",
	} {
		err := pluginsdk.Decode(json.RawMessage(raw), "config", &weatherConfig{})

		var invalid *pluginsdk.InvalidError
		require.ErrorAs(t, err, &invalid, raw)
		assert.Contains(t, invalid.Reason, says)
		assert.NotContains(t, invalid.Reason, "hunter2")
	}
}

// plugin.proto is for those who do not have this package, and has to say the same.
func TestTheProtocolIsAsDescribed(t *testing.T) {
	t.Parallel()

	raw, err := os.ReadFile("plugin.proto")
	require.NoError(t, err)

	var described []string
	for _, found := range regexp.MustCompile(`(?m)^  rpc (\w+)\(`).FindAllStringSubmatch(string(raw), -1) {
		described = append(described, found[1])
	}

	server := grpc.NewServer()
	pluginsdk.Register(server, &weather{})

	var served []string
	for _, method := range server.GetServiceInfo()["ark.plugin.v1.Plugin"].Methods {
		served = append(served, method.Name)
	}

	slices.Sort(described)
	slices.Sort(served)
	assert.Equal(t, described, served)
	assert.Regexp(t, `package ark\.plugin\.v1;`, string(raw))
}
