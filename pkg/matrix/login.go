package matrix

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// LoginWithPassword creates a separate Podsync device on the configured
// homeserver. The credential is used only for this request, not stored by Bot.
func (b *Bot) LoginWithPassword(ctx context.Context, user, password string) (string, error) {
	if err := ValidateHomeserver(b.cfg.ServerURL); err != nil {
		return "", err
	}
	if strings.TrimSpace(user) == "" || len(user) > 512 || password == "" || len(password) > 4096 {
		return "", errors.New("enter the bot account's Matrix ID or username and password")
	}
	body, _ := json.Marshal(map[string]any{
		"type":                        "m.login.password",
		"identifier":                  map[string]string{"type": "m.id.user", "user": user},
		"password":                    password,
		"initial_device_display_name": "Podsync",
	})
	var result struct {
		AccessToken string `json:"access_token"`
	}
	client := *b
	client.token = ""
	if err := client.request(ctx, http.MethodPost, "/login", string(body), &result); err != nil {
		return "", fmt.Errorf("Matrix password sign-in failed: %w", err)
	}
	if !validAccessToken(result.AccessToken) {
		return "", errors.New("Matrix homeserver returned an invalid access token")
	}
	return result.AccessToken, nil
}

// passwordLoginHint never returns server-controlled text: even errcode can
// contain reflected credentials. Only inspect a complete, bounded JSON body.
func passwordLoginHint(body io.Reader) string {
	const maxErrorBody = 16 << 10
	data, err := io.ReadAll(io.LimitReader(body, maxErrorBody+1))
	if err != nil || len(data) > maxErrorBody {
		return ""
	}
	var response struct {
		Code string `json:"errcode"`
	}
	if json.Unmarshal(data, &response) != nil {
		return ""
	}
	switch response.Code {
	case "M_FORBIDDEN":
		return "the homeserver refused the bot credentials or account; verify the bot's Matrix ID and account status"
	case "M_USER_DEACTIVATED":
		return "the bot account is deactivated; contact the homeserver administrator"
	case "M_LIMIT_EXCEEDED":
		return "the homeserver is rate limiting sign-in; wait before trying again"
	case "M_UNRECOGNIZED":
		return "the homeserver did not recognize the password sign-in request; check the homeserver URL or use an access token if password sign-in is unavailable"
	default:
		return ""
	}
}

// LogoutSession revokes only the new token when saving a password login fails.
func (b *Bot) LogoutSession(ctx context.Context, token string) error {
	client := *b
	client.token = token
	return client.request(ctx, http.MethodPost, "/logout", "{}", nil)
}
