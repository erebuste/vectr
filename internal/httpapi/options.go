package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"

	"github.com/tagged/vectr/internal/store"
)

// Upload option resolution (spec §7): each option comes from the first layer that sets it —
// the upload itself, the uploader (token uploads), the user's defaults (App for token uploads,
// Manual for panel uploads), then the server.

var (
	nameFormats    = []string{"random", "date", "filename", "gfycat"}
	convertTargets = []string{"off", "png", "jpg", "webp"}
)

// requested is what the upload itself asked for in its X-Vectr-* headers. Expires is "never" or
// a valid duration; Domain is a normalized origin not yet checked against the list.
type requested struct {
	store.UploaderSettings
	Password, Application string
}

// first is the first non-zero value, or the zero value.
func first[T comparable](vs ...T) T {
	var zero T
	for _, v := range vs {
		if v != zero {
			return v
		}
	}
	return zero
}

// mergeOptions applies the resolution order to everything but the domain. The server's default
// expiration applies only when no layer set an expiry ("never" counts as set).
func mergeOptions(req requested, up store.UploaderSettings, user store.UploadDefaults, st store.ServerSettings) UploadOptions {
	o := UploadOptions{
		NameFormat:  first(req.NameFormat, up.NameFormat, user.NameFormat, st.NameFormat),
		Convert:     first(req.Convert, up.Convert, user.Convert, st.Convert),
		KeepName:    *first(req.KeepName, up.KeepName, user.KeepName, new(false)),
		MaxViews:    first(req.MaxViews, up.MaxViews),
		Password:    req.Password,
		Application: req.Application,
	}
	if o.Password == "" {
		o.PasswordHash = up.PasswordHash // already hashed when the uploader was saved
	}
	if exp := first(req.Expires, up.Expires, st.DefaultExpiration); exp != "" && exp != "never" {
		if d, ok := parseExpires(exp); ok { // saved values were checked when saved
			o.Expires = &d
		}
	}
	return o
}

// resolveOptions is the options of the upload r under the server settings st, with Domain set
// to the origin its link uses. msg is the 400 text for a bad header; err a failed lookup.
func (s *server) resolveOptions(r *http.Request, st store.ServerSettings) (o UploadOptions, msg string, err error) {
	req, msg := parseOptions(r.Header)
	if msg != "" {
		return o, msg, nil
	}
	ctx, user := r.Context(), userFrom(r)
	up, token := uploaderFrom(r)
	prefs, err := s.Store.UploadPrefs(ctx, user.ID)
	if err != nil {
		return o, "", err
	}
	defaults := prefs.Manual
	if token {
		defaults = prefs.App
	}
	o = mergeOptions(req, up.Settings, defaults, st)
	if req.Domain != "" {
		o.Domain, err = s.linkBase(ctx, user, req.Domain)
		if errors.Is(err, store.ErrInvalidDomain) {
			return o, "X-Vectr-Domain is not valid.", nil
		}
	} else {
		o.Domain, err = s.savedLinkBase(ctx, user, up.Settings.Domain)
	}
	return o, "", err
}

// uploadOptions is resolveOptions for an upload handler; on false the refusal is written.
func (s *server) uploadOptions(w http.ResponseWriter, r *http.Request, st store.ServerSettings) (UploadOptions, bool) {
	o, msg, err := s.resolveOptions(r, st)
	if msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return o, false
	}
	if err != nil {
		s.saveFailed(w, "resolve upload options", err)
		return o, false
	}
	return o, true
}

func validDefaults(d store.UploadDefaults) bool {
	return (d.NameFormat == "" || slices.Contains(nameFormats, d.NameFormat)) &&
		(d.Convert == "" || slices.Contains(convertTargets, d.Convert))
}

func (s *server) getUploadDefaults(w http.ResponseWriter, r *http.Request) {
	p, err := s.Store.UploadPrefs(r.Context(), userFrom(r).ID)
	if err != nil {
		s.Logger.Printf("read upload defaults: %v", err)
		writeError(w, http.StatusInternalServerError, "Something went wrong.")
		return
	}
	writeJSON(w, http.StatusOK, p)
}

// putUploadDefaults replaces both sets of defaults; an absent field means the server default.
// The body must be exactly one JSON object with known fields.
func (s *server) putUploadDefaults(w http.ResponseWriter, r *http.Request) {
	var p *store.UploadPrefs
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16))
	d.DisallowUnknownFields()
	if d.Decode(&p) != nil || p == nil || d.Decode(new(any)) != io.EOF || !validDefaults(p.App) || !validDefaults(p.Manual) {
		writeError(w, http.StatusBadRequest, "Those upload defaults are not valid.")
		return
	}
	if err := s.Store.SetUploadPrefs(r.Context(), userFrom(r).ID, *p); err != nil {
		s.Logger.Printf("save upload defaults: %v", err)
		writeError(w, http.StatusInternalServerError, "Something went wrong.")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
