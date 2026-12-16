package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

type fakeMatrixControl struct {
	token string
}

func (f *fakeMatrixControl) Status() MatrixStatus { return MatrixStatus{TokenSource: "config"} }
func (f *fakeMatrixControl) Configure(_ context.Context, update MatrixConfigUpdate) (MatrixStatus, error) {
	if update.AccessToken != nil {
		f.token = *update.AccessToken
	}
	return f.Status(), nil
}

func (f *fakeMatrixControl) Login(_ context.Context, req MatrixLoginRequest) (MatrixStatus, error) {
	f.token = "session-from-" + req.User
	return f.Status(), nil
}

func TestMatrixAdminAPI(t *testing.T) {
	s := New(Config{Admin: AdminConfig{Enabled: true, Username: "admin", Password: "password"}}, nil, nil)
	control := &fakeMatrixControl{}
	s.SetMatrix(control)

	request := func(method, body string, authenticated bool, status int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, "/api/v1/matrix", strings.NewReader(body))
		if authenticated {
			req.SetBasicAuth("admin", "password")
		}
		w := httptest.NewRecorder()
		s.Handler.ServeHTTP(w, req)
		require.Equal(t, status, w.Code, w.Body.String())
		return w
	}
	request(http.MethodGet, "", false, http.StatusUnauthorized)
	request(http.MethodPut, `{"access_token":"unknown"}`, false, http.StatusUnauthorized)
	request(http.MethodPost, `{"user":"bot","password":"test"}`, false, http.StatusUnauthorized)
	require.Empty(t, control.token)
	for _, bad := range []string{`{"access_token":"x","unexpected":true}`, `null`, `{} {}`} {
		request(http.MethodPut, bad, true, http.StatusBadRequest)
	}
	w := request(http.MethodPut, `{"access_token":"matrix-secret"}`, true, http.StatusOK)
	require.NotContains(t, w.Body.String(), "matrix-secret")
	require.Equal(t, "matrix-secret", control.token)
	w = request(http.MethodGet, "", true, http.StatusOK)
	require.NotContains(t, w.Body.String(), "matrix-secret")
	require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
	request(http.MethodPost, `{"user":"bot","password":"test","settings":{"access_token":"unexpected"}}`, true, http.StatusBadRequest)
	w = request(http.MethodPost, `{"user":"bot","password":"test-password","settings":{"enabled":false}}`, true, http.StatusOK)
	require.NotContains(t, w.Body.String(), "test-password")
	require.Equal(t, "session-from-bot", control.token)
	require.NotContains(t, w.Body.String(), control.token)
}
