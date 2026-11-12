package httpapi

import (
	"mime"
	"strings"
	"testing"
)

func TestContentDisposition(t *testing.T) {
	for _, name := range []string{"plain.txt", "evil\r\nSet-Cookie: x=1.png", "tab\there\x00\x1f\x7f.bin", `q"uo\te.txt`, "снимок.png"} {
		got := contentDisposition("attachment", name)
		if strings.ContainsAny(got, "\r\n") {
			t.Fatalf("%q -> %q holds CR/LF", name, got)
		}
		d, params, err := mime.ParseMediaType(got)
		if err != nil || d != "attachment" || params["filename"] != name {
			t.Fatalf("%q -> %q parses to %q %v %v", name, got, d, params, err)
		}
	}
	if got := contentDisposition("inline", ""); got != "inline" { // no name: bare disposition
		t.Fatalf("empty name -> %q, want inline", got)
	}
}

func TestLimitKeyGroupsIPv6(t *testing.T) {
	for in, want := range map[string]string{
		"2001:db8::1": "2001:db8::/64", "2001:db8::ffff:1": "2001:db8::/64", "fe80::1%eth0": "fe80::/64",
		"::ffff:192.0.2.1": "192.0.2.1", "192.0.2.1": "192.0.2.1", "junk": "junk",
	} {
		if got := limitKey(in); got != want {
			t.Errorf("limitKey(%q) = %q, want %q", in, got, want)
		}
	}
}
