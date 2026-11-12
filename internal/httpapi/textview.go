package httpapi

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"html/template"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/alecthomas/chroma/v2"
	htmlfmt "github.com/alecthomas/chroma/v2/formatters/html"
	"github.com/alecthomas/chroma/v2/lexers"
	"github.com/alecthomas/chroma/v2/styles"

	"github.com/tagged/vectr/internal/store"
)

var textPage = template.Must(template.ParseFS(templatesFS, "templates/text.html"))

// Files larger than this are shown with line numbers and no chroma colouring.
const maxHighlightedBytes = 1_048_576

// The viewer reads at most this many bytes. A larger file says so and points at Raw.
const maxViewerBytes = 4_194_304

// acceptsHTML reports whether Accept contains text/html, as a substring.
func acceptsHTML(r *http.Request) bool {
	return strings.Contains(r.Header.Get("Accept"), "text/html")
}

// serveRaw handles GET and HEAD /raw/{name}. Text is always plain; anything else redirects to the route.
func (s *server) serveRaw(w http.ResponseWriter, r *http.Request) {
	settings := s.settings(r.Context())
	if settings.MaxUploadBytes < 1 { // settings could not be read: the route is unknown
		plain(w, http.StatusInternalServerError, "Something went wrong.")
		return
	}
	// /raw reaches the same names as the file route, so it shares the link-guess limit.
	w, ok := s.limitFileRoute(w, r, settings.RateLimit)
	if !ok {
		return
	}
	f, ok := s.liveFile(w, r, r.PathValue("name"))
	if !ok {
		return
	}
	if f.Kind != "text" {
		http.Redirect(w, r, settings.Route+"/"+url.PathEscape(f.Name), http.StatusFound)
		return
	}
	s.serveBytes(w, r, f, settings.Route, r.URL.Query().Get("download") == "1")
}

func (s *server) serveText(w http.ResponseWriter, r *http.Request, f store.File, route string) {
	fh, ok := s.openCounted(w, r, f, route)
	if !ok {
		return
	}
	defer fh.Close()
	src, err := io.ReadAll(io.LimitReader(fh, maxViewerBytes))
	if err != nil {
		s.Logger.Printf("text view %s: %v", f.Name, err)
		plain(w, http.StatusInternalServerError, "Something went wrong.")
		return
	}
	s.renderText(w, r, f, src, f.Size > maxViewerBytes)
}

func (s *server) renderText(w http.ResponseWriter, r *http.Request, f store.File, src []byte, truncated bool) {
	nonce, err := newNonce()
	if err != nil {
		s.Logger.Printf("text view %s: %v", f.Name, err)
		plain(w, http.StatusInternalServerError, "Something went wrong.")
		return
	}
	code, css, lines, plainView, err := s.highlight(fileTitle(f), src)
	if err != nil {
		s.Logger.Printf("text view %s: %v", f.Name, err)
		plain(w, http.StatusInternalServerError, "Something went wrong.")
		return
	}
	rawURL := "/raw/" + url.PathEscape(f.Name)
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Vary", "Accept")
	h.Set("Content-Security-Policy",
		fmt.Sprintf("default-src 'none'; style-src 'nonce-%s'; script-src 'nonce-%s'", nonce, nonce))
	setFileCache(h, f)
	s.mirrorRawCookie(w, r, f)
	w.WriteHeader(http.StatusOK)
	err = textPage.Execute(w, struct {
		Title, Nonce, RawURL, DownloadURL string
		CSS                               template.CSS
		Plain, Truncated                  bool
		Lines                             []codeLine
		Code                              template.HTML
	}{
		Title: fileTitle(f), Nonce: nonce, CSS: css, Plain: plainView, Truncated: truncated,
		Lines: lines, Code: code, RawURL: rawURL, DownloadURL: rawURL + "?download=1",
	})
	if err != nil {
		s.Logger.Printf("text view %s: %v", f.Name, err)
	}
}

func fileTitle(f store.File) string {
	if f.OriginalName != "" {
		return f.OriginalName
	}
	return f.Name
}

type codeLine struct {
	N    int
	Text string
}

// highlight returns chroma HTML, or plain lines when no lexer matches or the bytes read
// exceed maxHighlightedBytes. The stylesheet is the github-dark class CSS either way.
func (s *server) highlight(name string, src []byte) (template.HTML, template.CSS, []codeLine, bool, error) {
	style := styles.Get("github-dark")
	formatter := htmlfmt.New(htmlfmt.WithClasses(true), htmlfmt.WithLineNumbers(true))
	var css bytes.Buffer
	if err := formatter.WriteCSS(&css, style); err != nil {
		return "", "", nil, false, err
	}
	sheet := template.CSS(css.String())
	if len(src) > maxHighlightedBytes {
		return "", sheet, plainLines(string(src)), true, nil
	}
	lexer := lexers.Match(name)
	if lexer == nil {
		return "", sheet, plainLines(string(src)), true, nil
	}
	it, err := chroma.Coalesce(lexer).Tokenise(nil, string(src))
	if err != nil {
		s.Logger.Printf("text view %s: tokenise: %v", name, err)
		return "", sheet, plainLines(string(src)), true, nil
	}
	var buf bytes.Buffer
	if err := formatter.Format(&buf, style, it); err != nil {
		return "", "", nil, false, err
	}
	return template.HTML(buf.String()), sheet, nil, false, nil
}

func plainLines(src string) []codeLine {
	var lines []codeLine
	rest := src
	n := 1
	for {
		line, after, found := strings.Cut(rest, "\n")
		if found {
			line += "\n"
		}
		lines = append(lines, codeLine{N: n, Text: line})
		n++
		if !found || after == "" {
			break
		}
		rest = after
	}
	return lines
}

func newNonce() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b[:]), nil
}
