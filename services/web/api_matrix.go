package web

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
)

// MatrixControl is web-only: this integration grants the configured Matrix
// owner permission to enqueue media and accepts a homeserver credential.
type MatrixControl interface {
	Status() MatrixStatus
	Configure(context.Context, MatrixConfigUpdate) (MatrixStatus, error)
	Login(context.Context, MatrixLoginRequest) (MatrixStatus, error)
}

type MatrixStatus struct {
	Enabled      bool   `json:"enabled"`
	Homeserver   string `json:"homeserver"`
	RoomID       string `json:"room_id"`
	OwnerID      string `json:"owner_id"`
	FeedID       string `json:"feed_id"`
	Format       string `json:"format"`
	AudioQuality string `json:"audio_quality"`
	MaxHeight    int    `json:"max_height"`
	TokenSource  string `json:"token_source"`
}

type MatrixConfigUpdate struct {
	Enabled      *bool   `json:"enabled"`
	Homeserver   *string `json:"homeserver"`
	RoomID       *string `json:"room_id"`
	OwnerID      *string `json:"owner_id"`
	FeedID       *string `json:"feed_id"`
	Format       *string `json:"format"`
	AudioQuality *string `json:"audio_quality"`
	MaxHeight    *int    `json:"max_height"`
	AccessToken  *string `json:"access_token"`
}

type MatrixLoginRequest struct {
	User     string             `json:"user"`
	Password string             `json:"password"`
	Settings MatrixConfigUpdate `json:"settings"`
}

func decodeMatrix[T any](w http.ResponseWriter, r *http.Request) (*T, bool) {
	var req *T
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10))
	dec.DisallowUnknownFields()
	ok := dec.Decode(&req) == nil && req != nil && dec.Decode(new(any)) == io.EOF
	return req, ok
}

func (s *Server) SetMatrix(control MatrixControl) { s.matrix = control }

func (s *Server) handleMatrix(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if s.matrix == nil {
		s.writeError(w, http.StatusServiceUnavailable, "Matrix integration is unavailable")
		return
	}
	switch r.Method {
	case http.MethodGet:
		s.writeJSON(w, http.StatusOK, s.matrix.Status())
	case http.MethodPut:
		req, ok := decodeMatrix[MatrixConfigUpdate](w, r)
		if !ok {
			s.writeError(w, http.StatusBadRequest, "invalid Matrix configuration")
			return
		}
		status, err := s.matrix.Configure(r.Context(), *req)
		if err != nil {
			s.writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		s.writeJSON(w, http.StatusOK, status)
	case http.MethodPost:
		req, ok := decodeMatrix[MatrixLoginRequest](w, r)
		if !ok || req.Settings.AccessToken != nil {
			s.writeError(w, http.StatusBadRequest, "invalid Matrix login request")
			return
		}
		status, err := s.matrix.Login(r.Context(), *req)
		if err != nil {
			s.writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		s.writeJSON(w, http.StatusOK, status)
	default:
		w.Header().Set("Allow", "GET, PUT, POST")
		s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}
