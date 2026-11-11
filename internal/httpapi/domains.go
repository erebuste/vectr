package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/tagged/vectr/internal/store"
)

const domainValidationMessage = "Domain must be an http or https URL with a host and no path, query or fragment."

func effectiveDomain(domains []store.Domain, user store.User) (string, error) {
	var primary string
	for _, d := range domains {
		if user.DefaultDomain != nil && d.Origin == *user.DefaultDomain {
			return d.Origin, nil
		}
		if d.IsPrimary {
			primary = d.Origin
		}
	}
	if primary == "" {
		return "", store.ErrNotFound
	}
	return primary, nil
}

// linkBase validates explicit overrides against the current allowlist.
func (s *server) linkBase(ctx context.Context, user store.User, override string) (string, error) {
	domains, err := s.Store.Domains(ctx)
	if err != nil {
		return "", err
	}
	if override != "" {
		normalized, err := store.NormalizeOrigin(override)
		if err != nil {
			return "", err
		}
		for _, d := range domains {
			if d.Origin == normalized {
				return d.Origin, nil
			}
		}
		return "", store.ErrInvalidDomain
	}
	return effectiveDomain(domains, user)
}

// domainOverride is kept separate until Task 5 consolidates upload option resolution.
func domainOverride(r *http.Request) (string, error) {
	values, present := r.Header["X-Vectr-Domain"]
	if !present {
		return "", nil
	}
	if len(values) != 1 {
		return "", store.ErrInvalidDomain
	}
	return store.NormalizeOrigin(values[0])
}

func (s *server) uploadDomain(w http.ResponseWriter, r *http.Request) (string, bool) {
	override, err := domainOverride(r)
	var base string
	if err == nil {
		base, err = s.linkBase(r.Context(), userFrom(r), override)
	}
	if errors.Is(err, store.ErrInvalidDomain) {
		writeError(w, http.StatusBadRequest, "X-Vectr-Domain is not valid.")
		return "", false
	}
	if err != nil {
		s.saveFailed(w, "read upload domain", err)
		return "", false
	}
	return base, true
}

// A split upload keeps its creation-time choice. Removed choices fall back to primary.
func (s *server) splitLinkBase(ctx context.Context, user store.User, opts UploadOptions) (string, error) {
	base, err := s.linkBase(ctx, user, opts.Domain)
	if errors.Is(err, store.ErrInvalidDomain) {
		return s.linkBase(ctx, store.User{}, "")
	}
	return base, err
}

func decodeDomain(w http.ResponseWriter, r *http.Request, nullable bool) (*string, bool) {
	var in map[string]json.RawMessage
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16))
	if d.Decode(&in) != nil || in == nil || d.Decode(new(any)) != io.EOF {
		writeError(w, http.StatusBadRequest, "Bad request.")
		return nil, false
	}
	raw, exists := in["origin"]
	if !exists {
		writeError(w, http.StatusBadRequest, "Bad request.")
		return nil, false
	}
	var origin *string
	if json.Unmarshal(raw, &origin) != nil || (origin == nil && !nullable) {
		writeError(w, http.StatusBadRequest, domainValidationMessage)
		return nil, false
	}
	if origin != nil {
		normalized, err := store.NormalizeOrigin(*origin)
		if err != nil {
			writeError(w, http.StatusBadRequest, domainValidationMessage)
			return nil, false
		}
		origin = &normalized
	}
	return origin, true
}

func (s *server) domainError(w http.ResponseWriter, operation string, err error) {
	switch {
	case errors.Is(err, store.ErrPrimary):
		writeError(w, http.StatusBadRequest, "The primary domain cannot be removed.")
	case errors.Is(err, store.ErrInvalidDomain):
		writeError(w, http.StatusBadRequest, domainValidationMessage)
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "Domain not found.")
	case errors.Is(err, store.ErrTaken):
		writeError(w, http.StatusConflict, "Domain already exists.")
	default:
		s.adminFailed(w, operation, err)
	}
}

func (s *server) listDomains(w http.ResponseWriter, r *http.Request) {
	domains, err := s.Store.Domains(r.Context())
	if err != nil {
		s.adminFailed(w, "list domains", err)
		return
	}
	writeJSON(w, http.StatusOK, domains)
}

func (s *server) addDomain(w http.ResponseWriter, r *http.Request) {
	origin, ok := decodeDomain(w, r, false)
	if !ok {
		return
	}
	if err := s.Store.AddDomain(r.Context(), *origin); err != nil {
		s.domainError(w, "add domain", err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"origin": *origin})
}

func (s *server) removeDomain(w http.ResponseWriter, r *http.Request) {
	if err := s.Store.RemoveDomain(r.Context(), r.PathValue("origin")); err != nil {
		s.domainError(w, "remove domain", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) setPrimaryDomain(w http.ResponseWriter, r *http.Request) {
	origin, ok := decodeDomain(w, r, false)
	if !ok {
		return
	}
	if err := s.Store.SetPrimary(r.Context(), *origin); err != nil {
		s.domainError(w, "set primary domain", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) setUserDomain(w http.ResponseWriter, r *http.Request) {
	origin, ok := decodeDomain(w, r, true)
	if !ok {
		return
	}
	if err := s.Store.SetUserDomain(r.Context(), userFrom(r).ID, origin); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusBadRequest, "Domain is not valid.")
		} else {
			s.domainError(w, "set user domain", err)
		}
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
