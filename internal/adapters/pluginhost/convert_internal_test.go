package pluginhost

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
	"github.com/lein3000zzz/the-ark/pkg/pluginsdk"
)

// fill puts something into every field that others can see, down to a few levels.
func fill(value reflect.Value, depth int) {
	if at, ok := value.Addr().Interface().(*time.Time); ok {
		*at = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

		return
	}

	if raw, ok := value.Addr().Interface().(*json.RawMessage); ok {
		*raw = json.RawMessage(`{"a":1}`)

		return
	}

	switch value.Kind() {
	case reflect.String:
		value.SetString("text")
	case reflect.Bool:
		value.SetBool(true)
	case reflect.Int, reflect.Int64:
		value.SetInt(7)
	case reflect.Float64:
		value.SetFloat(1.5)
	case reflect.Interface:
		if value.NumMethod() == 0 {
			value.Set(reflect.ValueOf("any"))
		}
	case reflect.Pointer:
		value.Set(reflect.New(value.Type().Elem()))
		fill(value.Elem(), depth)
	case reflect.Struct:
		for i := range value.NumField() {
			if value.Type().Field(i).IsExported() {
				fill(value.Field(i), depth)
			}
		}
	case reflect.Slice:
		if depth > 0 {
			value.Set(reflect.MakeSlice(value.Type(), 1, 1))
			fill(value.Index(0), depth-1)
		}
	case reflect.Map:
		value.Set(reflect.MakeMap(value.Type()))
		element := reflect.New(value.Type().Elem()).Elem()
		fill(element, depth)
		value.SetMapIndex(reflect.ValueOf("key"), element)
	default:
	}
}

func filled[T any]() (value T) {
	const depth = 4

	fill(reflect.ValueOf(&value).Elem(), depth)

	return value
}

func asJSON(t *testing.T, value any) string {
	t.Helper()

	raw, err := json.Marshal(value)
	require.NoError(t, err)

	return string(raw)
}

// The SDK has types of its own, as others cannot import those of the core. This is what keeps the two from
// drifting apart: whatever one side has, the other has under the same name.
func TestTheSDKSaysTheSame(t *testing.T) {
	t.Parallel()

	said := filled[pluginsdk.Manifest]()
	manifest, err := manifestOf(said)
	require.NoError(t, err)
	assert.Equal(t, domain.PluginExternal, manifest.Source)
	assert.True(t, manifest.EmbedSpecs[0].NeedsHistory)
	assert.Empty(t, manifest.EmbedSpecs[0].Section)

	// needs_history is for the core alone, and the source is not up to the plugin.
	said.EmbedSpecs[0].NeedsHistory, manifest.Source = false, ""

	var core map[string]any
	require.NoError(t, json.Unmarshal([]byte(asJSON(t, manifest)), &core))
	delete(core, "source")
	assert.JSONEq(t, asJSON(t, said), asJSON(t, core))

	back, err := recode[pluginsdk.Manifest](filled[domain.PluginManifest]())
	require.NoError(t, err)
	assert.JSONEq(t, asJSON(t, said), asJSON(t, back))

	blocks := filled[[]pluginsdk.Block]()
	shown, err := blocksOf(blocks)
	require.NoError(t, err)
	assert.JSONEq(t, asJSON(t, blocks), asJSON(t, shown))
	assert.JSONEq(t, asJSON(t, filled[[]domain.UIBlock]()), asJSON(t, blocks))
}

// each of these has to end up with something in every field.
func TestNothingIsLeftOut(t *testing.T) {
	t.Parallel()

	message := filled[domain.AlertMessage]()
	message.Items[0].IncidentID = uuid.New()

	request := filled[domain.PluginActionRequest]()

	for name, value := range map[string]any{
		"connector": connectorFor(domain.Connector{ID: uuid.New(), Name: "x", Config: json.RawMessage(`{"a":1}`)}),
		"snapshot":  snapshotFor(filled[domain.Snapshot]()),
		"message":   messageFor(message),
		"poll":      pollOf(filled[pluginsdk.PollResult]()).Samples[0].Key,
		"signal":    signalOf(filled[pluginsdk.Signal]()),
		"search":    searchItemOf(filled[pluginsdk.SearchItem]()),
	} {
		assertFull(t, name, reflect.ValueOf(value))
	}

	poll := pollOf(filled[pluginsdk.PollResult]())
	poll.Samples = nil
	assert.Equal(t, 7, *poll.LatencyMS)
	assert.NotEmpty(t, poll.Payload)
	assert.Equal(t, []string{"text", "text"}, []string{string(poll.Status), poll.Reason})

	action := actionFor(request)
	assert.Empty(t, action.Secret, "it is only for those who may")

	action.Secret = json.RawMessage(`{}`)
	action.Connector.ID = "x"
	assertFull(t, "action", reflect.ValueOf(action))
}

func assertFull(t *testing.T, name string, value reflect.Value) {
	t.Helper()

	if value.Kind() == reflect.Pointer {
		value = value.Elem()
	}

	if value.Kind() != reflect.Struct || value.Type() == reflect.TypeFor[time.Time]() {
		assert.False(t, value.IsZero(), name)

		return
	}

	for i := range value.NumField() {
		assertFull(t, name+"."+value.Type().Field(i).Name, value.Field(i))
	}
}

// What a connector was given for itself must not get to a plugin, whoever forgets to take it out.
func TestSealedSecretsStay(t *testing.T) {
	t.Parallel()

	assert.NotContains(t, asJSON(t, connectorFor(domain.Connector{SealedSecret: "v1:sealed"})), "sealed")
}

func TestPluginToHost(t *testing.T) {
	t.Parallel()

	scratch, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)

	inside, outside := filepath.Join(scratch, "own"), filepath.Join(scratch, "other")
	require.NoError(t, os.MkdirAll(inside, 0o700))

	for _, path := range []string{filepath.Join(inside, "socket"), outside} {
		require.NoError(t, os.WriteFile(path, nil, 0o600))
	}

	require.NoError(t, os.Symlink(outside, filepath.Join(inside, "link")))

	program := &process{scratch: inside}

	_, address, err := program.PluginToHost("unix", filepath.Join(inside, "socket"))
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(inside, "socket"), address)

	for _, one := range [][2]string{
		{"tcp", "127.0.0.1:5432"}, {"unix", outside}, {"unix", inside + "/../other"}, {"unix", inside + "2/x"}, {"unix", ""},
		{"unix", filepath.Join(inside, "link")}, {"unix", filepath.Join(inside, "nothing")},
	} {
		_, _, err := program.PluginToHost(one[0], one[1])
		require.Error(t, err, one)
	}
}

var _ ports.PluginRuntime = (*running)(nil)
