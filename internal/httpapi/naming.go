package httpapi

import (
	"math/rand/v2"
	"regexp"
	"strings"
	"time"

	"github.com/tagged/vectr/internal/store"
)

// Name formats (spec §3). Every name is link-safe: [A-Za-z0-9._-] plus the extension.

var (
	stemRe      = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
	dashesRe    = regexp.MustCompile(`-{2,}`)
	dateLayouts = map[string]string{"YYYY": "2006", "MM": "01", "DD": "02", "HH": "15", "mm": "04", "ss": "05"}
	dateTokens  = regexp.MustCompile(`YYYY|MM|DD|HH|mm|ss`)
)

// gfycatPicks is how many fresh Gfycat names are tried before a clash adds "-" and 4 random
// characters, so a small word list (one adjective) can't run out of tries and fail an upload.
const gfycatPicks = 5

// candidateName is the name to try on attempt try (0 first) for an upload in format (""
// is random: split uploads started before name formats existed). Random picks anew on each
// try, Gfycat for its first gfycatPicks tries; date and filename (and Gfycat after that) add
// "-" and 4 random characters after the first.
// A name that is not a safe file name falls back to random, so naming never fails an upload.
func (s *server) candidateName(format, original, ext string, try int, st store.ServerSettings) string {
	name := s.formatName(format, original, ext, try, st)
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\`) || len(name) > 200 {
		return randomName(max(st.RandomLength, 4)) + ext // not the test seam: it may be what gave the bad name
	}
	return name
}

func (s *server) formatName(format, original, ext string, try int, st store.ServerSettings) string {
	var stem string
	switch format {
	case "gfycat":
		stem = s.gfycatStem(st)
		if try < gfycatPicks { // pick again first; after that, the date/file-name clash rule
			return stem + ext
		}
		return stem + "-" + randomName(4) + ext
	case "date":
		stem = formatDate(s.Now(), st.DatePattern)
	case "filename":
		var ok bool
		if stem, ok = fileNameStem(original); !ok {
			return s.randomStem(st) + ext
		}
	default:
		return s.randomStem(st) + ext
	}
	if try > 0 {
		stem += "-" + randomName(4)
	}
	return stem + ext
}

// randomStem is Deps.NewName when a test set it, else RandomLength random characters.
func (s *server) randomStem(st store.ServerSettings) string {
	if s.NewName != nil {
		return s.NewName()
	}
	return randomName(st.RandomLength)
}

// gfycatStem is Deps.NewName when a test set it, else WordCount adjectives and an animal.
func (s *server) gfycatStem(st store.ServerSettings) string {
	if s.NewName != nil {
		return s.NewName()
	}
	return gfycatName(st.WordCount, st.WordSeparator)
}

// fileNameStem is original without its extension, made link-safe: spaces become "-", runs
// of "-" collapse, "-_." are trimmed from both ends, and it is cut to 64 bytes. ok is false
// when anything outside [A-Za-z0-9._-] remains (no transliteration) or nothing is left.
func fileNameStem(original string) (string, bool) {
	stem := original
	if ext := fileExt(original); ext != "" {
		stem = stem[:len(stem)-len(ext)]
	}
	stem = strings.ReplaceAll(stem, " ", "-")
	if !stemRe.MatchString(stem) {
		return "", false
	}
	stem = strings.Trim(dashesRe.ReplaceAllString(stem, "-"), "-_.")
	if len(stem) > 64 {
		stem = strings.Trim(stem[:64], "-_.") // ASCII only, so a byte cut is a character cut
	}
	return stem, stem != ""
}

// formatDate is t in the server's zone (TZ) with the tokens YYYY MM DD HH mm ss replaced;
// other characters are kept as they are (the settings allow only [A-Za-z0-9._-]), which is
// why each token is formatted alone rather than the pattern as one Go layout.
func formatDate(t time.Time, pattern string) string {
	t = t.In(time.Local)
	return dateTokens.ReplaceAllStringFunc(pattern, func(tok string) string {
		return t.Format(dateLayouts[tok])
	})
}

// gfycatName is n distinct adjectives and an animal joined by sep; an empty sep gives
// CamelCase. n is 1–5 (server settings).
func gfycatName(n int, sep string) string {
	words := make([]string, 0, n+1)
	for _, i := range rand.Perm(len(adjectives))[:n] {
		words = append(words, adjectives[i])
	}
	words = append(words, animals[rand.IntN(len(animals))])
	if sep == "" {
		for i, w := range words {
			words[i] = strings.ToUpper(w[:1]) + w[1:]
		}
	}
	return strings.Join(words, sep)
}
