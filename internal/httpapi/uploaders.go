package httpapi

import (
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/tagged/vectr/internal/store"
)

// uploaderSettingsJSON is UploaderSettings on the wire: a password arrives in plain text
// (absent keeps the current one on edit, "" removes it) and only hasPassword goes out.
type uploaderSettingsJSON struct {
	NameFormat  string  `json:"nameFormat,omitempty"`
	Convert     string  `json:"convert,omitempty"`
	Domain      string  `json:"domain,omitempty"`
	Expires     string  `json:"expires,omitempty"`
	KeepName    *bool   `json:"keepName,omitempty"`
	MaxViews    *int    `json:"maxViews,omitempty"`
	Password    *string `json:"password,omitempty"`
	HasPassword bool    `json:"hasPassword"`
}

type uploaderJSON struct {
	ID         int64                `json:"id"`
	Name       string               `json:"name"`
	Settings   uploaderSettingsJSON `json:"settings"`
	CreatedAt  time.Time            `json:"createdAt"`
	LastUsedAt *time.Time           `json:"lastUsedAt"`
}

func toUploaderJSON(u store.Uploader) uploaderJSON {
	st := u.Settings
	return uploaderJSON{ID: u.ID, Name: u.Name, CreatedAt: u.CreatedAt, LastUsedAt: u.LastUsedAt,
		Settings: uploaderSettingsJSON{NameFormat: st.NameFormat, Convert: st.Convert, Domain: st.Domain,
			Expires: st.Expires, KeepName: st.KeepName, MaxViews: st.MaxViews, HasPassword: st.PasswordHash != ""}}
}

func (s *server) uploaderFailed(w http.ResponseWriter, operation string, err error) {
	s.Logger.Printf("%s uploader: %v", operation, err)
	writeError(w, http.StatusInternalServerError, "Something went wrong.")
}

// decodeUploader reads {name, settings}, validates them and returns how they change an
// uploader. create requires a name; settings, when sent, replace all settings but the password
// unless one is sent.
func (s *server) decodeUploader(w http.ResponseWriter, r *http.Request, create bool) (func(*store.Uploader), bool) {
	var in struct {
		Name     *string               `json:"name"`
		Settings *uploaderSettingsJSON `json:"settings"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&in) != nil {
		writeError(w, http.StatusBadRequest, "Bad request.")
		return nil, false
	}
	if in.Name != nil {
		*in.Name = strings.TrimSpace(*in.Name)
	}
	if (in.Name == nil && create) || (in.Name != nil && (*in.Name == "" || utf8.RuneCountInString(*in.Name) > 64)) {
		writeError(w, http.StatusBadRequest, "Name must be 1 to 64 characters.")
		return nil, false
	}
	var hash string
	if st := in.Settings; st != nil {
		msg, err := s.checkUploaderSettings(r, st)
		if err != nil {
			s.uploaderFailed(w, "read domains for", err)
			return nil, false
		}
		if msg != "" {
			writeError(w, http.StatusBadRequest, msg)
			return nil, false
		}
		if st.Password != nil && *st.Password != "" {
			var err error
			if hash, err = HashPassword(*st.Password); err != nil {
				s.uploaderFailed(w, "hash password for", err)
				return nil, false
			}
		}
	}
	return func(u *store.Uploader) {
		if in.Name != nil {
			u.Name = *in.Name
		}
		if st := in.Settings; st != nil {
			keep := u.Settings.PasswordHash
			u.Settings = store.UploaderSettings{NameFormat: st.NameFormat, Convert: st.Convert, Domain: st.Domain,
				Expires: st.Expires, KeepName: st.KeepName, MaxViews: st.MaxViews, PasswordHash: keep}
			if st.Password != nil {
				u.Settings.PasswordHash = hash
			}
		}
	}, true
}

// checkUploaderSettings returns the refusal text for a bad value and normalizes the domain in
// place; err is set only when the domains could not be read.
func (s *server) checkUploaderSettings(r *http.Request, st *uploaderSettingsJSON) (string, error) {
	switch st.NameFormat {
	case "", "random", "date", "filename", "gfycat":
	default:
		return "Name format must be random, date, filename or gfycat.", nil
	}
	switch st.Convert {
	case "", "off", "png", "jpg", "webp":
	default:
		return "Convert must be off, png, jpg or webp.", nil
	}
	if st.Expires != "" && st.Expires != "never" {
		if _, ok := parseExpires(st.Expires); !ok {
			return "Expiry must be never or a duration such as 7d or 12h.", nil
		}
	}
	if st.MaxViews != nil && (*st.MaxViews < 1 || *st.MaxViews > math.MaxInt32) {
		return "Max views must be at least 1.", nil
	}
	if st.Domain == "" {
		return "", nil
	}
	const notListed = "Domain must be one of this server's domains."
	origin, err := store.NormalizeOrigin(st.Domain)
	if err != nil {
		return notListed, nil
	}
	domains, err := s.Store.Domains(r.Context())
	if err != nil {
		return "", err
	}
	for _, d := range domains {
		if d.Origin == origin {
			st.Domain = origin
			return "", nil
		}
	}
	return notListed, nil
}

func (s *server) listUploaders(w http.ResponseWriter, r *http.Request) {
	ups, err := s.Store.ListUploaders(r.Context(), userFrom(r).ID)
	if err != nil {
		s.uploaderFailed(w, "list", err)
		return
	}
	out := make([]uploaderJSON, len(ups))
	for i, u := range ups {
		out[i] = toUploaderJSON(u)
	}
	writeJSON(w, http.StatusOK, out)
}

// createUploader replies with the new uploader and its token, shown only this once.
func (s *server) createUploader(w http.ResponseWriter, r *http.Request) {
	change, ok := s.decodeUploader(w, r, true)
	if !ok {
		return
	}
	var u store.Uploader
	change(&u)
	u, token, err := s.Store.CreateUploader(r.Context(), userFrom(r).ID, u.Name, u.Settings)
	if err != nil {
		s.uploaderFailed(w, "create", err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"uploader": toUploaderJSON(u), "token": token})
}

// uploaderID is the {id} path value; another user's uploader is simply not found.
func uploaderID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 1 {
		writeError(w, http.StatusNotFound, "Uploader not found.")
		return 0, false
	}
	return id, true
}

func (s *server) updateUploader(w http.ResponseWriter, r *http.Request) {
	id, ok := uploaderID(w, r)
	if !ok {
		return
	}
	change, ok := s.decodeUploader(w, r, false)
	if !ok {
		return
	}
	u, err := s.Store.UpdateUploader(r.Context(), userFrom(r).ID, id, change)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "Uploader not found.")
		return
	}
	if err != nil {
		s.uploaderFailed(w, "update", err)
		return
	}
	writeJSON(w, http.StatusOK, toUploaderJSON(u))
}

// deleteUploader stops its token at once.
func (s *server) deleteUploader(w http.ResponseWriter, r *http.Request) {
	id, ok := uploaderID(w, r)
	if !ok {
		return
	}
	err := s.Store.DeleteUploader(r.Context(), userFrom(r).ID, id)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "Uploader not found.")
		return
	}
	if err != nil {
		s.uploaderFailed(w, "delete", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// uploaderInfo is what GET /api/uploader tells the uploader app about its token: the values an
// upload with no X-Vectr-* headers would get. Never UploaderSettings itself (PasswordHash).
type uploaderInfo struct {
	Name     string   `json:"name"`
	Domains  []string `json:"domains"`
	Domain   string   `json:"domain"`
	Settings struct {
		Expires           string `json:"expires"`
		MaxViews          *int   `json:"maxViews"`
		NameFormat        string `json:"nameFormat"`
		Convert           string `json:"convert"`
		KeepName          bool   `json:"keepName"`
		PasswordProtected bool   `json:"passwordProtected"`
	} `json:"settings"`
}

// getUploader serves GET /api/uploader; token only, so a session (no uploader) is refused.
func (s *server) getUploader(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	up, ok := uploaderFrom(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, "Upload token is missing or wrong.")
		return
	}
	st := s.settings(r.Context())
	if st.MaxUploadBytes < 1 { // settings read failed
		writeError(w, http.StatusInternalServerError, "Something went wrong.")
		return
	}
	bare := r.Clone(r.Context())
	bare.Header = http.Header{}
	o, _, err := s.resolveOptions(bare, st)
	var domains []store.Domain
	if err == nil {
		domains, err = s.Store.Domains(r.Context())
	}
	if err != nil {
		s.Logger.Printf("uploader info: %v", err)
		writeError(w, http.StatusInternalServerError, "Something went wrong.")
		return
	}
	out := uploaderInfo{Name: up.Name, Domains: []string{}, Domain: o.Domain}
	for _, d := range domains {
		out.Domains = append(out.Domains, d.Origin)
	}
	out.Settings.Expires = "never"
	if o.Expires != nil {
		out.Settings.Expires = first(up.Settings.Expires, st.DefaultExpiration) // the form it was saved in
	}
	out.Settings.MaxViews, out.Settings.NameFormat, out.Settings.Convert = o.MaxViews, o.NameFormat, o.Convert
	out.Settings.KeepName, out.Settings.PasswordProtected = o.KeepName, o.PasswordHash != ""
	writeJSON(w, http.StatusOK, out)
}
