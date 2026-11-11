package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/tagged/vectr/internal/store"
)

func (s *server) adminFailed(w http.ResponseWriter, operation string, err error) {
	s.Logger.Printf("admin %s: %v", operation, err)
	writeError(w, http.StatusInternalServerError, "Something went wrong.")
}

func (s *server) requestOrigin(r *http.Request) string {
	scheme := "http"
	peer, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		peer = r.RemoteAddr
	}
	if r.TLS != nil || (s.trusted(peer) && r.Header.Get("X-Forwarded-Proto") == "https") {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

func (s *server) createInvite(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ExpiresInHours *int64 `json:"expiresInHours"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&in) != nil {
		writeError(w, http.StatusBadRequest, "Bad request.")
		return
	}
	now := s.Now()
	var expiresAt *time.Time
	if in.ExpiresInHours != nil {
		if *in.ExpiresInHours < 1 || *in.ExpiresInHours > math.MaxInt64/int64(time.Hour) {
			writeError(w, http.StatusBadRequest, "Expiry must be a positive number of hours.")
			return
		}
		expires := now.Add(time.Duration(*in.ExpiresInHours) * time.Hour)
		expiresAt = &expires
	}
	code, err := s.Store.CreateInvite(r.Context(), userFrom(r).ID, expiresAt, now)
	if err != nil {
		s.adminFailed(w, "create invite", err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"code": code, "url": s.requestOrigin(r) + "/register?invite=" + code, "expiresAt": expiresAt})
}

func (s *server) listInvites(w http.ResponseWriter, r *http.Request) {
	invites, err := s.Store.ListInvites(r.Context())
	if err != nil {
		s.adminFailed(w, "list invites", err)
		return
	}
	if invites == nil {
		invites = []store.Invite{}
	}
	writeJSON(w, http.StatusOK, invites)
}

func (s *server) deleteInvite(w http.ResponseWriter, r *http.Request) {
	if err := s.Store.DeleteInvite(r.Context(), r.PathValue("code")); err != nil {
		s.adminFailed(w, "delete invite", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) listUsers(w http.ResponseWriter, r *http.Request) {
	users, err := s.Store.ListUsers(r.Context())
	if err != nil {
		s.adminFailed(w, "list users", err)
		return
	}
	if users == nil {
		users = []store.UserUsage{}
	}
	writeJSON(w, http.StatusOK, users)
}

func adminUserID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 1 {
		writeError(w, http.StatusBadRequest, "User ID is not valid.")
		return 0, false
	}
	return id, true
}

func (s *server) userMutationError(w http.ResponseWriter, operation string, err error) {
	switch {
	case errors.Is(err, store.ErrLastAdmin):
		writeError(w, http.StatusBadRequest, "There must be at least one admin.")
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "User not found.")
	default:
		s.adminFailed(w, operation, err)
	}
}

func (s *server) updateUser(w http.ResponseWriter, r *http.Request) {
	id, ok := adminUserID(w, r)
	if !ok {
		return
	}
	// Raw fields distinguish omission from null, which is not a valid role/password.
	var in map[string]json.RawMessage
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&in) != nil || in == nil {
		writeError(w, http.StatusBadRequest, "Bad request.")
		return
	}
	var role, hash *string
	if raw, exists := in["role"]; exists {
		var value string
		if json.Unmarshal(raw, &value) != nil || (value != "admin" && value != "user") {
			writeError(w, http.StatusBadRequest, "Role must be admin or user.")
			return
		}
		role = &value
	}
	if raw, exists := in["password"]; exists {
		var password string
		if json.Unmarshal(raw, &password) != nil || !ValidPassword(password) {
			writeError(w, http.StatusBadRequest, "Password must be at least 8 characters.")
			return
		}
		value, err := HashPassword(password)
		if err != nil {
			s.adminFailed(w, "hash password", err)
			return
		}
		hash = &value
	}
	if err := s.Store.UpdateUser(r.Context(), id, role, hash); err != nil {
		s.userMutationError(w, "update user", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) deleteUser(w http.ResponseWriter, r *http.Request) {
	id, ok := adminUserID(w, r)
	if !ok {
		return
	}
	if id == userFrom(r).ID {
		writeError(w, http.StatusBadRequest, "You cannot delete your own account.")
		return
	}
	names, err := s.Store.DeleteUser(r.Context(), id)
	if err != nil {
		s.userMutationError(w, "delete user", err)
		return
	}
	for _, name := range names {
		if err := s.Storage.Remove(name); err != nil {
			s.Logger.Printf("admin delete user %d: remove file %s: %v", id, name, err)
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

type adminSettings struct {
	store.ServerSettings
	LinkBaseURL string `json:"linkBaseUrl"`
}

func (s *server) getSettings(w http.ResponseWriter, r *http.Request) {
	var settings adminSettings
	var err error
	settings.LinkBaseURL, err = s.Store.Setting(r.Context(), "link_base_url")
	if err == nil {
		settings.ServerSettings, err = s.cachedSettings(r.Context())
	}
	if err != nil {
		s.adminFailed(w, "get settings", err)
		return
	}
	writeJSON(w, http.StatusOK, settings)
}

func (s *server) putSettings(w http.ResponseWriter, r *http.Request) {
	// Decode before taking the cache lock: a slow client cannot block uploads.
	var body json.RawMessage
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16))
	if decoder.Decode(&body) != nil || decoder.Decode(new(any)) != io.EOF || len(body) == 0 || body[0] != '{' {
		writeError(w, http.StatusBadRequest, "Bad request.")
		return
	}
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	// Overlay legacy panel payloads onto current settings so omitted fields are
	// preserved, including explicit false booleans and empty separators.
	current, err := s.Store.ServerSettings(r.Context())
	if err != nil {
		s.adminFailed(w, "read settings", err)
		return
	}
	in := adminSettings{ServerSettings: current}
	if json.Unmarshal(body, &in) != nil {
		writeError(w, http.StatusBadRequest, "Bad request.")
		return
	}
	u, err := url.Parse(in.LinkBaseURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.Hostname() == "" ||
		u.Path != "" || u.RawQuery != "" || u.ForceQuery || strings.Contains(in.LinkBaseURL, "#") || u.User != nil || u.Opaque != "" {
		writeError(w, http.StatusBadRequest, "Link base URL must be an http or https URL with a host and no path, query or fragment.")
		return
	}
	if msg := validateServerSettings(in.ServerSettings); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	if err := s.Store.SetAdminSettings(r.Context(), in.LinkBaseURL, in.ServerSettings); err != nil {
		s.adminFailed(w, "put settings", err)
		return
	}
	s.settingsCache = nil
	w.WriteHeader(http.StatusNoContent)
}
