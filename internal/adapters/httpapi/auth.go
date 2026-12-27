package httpapi

import (
	"context"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/services/auth"
)

const (
	authPath = basePath + "/auth"

	statusSignedIn    = "signed_in"
	statusMFARequired = "mfa_required"
)

var (
	authTag    = []string{"Sign-in"}
	accountTag = []string{"Account"}
)

// SetupRequest is the first account.
type SetupRequest struct {
	Email       string `json:"email" maxLength:"254" doc:"Where sign-in codes go"`
	DisplayName string `json:"display_name" maxLength:"100"`
	Password    string `json:"password" doc:"12 to 256 characters"`
}

// RecoveryCodes are shown once and cannot be asked for again.
type RecoveryCodes struct {
	Codes []string `json:"recovery_codes" nullable:"false" doc:"Each works once in place of a code from the mail. Shown only now."`
}

type recoveryCodesOutput struct{ Body RecoveryCodes }

type setupOutput struct {
	SetCookie []http.Cookie `header:"Set-Cookie"`
	Body      RecoveryCodes
}

// LoginRequest is the first step of signing in.
type LoginRequest struct {
	Email    string `json:"email" maxLength:"254"`
	Password string `json:"password" maxLength:"1024"`
}

// LoginReport says whether the sign-in is complete or needs a code.
type LoginReport struct {
	Status    string `json:"status" enum:"signed_in,mfa_required"`
	MailSent  *bool  `json:"mail_sent,omitempty" doc:"With mfa_required: whether a code is on its way"`
	MailError string `json:"mail_error,omitempty" enum:"not_configured,send_failed" doc:"Why no code was sent. A recovery code still works."`
	EmailHint string `json:"email_hint,omitempty" doc:"The address the code goes to, mostly hidden"`
}

type loginOutput struct {
	SetCookie []http.Cookie `header:"Set-Cookie"`
	Body      LoginReport
}

// VerifyRequest is the second step of signing in.
type VerifyRequest struct {
	Code           string `json:"code" maxLength:"64" doc:"The six digits from the mail, or a recovery code"`
	RememberDevice bool   `json:"remember_device,omitempty" doc:"Ask this browser for no code for a while"`
}

type cookiesOutput struct {
	SetCookie []http.Cookie `header:"Set-Cookie"`
}

// SecurityBody is how an account signs in.
type SecurityBody struct {
	Email2FAEnabled        bool `json:"email_2fa_enabled"`
	TailnetFastPathEnabled bool `json:"tailnet_fast_path_enabled" doc:"No code for devices that connect directly over the tailnet"`
	TrustedDeviceDays      int  `json:"trusted_device_days" minimum:"1" maximum:"90"`
}

func securityBody(s domain.SecuritySettings) SecurityBody {
	return SecurityBody(s)
}

// SecurityPatchRequest changes what it names and leaves the rest.
type SecurityPatchRequest struct {
	Email2FAEnabled        *bool `json:"email_2fa_enabled,omitempty"`
	TailnetFastPathEnabled *bool `json:"tailnet_fast_path_enabled,omitempty"`
	TrustedDeviceDays      *int  `json:"trusted_device_days,omitempty" minimum:"1" maximum:"90"`
}

type securityOutput struct{ Body SecurityBody }

// UserBody is an account as its owner sees it.
type UserBody struct {
	ID          uuid.UUID `json:"id" format:"uuid"`
	Email       string    `json:"email"`
	DisplayName string    `json:"display_name"`
	Role        string    `json:"role"`
	CreatedAt   time.Time `json:"created_at"`
}

// ClientBody is how this very request reached the server.
type ClientBody struct {
	RealIP        string `json:"real_ip"`
	DirectTailnet bool   `json:"direct_tailnet"`
	ViaCloudflare bool   `json:"via_cloudflare"`
}

// MeReport is who is signed in.
type MeReport struct {
	User              UserBody     `json:"user"`
	Security          SecurityBody `json:"security"`
	RecoveryCodesLeft int          `json:"recovery_codes_left"`
	Client            ClientBody   `json:"client"`
}

type meOutput struct{ Body MeReport }

// PasswordRequest changes the password.
type PasswordRequest struct {
	CurrentPassword string `json:"current_password" maxLength:"1024"`
	NewPassword     string `json:"new_password" doc:"12 to 256 characters"`
}

// ConfirmRequest confirms with the current password.
type ConfirmRequest struct {
	CurrentPassword string `json:"current_password" maxLength:"1024"`
}

// SessionBody is one signed-in browser.
type SessionBody struct {
	ID         uuid.UUID `json:"id" format:"uuid"`
	Label      string    `json:"label" example:"Firefox on Linux"`
	UserAgent  string    `json:"user_agent"`
	IPAddress  string    `json:"ip_address"`
	ViaTailnet bool      `json:"via_tailnet"`
	Current    bool      `json:"current" doc:"Whether this request belongs to it"`
	CreatedAt  time.Time `json:"created_at"`
	LastSeenAt time.Time `json:"last_seen_at"`
	ExpiresAt  time.Time `json:"expires_at"`
}

// SessionList is where the account is signed in.
type SessionList struct {
	Sessions []SessionBody `json:"sessions" nullable:"false"`
}

type sessionsOutput struct{ Body SessionList }

// DeviceBody is a browser that signs in without a code.
type DeviceBody struct {
	ID         uuid.UUID `json:"id" format:"uuid"`
	Label      string    `json:"label" example:"Firefox on Linux"`
	IPAddress  string    `json:"ip_address"`
	CreatedAt  time.Time `json:"created_at"`
	LastUsedAt time.Time `json:"last_used_at"`
	ExpiresAt  time.Time `json:"expires_at"`
}

// DeviceList is the trusted devices.
type DeviceList struct {
	Devices []DeviceBody `json:"devices" nullable:"false"`
}

type devicesOutput struct{ Body DeviceList }

type idInput struct {
	ID uuid.UUID `path:"id" format:"uuid"`
}

func (h *handlers) registerAuth() {
	limited := []int{http.StatusUnauthorized, http.StatusUnprocessableEntity, http.StatusTooManyRequests}

	huma.Register(h.api, huma.Operation{
		OperationID: "setup",
		Method:      http.MethodPost,
		Path:        authPath + "/setup",
		Summary:     "Create the first account",
		Description: "Works only while there is no account. Signs the new admin in.",
		Tags:        authTag,
		Errors:      []int{http.StatusConflict, http.StatusUnprocessableEntity},
	}, h.setup)

	huma.Register(h.api, huma.Operation{
		OperationID: "login",
		Method:      http.MethodPost,
		Path:        authPath + "/login",
		Summary:     "Sign in",
		Description: "Checks email and password. Unless the device is trusted, a code is needed next.",
		Tags:        authTag,
		Errors:      limited,
	}, h.login)

	huma.Register(h.api, huma.Operation{
		OperationID:   "verify-2fa",
		Method:        http.MethodPost,
		Path:          authPath + "/verify-2fa",
		Summary:       "Complete a sign-in with a code",
		Description:   "Answers 401 to a wrong code, and 410 when the sign-in has to start again.",
		Tags:          authTag,
		DefaultStatus: http.StatusNoContent,
		Errors:        append(limited, http.StatusGone),
	}, h.verify)

	huma.Register(h.api, huma.Operation{
		OperationID: "resend-2fa",
		Method:      http.MethodPost,
		Path:        authPath + "/resend-2fa",
		Summary:     "Send another code",
		Description: "The code sent before stops working. Wrong codes so far still count.",
		Tags:        authTag,
		Errors:      []int{http.StatusGone, http.StatusTooManyRequests},
	}, h.resend)

	huma.Register(h.api, h.protected(huma.Operation{
		OperationID:   "logout",
		Method:        http.MethodPost,
		Path:          authPath + "/logout",
		Summary:       "Sign out",
		Tags:          authTag,
		DefaultStatus: http.StatusNoContent,
	}), h.logout)
}

func (h *handlers) setup(ctx context.Context, in *struct{ Body SetupRequest }) (*setupOutput, error) {
	result, err := h.Auth.Setup(ctx, visitorFrom(ctx).client, auth.NewAccount(in.Body))
	if err != nil {
		return nil, h.answer(ctx, err)
	}

	return &setupOutput{
		SetCookie: []http.Cookie{h.cookie(ctx, sessionCookie, result.Session)},
		Body:      RecoveryCodes{Codes: result.RecoveryCodes},
	}, nil
}

func (h *handlers) login(ctx context.Context, in *struct{ Body LoginRequest }) (*loginOutput, error) {
	v := visitorFrom(ctx)

	result, err := h.Auth.Login(ctx, v.client, auth.Credentials{
		Email: in.Body.Email, Password: in.Body.Password, DeviceToken: v.device,
	})
	if err != nil {
		return nil, h.answer(ctx, err)
	}

	if result.Session != nil {
		return &loginOutput{
			SetCookie: []http.Cookie{h.cookie(ctx, sessionCookie, *result.Session)},
			Body:      LoginReport{Status: statusSignedIn},
		}, nil
	}

	return h.challenged(ctx, *result.Challenge), nil
}

func (h *handlers) challenged(ctx context.Context, pending auth.PendingChallenge) *loginOutput {
	return &loginOutput{
		SetCookie: []http.Cookie{h.cookie(ctx, challengeCookie, pending.Token)},
		Body: LoginReport{
			Status:    statusMFARequired,
			MailSent:  &pending.MailSent,
			MailError: string(pending.MailProblem),
			EmailHint: pending.EmailHint,
		},
	}
}

func (h *handlers) verify(ctx context.Context, in *struct{ Body VerifyRequest }) (*cookiesOutput, error) {
	v := visitorFrom(ctx)

	result, err := h.Auth.VerifyCode(ctx, v.client, v.challenge, in.Body.Code, in.Body.RememberDevice)
	if err != nil {
		return nil, h.answer(ctx, err)
	}

	cookies := []http.Cookie{
		h.cookie(ctx, sessionCookie, result.Session),
		h.clearCookie(ctx, challengeCookie),
	}
	if result.Device != nil {
		cookies = append(cookies, h.cookie(ctx, deviceCookie, *result.Device))
	}

	return &cookiesOutput{SetCookie: cookies}, nil
}

func (h *handlers) resend(ctx context.Context, _ *struct{}) (*loginOutput, error) {
	v := visitorFrom(ctx)

	pending, err := h.Auth.ResendCode(ctx, v.client, v.challenge)
	if err != nil {
		return nil, h.answer(ctx, err)
	}

	return h.challenged(ctx, pending), nil
}

func (h *handlers) logout(ctx context.Context, _ *struct{}) (*cookiesOutput, error) {
	if err := h.Auth.Logout(ctx, visitorFrom(ctx).client, identityFrom(ctx)); err != nil {
		return nil, h.answer(ctx, err)
	}

	return &cookiesOutput{SetCookie: []http.Cookie{h.clearCookie(ctx, sessionCookie)}}, nil
}

func (h *handlers) registerAccount() {
	confirmed := []int{http.StatusUnprocessableEntity, http.StatusTooManyRequests}

	huma.Register(h.api, h.protected(huma.Operation{
		OperationID: "get-me",
		Method:      http.MethodGet,
		Path:        authPath + "/me",
		Summary:     "Who is signed in",
		Tags:        accountTag,
	}), h.me)

	huma.Register(h.api, h.protected(huma.Operation{
		OperationID:   "change-password",
		Method:        http.MethodPost,
		Path:          authPath + "/password",
		Summary:       "Change the password",
		Description:   "Signs out everywhere else.",
		Tags:          accountTag,
		DefaultStatus: http.StatusNoContent,
		Errors:        confirmed,
	}), h.changePassword)

	huma.Register(h.api, h.protected(huma.Operation{
		OperationID: "update-security",
		Method:      http.MethodPatch,
		Path:        authPath + "/security",
		Summary:     "Change how the account signs in",
		Tags:        accountTag,
		Errors:      []int{http.StatusUnprocessableEntity},
	}), h.updateSecurity)

	huma.Register(h.api, h.protected(huma.Operation{
		OperationID: "regenerate-recovery-codes",
		Method:      http.MethodPost,
		Path:        authPath + "/recovery-codes/regenerate",
		Summary:     "Replace the recovery codes",
		Description: "The codes there were stop working.",
		Tags:        accountTag,
		Errors:      confirmed,
	}), h.regenerateCodes)

	huma.Register(h.api, h.protected(huma.Operation{
		OperationID: "list-sessions",
		Method:      http.MethodGet,
		Path:        authPath + "/sessions",
		Summary:     "Where the account is signed in",
		Tags:        accountTag,
	}), h.listSessions)

	huma.Register(h.api, h.protected(huma.Operation{
		OperationID:   "revoke-session",
		Method:        http.MethodDelete,
		Path:          authPath + "/sessions/{id}",
		Summary:       "Sign a browser out",
		Tags:          accountTag,
		DefaultStatus: http.StatusNoContent,
		Errors:        []int{http.StatusNotFound},
	}), h.revokeSession)

	huma.Register(h.api, h.protected(huma.Operation{
		OperationID: "list-devices",
		Method:      http.MethodGet,
		Path:        authPath + "/devices",
		Summary:     "The devices that need no code",
		Tags:        accountTag,
	}), h.listDevices)

	huma.Register(h.api, h.protected(huma.Operation{
		OperationID:   "revoke-device",
		Method:        http.MethodDelete,
		Path:          authPath + "/devices/{id}",
		Summary:       "Stop trusting a device",
		Tags:          accountTag,
		DefaultStatus: http.StatusNoContent,
		Errors:        []int{http.StatusNotFound},
	}), h.revokeDevice)
}

func (h *handlers) me(ctx context.Context, _ *struct{}) (*meOutput, error) {
	who, client := identityFrom(ctx), visitorFrom(ctx).client

	left, err := h.Auth.RecoveryCodesLeft(ctx, who.User.ID)
	if err != nil {
		return nil, h.answer(ctx, err)
	}

	return &meOutput{Body: MeReport{
		User: UserBody{
			ID:          who.User.ID,
			Email:       who.User.Email,
			DisplayName: who.User.DisplayName,
			Role:        who.User.Role,
			CreatedAt:   who.User.CreatedAt,
		},
		Security:          securityBody(who.User.Security),
		RecoveryCodesLeft: left,
		Client: ClientBody{
			RealIP:        client.IP,
			DirectTailnet: client.OnTailnet(),
			ViaCloudflare: client.ViaCloudflare,
		},
	}}, nil
}

func (h *handlers) changePassword(ctx context.Context, in *struct{ Body PasswordRequest }) (*struct{}, error) {
	err := h.Auth.ChangePassword(
		ctx, visitorFrom(ctx).client, identityFrom(ctx), in.Body.CurrentPassword, in.Body.NewPassword)
	if err != nil {
		return nil, h.answer(ctx, err)
	}

	return nil, nil //nolint:nilnil // There is nothing to say but 204.
}

func (h *handlers) updateSecurity(ctx context.Context, in *struct{ Body SecurityPatchRequest }) (*securityOutput, error) {
	user, err := h.Auth.UpdateSecurity(
		ctx, visitorFrom(ctx).client, identityFrom(ctx).User.ID, auth.SecurityPatch(in.Body))
	if err != nil {
		return nil, h.answer(ctx, err)
	}

	return &securityOutput{Body: securityBody(user.Security)}, nil
}

func (h *handlers) regenerateCodes(ctx context.Context, in *struct{ Body ConfirmRequest }) (*recoveryCodesOutput, error) {
	codes, err := h.Auth.RegenerateRecoveryCodes(
		ctx, visitorFrom(ctx).client, identityFrom(ctx), in.Body.CurrentPassword)
	if err != nil {
		return nil, h.answer(ctx, err)
	}

	return &recoveryCodesOutput{Body: RecoveryCodes{Codes: codes}}, nil
}

func (h *handlers) listSessions(ctx context.Context, _ *struct{}) (*sessionsOutput, error) {
	who := identityFrom(ctx)

	sessions, err := h.Auth.Sessions(ctx, who.User.ID)
	if err != nil {
		return nil, h.answer(ctx, err)
	}

	out := &sessionsOutput{Body: SessionList{Sessions: make([]SessionBody, len(sessions))}}
	for i, session := range sessions {
		out.Body.Sessions[i] = SessionBody{
			ID:         session.ID,
			Label:      auth.DescribeAgent(session.UserAgent),
			UserAgent:  session.UserAgent,
			IPAddress:  session.IP,
			ViaTailnet: session.ViaTailnet,
			Current:    session.ID == who.Session.ID,
			CreatedAt:  session.CreatedAt,
			LastSeenAt: session.LastSeenAt,
			ExpiresAt:  session.ExpiresAt,
		}
	}

	return out, nil
}

func (h *handlers) revokeSession(ctx context.Context, in *idInput) (*cookiesOutput, error) {
	who := identityFrom(ctx)

	if err := h.Auth.RevokeSession(ctx, visitorFrom(ctx).client, who.User.ID, in.ID); err != nil {
		return nil, h.answer(ctx, err)
	}

	out := &cookiesOutput{}
	if in.ID == who.Session.ID {
		out.SetCookie = []http.Cookie{h.clearCookie(ctx, sessionCookie)}
	}

	return out, nil
}

func (h *handlers) listDevices(ctx context.Context, _ *struct{}) (*devicesOutput, error) {
	devices, err := h.Auth.Devices(ctx, identityFrom(ctx).User.ID)
	if err != nil {
		return nil, h.answer(ctx, err)
	}

	out := &devicesOutput{Body: DeviceList{Devices: make([]DeviceBody, len(devices))}}
	for i, device := range devices {
		out.Body.Devices[i] = DeviceBody{
			ID:         device.ID,
			Label:      device.Label,
			IPAddress:  device.IP,
			CreatedAt:  device.CreatedAt,
			LastUsedAt: device.LastUsedAt,
			ExpiresAt:  device.ExpiresAt,
		}
	}

	return out, nil
}

func (h *handlers) revokeDevice(ctx context.Context, in *idInput) (*struct{}, error) {
	if err := h.Auth.RevokeDevice(ctx, visitorFrom(ctx).client, identityFrom(ctx).User.ID, in.ID); err != nil {
		return nil, h.answer(ctx, err)
	}

	return nil, nil //nolint:nilnil // There is nothing to say but 204.
}
