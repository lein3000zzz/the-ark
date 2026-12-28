package httpapi

import (
	"context"
	"errors"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/lein3000zzz/the-watchers/pkg/observability/logging"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/services/auth"
)

const (
	sessionCookie   = "ark_session"
	challengeCookie = "ark_challenge"
	deviceCookie    = "ark_device"

	sessionScheme = "session"
)

// visitor is who sent a request: the client, and the secrets in its cookies.
type visitor struct {
	client    domain.Client
	session   string
	challenge string
	device    string
}

type (
	visitorKey  struct{}
	identityKey struct{}
)

func visitorFrom(ctx context.Context) visitor {
	v, _ := ctx.Value(visitorKey{}).(visitor)

	return v
}

// identityFrom is who is signed in. Only operations registered with protected have one.
func identityFrom(ctx context.Context) auth.Identity {
	who, _ := ctx.Value(identityKey{}).(auth.Identity)

	return who
}

// identify reads what every operation may need to know about the request.
func identify(ctx huma.Context, next func(huma.Context)) {
	info := ClientInfoFrom(ctx.Context())

	v := visitor{
		client: domain.Client{
			UserAgent:      ctx.Header("User-Agent"),
			DirectTailnet:  info.DirectTailnet,
			ViaCloudflare:  info.ViaCloudflare,
			ViaTunnelProxy: info.ViaTunnelProxy,
		},
		session:   cookieValue(ctx, sessionCookie),
		challenge: cookieValue(ctx, challengeCookie),
		device:    cookieValue(ctx, deviceCookie),
	}

	if info.RealIP.IsValid() {
		v.client.IP = info.RealIP.String()
	}

	ctx.SetHeader("Cache-Control", noStore)
	next(huma.WithValue(ctx, visitorKey{}, v))
}

func cookieValue(ctx huma.Context, name string) string {
	cookie, err := huma.ReadCookie(ctx, name)
	if err != nil {
		return ""
	}

	return cookie.Value
}

// requireSession lets only those through who are signed in.
func (h *handlers) requireSession(ctx huma.Context, next func(huma.Context)) {
	v := visitorFrom(ctx.Context())

	who, err := h.Auth.Authenticate(ctx.Context(), v.client, v.session)
	if err != nil {
		failure := h.fail(ctx.Context(), err)
		_ = huma.WriteErr(h.api, ctx, failure.GetStatus(), failure.Error())

		return
	}

	next(huma.WithValue(ctx, identityKey{}, who))
}

// protected makes an operation need a session.
func (h *handlers) protected(op huma.Operation) huma.Operation {
	op.Middlewares = append(op.Middlewares, h.requireSession)
	op.Security = []map[string][]string{{sessionScheme: {}}}
	op.Errors = append(op.Errors, http.StatusUnauthorized)

	return op
}

// fail turns an error of the core into an answer. What the core did not expect is logged
// and not explained, as it may name hosts, users and tables.
func (h *handlers) fail(ctx context.Context, err error) huma.StatusError {
	var (
		invalid *domain.InvalidError
		off     *domain.ActionOffError
		start   *domain.PluginStartError
	)

	switch {
	case errors.As(err, &invalid):
		return huma.Error422UnprocessableEntity(sentence(invalid.Reason))
	case errors.As(err, &off):
		return huma.Error403Forbidden(sentence(off.Reason))
	case errors.As(err, &start):
		return huma.NewError(http.StatusFailedDependency, sentence(start.Reason))
	case errors.Is(err, domain.ErrWrongPassword):
		return huma.Error422UnprocessableEntity(sentence(domain.ErrWrongPassword.Error()))
	case errors.Is(err, domain.ErrBadCredentials):
		return huma.Error401Unauthorized(sentence(domain.ErrBadCredentials.Error()))
	case errors.Is(err, domain.ErrWrongCode):
		return huma.Error401Unauthorized(sentence(domain.ErrWrongCode.Error()))
	case errors.Is(err, domain.ErrSignedOut):
		return huma.Error401Unauthorized(sentence(domain.ErrSignedOut.Error()))
	case errors.Is(err, domain.ErrChallengeOver):
		return huma.Error410Gone(sentence(domain.ErrChallengeOver.Error()))
	case errors.Is(err, domain.ErrSetupDone):
		return huma.Error409Conflict(sentence(domain.ErrSetupDone.Error()))
	case errors.Is(err, domain.ErrChanged):
		return huma.Error409Conflict(sentence(domain.ErrChanged.Error()))
	case errors.Is(err, domain.ErrNotFound):
		return huma.Error404NotFound(sentence(domain.ErrNotFound.Error()))
	case errors.Is(err, domain.ErrNotRead):
		return huma.Error409Conflict(sentence(domain.ErrNotRead.Error()))
	case errors.Is(err, domain.ErrConnectorOff):
		return huma.Error403Forbidden(sentence(domain.ErrConnectorOff.Error()))
	case errors.Is(err, domain.ErrNoUpdater):
		return huma.Error409Conflict(sentence(domain.ErrNoUpdater.Error()))
	case errors.Is(err, domain.ErrUpdating):
		return huma.Error409Conflict(sentence(domain.ErrUpdating.Error()))
	case errors.Is(err, domain.ErrConnectorFailed), errors.Is(err, domain.ErrUpdaterFailed):
		// Not 502, which Cloudflare replaces with a page of its own: the reason would be lost.
		return huma.NewError(http.StatusFailedDependency, sentence(err.Error()))
	}

	h.log.Error(ctx, "request failed", logging.Err(err))

	return huma.Error500InternalServerError("Something went wrong.")
}

// answer is fail, with the headers some errors come with.
func (h *handlers) answer(ctx context.Context, err error) error {
	var limited *domain.RateLimitError
	if errors.As(err, &limited) {
		h.log.Warn(ctx, "too many attempts", "client_ip", visitorFrom(ctx).client.IP)

		seconds := int(math.Ceil(limited.RetryAfter.Seconds()))

		return huma.ErrorWithHeaders(
			huma.Error429TooManyRequests(sentence(limited.Error())),
			http.Header{"Retry-After": {strconv.Itoa(max(seconds, 1))}},
		)
	}

	return h.fail(ctx, err)
}

func sentence(text string) string {
	if text == "" {
		return ""
	}

	return strings.ToUpper(text[:1]) + text[1:] + "."
}

// cookie is a cookie that scripts cannot read. It is for HTTPS only when either the client
// or the installation uses it.
func (h *handlers) cookie(ctx context.Context, name string, token auth.Token) http.Cookie {
	//nolint:gosec // G124: Secure depends on how the installation is reached.
	return http.Cookie{
		Name:     name,
		Value:    token.Value,
		Path:     "/",
		Expires:  token.ExpiresAt.UTC(),
		MaxAge:   max(int(time.Until(token.ExpiresAt).Seconds()), 1),
		HttpOnly: true,
		Secure:   ClientInfoFrom(ctx).Scheme == schemeHTTPS || strings.HasPrefix(h.PublicURL, schemeHTTPS+"://"),
		SameSite: http.SameSiteLaxMode,
	}
}

func (h *handlers) clearCookie(ctx context.Context, name string) http.Cookie {
	cookie := h.cookie(ctx, name, auth.Token{}) //nolint:gosec // G124: as in cookie.
	cookie.Expires, cookie.MaxAge = time.Unix(0, 0).UTC(), -1

	return cookie
}

// hideValues takes the rejected input out of validation errors: it may be a password.
func hideValues(_ huma.Context, _ string, body any) (any, error) {
	if failure, ok := body.(*huma.ErrorModel); ok {
		for _, detail := range failure.Errors {
			detail.Value = nil
		}
	}

	return body, nil
}

// refuseOtherSites answers requests that change something and that another site made a
// browser send. Requests from outside a browser pass, as they have no one's cookies.
func refuseOtherSites(publicURL string, next http.Handler) (http.Handler, error) {
	protection := http.NewCrossOriginProtection()
	if err := protection.AddTrustedOrigin(publicURL); err != nil {
		return nil, err
	}

	protection.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/problem+json")
		w.Header().Set("Cache-Control", noStore)
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"title":"Forbidden","status":403,"detail":"This request came from another site."}` + "\n"))
	}))

	return protection.Handler(next), nil
}
