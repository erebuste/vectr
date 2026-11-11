package httpapi

import (
	"context"
	"net/netip"
	"regexp"
	"slices"
	"strings"

	"github.com/tagged/vectr/internal/store"
)

// cachedSettings serializes cache fills with PUT invalidation, so an old fill
// cannot overwrite a newer settings version. Callers own the returned slices.
func (s *server) cachedSettings(ctx context.Context) (store.ServerSettings, error) {
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	if s.settingsCache == nil {
		settings, err := s.Store.ServerSettings(ctx)
		if err != nil {
			return store.ServerSettings{}, err
		}
		s.settingsCache = &settings
	}
	settings := *s.settingsCache
	settings.DisabledExt = slices.Clone(settings.DisabledExt)
	settings.RateLimit.AllowList = slices.Clone(settings.RateLimit.AllowList)
	settings.RetiredRoutes = slices.Clone(settings.RetiredRoutes)
	return settings, nil
}

// settings returns a zero snapshot on read failure; upload handlers must reject
// a nonpositive MaxUploadBytes rather than silently using permissive defaults.
func (s *server) settings(ctx context.Context) store.ServerSettings {
	settings, err := s.cachedSettings(ctx)
	if err != nil {
		s.Logger.Printf("read server settings: %v", err)
		// Do not permit uploads with an unknown size limit. Failed reads are not
		// cached, so a subsequent request can recover when the database returns.
		return store.ServerSettings{}
	}
	return settings
}

var (
	serverRoutePattern = regexp.MustCompile(`^/[a-z0-9-]{1,32}$`)
	datePattern        = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
	extensionPattern   = regexp.MustCompile(`^\.?[A-Za-z0-9][A-Za-z0-9._-]*$`)
)

// reservedRoutes are Vectr's own paths and the panel's pages; the file route may not use them.
var reservedRoutes = []string{"/api", "/raw", "/assets", "/healthz", "/login", "/register", "/files",
	"/upload", "/stats", "/settings", "/admin", "/exports", "/uploaders"}

func validateServerSettings(in store.ServerSettings) string {
	if !serverRoutePattern.MatchString(in.Route) {
		return "Route must be / followed by 1 to 32 lowercase letters, digits or hyphens."
	}
	if slices.Contains(reservedRoutes, in.Route) {
		return "Route " + in.Route + " is used by Vectr itself."
	}
	if in.RandomLength < 4 || in.RandomLength > 32 {
		return "Random name length must be between 4 and 32."
	}
	if in.MaxUploadBytes < 1 {
		return "Maximum upload bytes must be at least 1."
	}
	for _, ext := range in.DisabledExt {
		if !extensionPattern.MatchString(ext) {
			return "Disabled extensions must contain only letters, digits, dots, underscores or hyphens."
		}
	}
	if in.DefaultExpiration != "" {
		if _, ok := parseExpires(in.DefaultExpiration); !ok {
			return "Default expiration is not a valid duration."
		}
	}
	switch in.NameFormat {
	case "random", "date", "filename", "gfycat":
	default:
		return "Name format must be random, date, filename or gfycat."
	}
	if !datePattern.MatchString(in.DatePattern) {
		return "Date pattern must contain only letters, digits, dots, underscores or hyphens."
	}
	if len(in.DatePattern) > 64 {
		return "Date pattern must be at most 64 characters."
	}
	if !dateTokens.MatchString(in.DatePattern) {
		return "Date pattern must contain at least one of YYYY, MM, DD, HH, mm or ss."
	}
	if strings.HasPrefix(in.DatePattern, ".") || strings.HasSuffix(in.DatePattern, ".") {
		return "Date pattern must not start or end with a dot."
	}
	if in.WordCount < 1 || in.WordCount > 5 {
		return "Word count must be between 1 and 5."
	}
	switch in.WordSeparator {
	case "", "-", "_", ".":
	default:
		return "Word separator must be empty, a hyphen, an underscore or a dot."
	}
	switch in.Convert {
	case "off", "png", "jpg", "webp":
	default:
		return "Conversion target must be off, png, jpg or webp."
	}
	if in.RateLimit.Max < 1 || in.RateLimit.WindowSeconds < 1 || in.RateLimit.GuessMax < 1 {
		return "Rate limits and window seconds must be at least 1."
	}
	for _, entry := range in.RateLimit.AllowList {
		if _, err := netip.ParseAddr(entry); err != nil {
			if _, err := netip.ParsePrefix(entry); err != nil {
				return "Allow-list entries must be IP addresses or CIDR ranges."
			}
		}
	}
	return ""
}
