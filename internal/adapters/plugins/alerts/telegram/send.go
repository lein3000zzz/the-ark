package telegram

import (
	"context"
	"encoding/json"
	"strconv"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

// What the refs of a message have in them.
const (
	refChat    = "chat_id"
	refMessage = "message_id"
)

// Send writes to the linked chat. That something is over is an answer to the message that said that it
// began.
func (c *Channel) Send(
	ctx context.Context, rawConfig, rawSecret json.RawMessage, message domain.AlertMessage,
) (domain.AlertRefs, error) {
	cfg, given, err := open(rawConfig, rawSecret)
	if err != nil {
		return nil, err
	}

	if cfg.ChatID == "" {
		return nil, domain.Invalid("link a chat first: there is nobody to write to yet")
	}

	ready := outgoing{chat: cfg.ChatID, text: format(message, c.opts.now()), buttons: buttons(message)}

	if message.Event == domain.AlertResolve {
		ready.replyTo = firstMessage(message.Items, cfg.ChatID)
	}

	number, err := c.send(ctx, given.BotToken, ready)
	if err != nil {
		return nil, err
	}

	switch message.Event {
	case domain.AlertFire, domain.AlertRenotify, domain.AlertDigest:
		return domain.AlertRefs{refChat: cfg.ChatID, refMessage: strconv.Itoa(number)}, nil
	default:
		return nil, nil
	}
}
