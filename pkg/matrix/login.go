package matrix

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
		return "", fmt.Errorf("Matrix password sign-in failed: %w; if the server doesn't allow password sign-in, supply an access token instead", err)
	}
	if !validAccessToken(result.AccessToken) {
		return "", errors.New("Matrix homeserver returned an invalid access token")
	}
	return result.AccessToken, nil
}

// LogoutSession revokes only the new token when saving a password login fails.
func (b *Bot) LogoutSession(ctx context.Context, token string) error {
	client := *b
	client.token = token
	return client.request(ctx, http.MethodPost, "/logout", "{}", nil)
}
