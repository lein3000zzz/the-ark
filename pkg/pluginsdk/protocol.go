package pluginsdk

import (
	"encoding/json"
	"errors"
	"time"

	goplugin "github.com/hashicorp/go-plugin"
)

const (
	// ProtocolVersion is that of the messages below. A plugin and The Ark have to have the same one.
	ProtocolVersion = 1

	// serviceName is that of plugin.proto, which describes the protocol for other languages.
	serviceName = "ark.plugin.v1.Plugin"
	// pluginName is what go-plugin calls the only thing that a plugin serves.
	pluginName = "ark"

	// maxMessage is how much one call can send or return.
	maxMessage = 16 * 1024 * 1024
	// maxParts is how many values there can be in a result, as a small message can have millions that take
	// up a hundred times as much once they are read. What a poll, an action or a query returns is mostly
	// passed on as it is, and can have more.
	maxParts    = 200_000
	maxPartsRaw = 4_000_000
)

// Handshake is what a plugin and The Ark know each other by. It is no secret: it keeps a plugin from being
// started by hand, where it would wait for nobody.
var Handshake = goplugin.HandshakeConfig{
	ProtocolVersion:  ProtocolVersion,
	MagicCookieKey:   "ARK_PLUGIN",
	MagicCookieValue: "the-ark-plugin-v1",
}

// request is what is sent along with a call. Each method reads the fields that plugin.proto lists for it.
type request struct {
	Config json.RawMessage `json:"config,omitempty"`
	Secret json.RawMessage `json:"secret,omitempty"`

	Payload   json.RawMessage `json:"payload,omitempty"`
	Connector *Connector      `json:"connector,omitempty"`

	Kind         string          `json:"kind,omitempty"`
	Latest       *Snapshot       `json:"latest,omitempty"`
	Hour         []Snapshot      `json:"hour,omitempty"`
	Embed        *EmbedConfig    `json:"embed,omitempty"`
	WidgetConfig json.RawMessage `json:"widget_config,omitempty"`

	Name    string         `json:"name,omitempty"`
	Action  *ActionRequest `json:"action,omitempty"`
	Query   *QueryRequest  `json:"query,omitempty"`
	Message *AlertMessage  `json:"message,omitempty"`
}

// reply is what comes back. An action can have a result along with an error.
type reply struct {
	Result json.RawMessage `json:"result,omitempty"`
	Error  *failure        `json:"error,omitempty"`
}

// description is the result of Manifest.
type description struct {
	Manifest Manifest `json:"manifest"`
	// Methods are those that the plugin has.
	Methods []string `json:"methods"`
}

// described is the result of DescribeAction.
type described struct {
	ActionDescription

	Refusal *failure `json:"refusal,omitempty"`
}

// failureKind says which of the errors of this package one is.
type failureKind string

const (
	failedInvalid  failureKind = "invalid"
	failedNotRead  failureKind = "not_read"
	failedChatGone failureKind = "chat_gone"
	failedLimited  failureKind = "rate_limited"
	failedOther    failureKind = "failed"
)

// failure is an error on its way.
type failure struct {
	Kind         failureKind `json:"kind"`
	Message      string      `json:"message"`
	RetryAfterMS int64       `json:"retry_after_ms,omitempty"`
}

func failureOf(err error) *failure {
	if err == nil {
		return nil
	}

	var (
		invalid *InvalidError
		limited *RateLimitError
	)

	switch {
	case errors.As(err, &invalid):
		return &failure{Kind: failedInvalid, Message: invalid.Reason}
	case errors.As(err, &limited):
		return &failure{Kind: failedLimited, Message: err.Error(), RetryAfterMS: limited.RetryAfter.Milliseconds()}
	case errors.Is(err, ErrNotRead):
		return &failure{Kind: failedNotRead, Message: err.Error()}
	case errors.Is(err, ErrChatGone):
		return &failure{Kind: failedChatGone, Message: err.Error()}
	default:
		return &failure{Kind: failedOther, Message: err.Error()}
	}
}

// err returns the error that a failure stands for.
func (f *failure) err() error {
	if f == nil {
		return nil
	}

	switch f.Kind {
	case failedInvalid:
		return &InvalidError{Reason: f.Message}
	case failedLimited:
		return &RateLimitError{RetryAfter: time.Duration(f.RetryAfterMS) * time.Millisecond}
	case failedNotRead:
		return ErrNotRead
	case failedChatGone:
		return &goneError{message: f.Message}
	case failedOther:
	}

	return errors.New(f.Message)
}

// goneError is ErrChatGone with what the plugin said.
type goneError struct{ message string }

func (e *goneError) Error() string { return e.message }

func (e *goneError) Is(target error) bool { return target == ErrChatGone }
