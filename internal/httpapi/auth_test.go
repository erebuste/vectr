package httpapi_test

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"github.com/tagged/vectr/internal/httpapi"
	"io"
	"log"
	"net"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tagged/vectr/internal/testutil"
)

func postJSON(t *testing.T, c *http.Client, url, body string) *http.Response {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, url, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Requested-With", "vectr")
	res, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { res.Body.Close() })
	return res
}

func decode(t *testing.T, res *http.Response) map[string]any {
	t.Helper()
	var m map[string]any
	b, _ := io.ReadAll(res.Body)
	if len(b) > 0 {
		if err := json.Unmarshal(b, &m); err != nil {
			t.Fatalf("body %q: %v", b, err)
		}
	}
	return m
}

func get(t *testing.T, c *http.Client, url string) *http.Response {
	t.Helper()
	res, err := c.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { res.Body.Close() })
	return res
}

func TestLoginSetsSessionAndMeWorks(t *testing.T) {
	env := testutil.New(t)
	res := postJSON(t, env.Client, env.URL+"/api/login", `{"username":"admin","password":"admin-password"}`)
	if res.StatusCode != 200 {
		t.Fatalf("login status %d", res.StatusCode)
	}
	if m := decode(t, res); m["username"] != "admin" || m["role"] != "admin" {
		t.Fatalf("login body %v", m)
	}
	me := get(t, env.Login(t, "admin", "admin-password"), env.URL+"/api/me")
	if me.StatusCode != 200 {
		t.Fatalf("me status %d", me.StatusCode)
	}
	if m := decode(t, me); m["username"] != "admin" || m["role"] != "admin" {
		t.Fatalf("me body %v", m)
	}
}

func TestLoginWrongPassword(t *testing.T) {
	env := testutil.New(t)
	for _, body := range []string{
		`{"username":"admin","password":"nope-nope"}`,
		`{"username":"ghost","password":"nope-nope"}`,
	} {
		res := postJSON(t, env.Client, env.URL+"/api/login", body)
		if res.StatusCode != 401 {
			t.Fatalf("%s: status %d", body, res.StatusCode)
		}
		if m := decode(t, res); m["error"] != "Wrong username or password." {
			t.Fatalf("%s: body %v", body, m)
		}
	}
}

func TestMeWithoutSession(t *testing.T) {
	env := testutil.New(t)
	if res := env.Get(t, "/api/me", nil); res.StatusCode != 401 {
		t.Fatalf("status %d", res.StatusCode)
	}
}

func TestLogoutEndsSession(t *testing.T) {
	env := testutil.New(t)
	c := env.Login(t, "admin", "admin-password")
	if res := postJSON(t, c, env.URL+"/api/logout", ""); res.StatusCode != 204 {
		t.Fatalf("logout status %d", res.StatusCode)
	}
	if res := get(t, c, env.URL+"/api/me"); res.StatusCode != 401 {
		t.Fatalf("me after logout: %d", res.StatusCode)
	}
}

func TestPostWithoutHeaderIsRefused(t *testing.T) {
	env := testutil.New(t)
	res := postJSON(t, env.Client, env.URL+"/api/login", `{"username":"admin","password":"admin-password"}`)
	var cookie *http.Cookie
	for _, c := range res.Cookies() {
		if c.Name == "vectr_session" {
			cookie = c
		}
	}
	if cookie == nil {
		t.Fatal("no session cookie")
	}
	req, _ := http.NewRequest(http.MethodPost, env.URL+"/api/logout", nil)
	req.AddCookie(cookie)
	out, err := env.Client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer out.Body.Close()
	if out.StatusCode != 403 {
		t.Fatalf("status %d", out.StatusCode)
	}
	// the same request with the header goes through
	req.Header.Set("X-Requested-With", "vectr")
	ok, err := env.Client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer ok.Body.Close()
	if ok.StatusCode != 204 {
		t.Fatalf("with header: status %d", ok.StatusCode)
	}
}

func TestThrottleAfterFiveFailures(t *testing.T) {
	env := testutil.New(t)
	for i := 0; i < 5; i++ {
		if res := postJSON(t, env.Client, env.URL+"/api/login", `{"username":"admin","password":"wrong-wrong"}`); res.StatusCode != 401 {
			t.Fatalf("attempt %d: status %d", i, res.StatusCode)
		}
	}
	good := `{"username":"admin","password":"admin-password"}`
	res := postJSON(t, env.Client, env.URL+"/api/login", good)
	if res.StatusCode != 429 {
		t.Fatalf("status %d", res.StatusCode)
	}
	if m := decode(t, res); m["error"] != "Too many attempts. Try again in 1 minutes." {
		t.Fatalf("body %v", m)
	}
	env.Clock.Advance(61 * time.Second)
	if res := postJSON(t, env.Client, env.URL+"/api/login", good); res.StatusCode != 200 {
		t.Fatalf("after wait: status %d", res.StatusCode)
	}
}

func TestChangePassword(t *testing.T) {
	env := testutil.New(t)
	c := env.Login(t, "admin", "admin-password")
	if res := postJSON(t, c, env.URL+"/api/me/password", `{"current":"wrong-wrong","new":"brand-new-pass"}`); res.StatusCode != 400 {
		t.Fatalf("wrong current: %d", res.StatusCode)
	}
	if res := postJSON(t, c, env.URL+"/api/me/password", `{"current":"admin-password","new":"short"}`); res.StatusCode != 400 {
		t.Fatalf("short new: %d", res.StatusCode)
	}
	if res := postJSON(t, c, env.URL+"/api/me/password", `{"current":"admin-password","new":"brand-new-pass"}`); res.StatusCode != 204 {
		t.Fatalf("change: %d", res.StatusCode)
	}
	if res := postJSON(t, env.Client, env.URL+"/api/login", `{"username":"admin","password":"admin-password"}`); res.StatusCode != 401 {
		t.Fatalf("old password: %d", res.StatusCode)
	}
	if res := postJSON(t, env.Client, env.URL+"/api/login", `{"username":"admin","password":"brand-new-pass"}`); res.StatusCode != 200 {
		t.Fatalf("new password: %d", res.StatusCode)
	}
}

func TestSessionCookieFlags(t *testing.T) {
	env := testutil.New(t)
	res := postJSON(t, env.Client, env.URL+"/api/login", `{"username":"admin","password":"admin-password"}`)
	for _, c := range res.Cookies() {
		if c.Name == "vectr_session" {
			if !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode || c.MaxAge != 30*24*3600 {
				t.Fatalf("cookie %+v", c)
			}
			return
		}
	}
	t.Fatal("no session cookie")
}

func TestSessionExpires(t *testing.T) {
	env := testutil.New(t)
	c := env.Login(t, "admin", "admin-password")
	env.Clock.Advance(31 * 24 * time.Hour)
	if res := get(t, c, env.URL+"/api/me"); res.StatusCode != 401 {
		t.Fatalf("status %d", res.StatusCode)
	}
}

func TestLoginRequiresHeader(t *testing.T) {
	env := testutil.New(t)
	req, _ := http.NewRequest(http.MethodPost, env.URL+"/api/login", strings.NewReader(`{"username":"admin","password":"admin-password"}`))
	res, err := env.Client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != 403 {
		t.Fatalf("status %d", res.StatusCode)
	}
}

func TestParallelWrongLoginsAreLimited(t *testing.T) {
	env := testutil.New(t)
	var mu sync.Mutex
	codes := map[int]int{}
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res := postJSON(t, env.Client, env.URL+"/api/login", `{"username":"admin","password":"wrong-wrong"}`)
			mu.Lock()
			codes[res.StatusCode]++
			mu.Unlock()
		}()
	}
	wg.Wait()
	if codes[401] > 5 || codes[401]+codes[429] != 20 {
		t.Fatalf("codes %v", codes)
	}
}

func TestInvalidUsernameIsGeneric401(t *testing.T) {
	env := testutil.New(t)
	res := postJSON(t, env.Client, env.URL+"/api/login", `{"username":"a b","password":"whatever-1"}`)
	if res.StatusCode != 401 || decode(t, res)["error"] != "Wrong username or password." {
		t.Fatalf("status %d", res.StatusCode)
	}
}

// loginWithXFF posts a wrong password with the given X-Forwarded-For and returns the status.
func loginWithXFF(t *testing.T, env *testutil.Env, xff string) int {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, env.URL+"/api/login", strings.NewReader(`{"username":"admin","password":"wrong-wrong"}`))
	req.Header.Set("X-Requested-With", "vectr")
	req.Header.Set("X-Forwarded-For", xff)
	res, err := env.Client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	return res.StatusCode
}

func TestTrustedProxyUsesRightmostUntrustedEntry(t *testing.T) {
	_, loop, _ := net.ParseCIDR("127.0.0.0/8")
	env := testutil.New(t, func(d *httpapi.Deps) { d.Config.TrustedProxies = []*net.IPNet{loop} })
	for i := 0; i < 5; i++ { // spoofed left entries differ; the real client (right of them) is the same
		if c := loginWithXFF(t, env, "198.51.100."+string(rune('1'+i))+", 203.0.113.7, 127.0.0.1"); c != 401 {
			t.Fatalf("attempt %d: %d", i, c)
		}
	}
	if c := loginWithXFF(t, env, "198.51.100.99, 203.0.113.7"); c != 429 {
		t.Fatalf("same real client, new spoof: %d", c)
	}
	if c := loginWithXFF(t, env, "203.0.113.8"); c != 401 {
		t.Fatalf("different client should be free: %d", c)
	}
}

func TestUntrustedPeerForwardedForIgnored(t *testing.T) {
	env := testutil.New(t) // no trusted proxies: the loopback peer is not trusted
	for i := 0; i < 5; i++ {
		if c := loginWithXFF(t, env, "198.51.100."+string(rune('1'+i))); c != 401 {
			t.Fatalf("attempt %d: %d", i, c)
		}
	}
	if c := loginWithXFF(t, env, "198.51.100.99"); c != 429 {
		t.Fatalf("got %d, want 429", c)
	}
}

func TestLogoutFailureKeepsSession(t *testing.T) {
	env := testutil.New(t, func(d *httpapi.Deps) { d.Logger = log.New(io.Discard, "", 0) })
	c := env.Login(t, "admin", "admin-password")
	_, err := env.Store.Pool.Exec(context.Background(), `
		CREATE FUNCTION refuse() RETURNS trigger AS $$ BEGIN RAISE EXCEPTION 'no'; END $$ LANGUAGE plpgsql;
		CREATE TRIGGER no_delete BEFORE DELETE ON sessions FOR EACH ROW EXECUTE FUNCTION refuse();`)
	if err != nil {
		t.Fatal(err)
	}
	res := postJSON(t, c, env.URL+"/api/logout", "")
	if res.StatusCode != 500 || decode(t, res)["error"] == nil {
		t.Fatalf("status %d", res.StatusCode)
	}
	if len(res.Cookies()) != 0 {
		t.Fatalf("cookie was touched: %v", res.Cookies())
	}
	if get(t, c, env.URL+"/api/me").StatusCode != 200 {
		t.Fatal("session should still work")
	}
}

func TestChangePasswordEndsOtherSessions(t *testing.T) {
	env := testutil.New(t)
	a := env.Login(t, "admin", "admin-password")
	b := env.Login(t, "admin", "admin-password")
	if res := postJSON(t, a, env.URL+"/api/me/password", `{"current":"admin-password","new":"brand-new-pass"}`); res.StatusCode != 204 {
		t.Fatalf("change: %d", res.StatusCode)
	}
	if get(t, a, env.URL+"/api/me").StatusCode != 200 {
		t.Fatal("current session should survive")
	}
	if get(t, b, env.URL+"/api/me").StatusCode != 401 {
		t.Fatal("other session should be gone")
	}
}

func TestChangePasswordRollsBackWhenSessionDeleteFails(t *testing.T) {
	env := testutil.New(t, func(d *httpapi.Deps) { d.Logger = log.New(io.Discard, "", 0) })
	a := env.Login(t, "admin", "admin-password")
	env.Login(t, "admin", "admin-password") // a second session, so the DELETE has a row to hit
	_, err := env.Store.Pool.Exec(context.Background(), `
		CREATE FUNCTION refuse() RETURNS trigger AS $$ BEGIN RAISE EXCEPTION 'no'; END $$ LANGUAGE plpgsql;
		CREATE TRIGGER no_delete BEFORE DELETE ON sessions FOR EACH ROW EXECUTE FUNCTION refuse();`)
	if err != nil {
		t.Fatal(err)
	}
	if res := postJSON(t, a, env.URL+"/api/me/password", `{"current":"admin-password","new":"brand-new-pass"}`); res.StatusCode != 500 {
		t.Fatalf("change: %d", res.StatusCode)
	}
	if res := postJSON(t, env.Client, env.URL+"/api/login", `{"username":"admin","password":"admin-password"}`); res.StatusCode != 200 {
		t.Fatalf("old password should still work: %d", res.StatusCode)
	}
}

// fullHashSlots is a password-hashing gate with its only slot taken.
func fullHashSlots(d *httpapi.Deps) {
	d.HashSlots = make(chan struct{}, 1)
	d.HashSlots <- struct{}{}
}

func TestLoginRefusedWhenHashingIsBusy(t *testing.T) {
	env := testutil.New(t, fullHashSlots)
	res := postJSON(t, env.Client, env.URL+"/api/login", `{"username":"nobody-here","password":"whatever-1"}`)
	if res.StatusCode != 429 || decode(t, res)["error"] != "Too many sign-in attempts. Try again in a moment." {
		t.Fatalf("status %d", res.StatusCode)
	}
}

func TestRegisterChecksInviteBeforeHashing(t *testing.T) {
	env := testutil.New(t, fullHashSlots)
	res := postJSON(t, env.Client, env.URL+"/api/register", `{"code":"no-such-code","username":"someone","password":"register-password"}`)
	if res.StatusCode != 400 || decode(t, res)["error"] != "This invite is not valid any more." {
		t.Fatalf("status %d", res.StatusCode)
	}
}

func TestLoginFailuresLimitedPerIPAcrossUsernames(t *testing.T) {
	env := testutil.New(t)
	for i := 0; i < 20; i++ {
		body := `{"username":"guess-` + string(rune('a'+i)) + `","password":"wrong-wrong"}`
		if res := postJSON(t, env.Client, env.URL+"/api/login", body); res.StatusCode != 401 {
			t.Fatalf("attempt %d: status %d", i, res.StatusCode)
		}
	}
	if res := postJSON(t, env.Client, env.URL+"/api/login", `{"username":"guess-zz","password":"wrong-wrong"}`); res.StatusCode != 429 {
		t.Fatalf("21st username: status %d", res.StatusCode)
	}
	env.Clock.Advance(61 * time.Second)
	if res := postJSON(t, env.Client, env.URL+"/api/login", `{"username":"admin","password":"admin-password"}`); res.StatusCode != 200 {
		t.Fatalf("after a minute: status %d", res.StatusCode)
	}
}

func TestLoginThrottleGroupsIPv6By64(t *testing.T) {
	_, loop, _ := net.ParseCIDR("127.0.0.0/8")
	env := testutil.New(t, func(d *httpapi.Deps) { d.Config.TrustedProxies = []*net.IPNet{loop} })
	for i := 0; i < 5; i++ {
		if c := loginWithXFF(t, env, "2001:db8::"+string(rune('1'+i))); c != 401 {
			t.Fatalf("attempt %d: %d", i, c)
		}
	}
	if c := loginWithXFF(t, env, "2001:db8::abcd"); c != 429 {
		t.Fatalf("same /64, new address: %d", c)
	}
	if c := loginWithXFF(t, env, "2001:db8:0:1::1"); c != 401 {
		t.Fatalf("other /64 should be free: %d", c)
	}
}

func TestLoginThrottlePerAccountAcrossIPs(t *testing.T) {
	_, loop, _ := net.ParseCIDR("127.0.0.0/8")
	env := testutil.New(t, func(d *httpapi.Deps) { d.Config.TrustedProxies = []*net.IPNet{loop} })
	for i := 0; i < 10; i++ {
		if c := loginWithXFF(t, env, "198.51.100."+string(rune('1'+i))); c != 401 {
			t.Fatalf("attempt %d: %d", i, c)
		}
	}
	if c := loginWithXFF(t, env, "203.0.113.50"); c != 429 {
		t.Fatalf("new address, same account: %d", c)
	}
	env.Clock.Advance(61 * time.Second) // the account lock is short, so the owner is not locked out for long
	res := postJSON(t, env.Client, env.URL+"/api/login", `{"username":"admin","password":"admin-password"}`)
	if res.StatusCode != 200 {
		t.Fatalf("owner after the lock: %d", res.StatusCode)
	}
}

func TestChangePasswordThrottled(t *testing.T) {
	env := testutil.New(t)
	c := env.Login(t, "admin", "admin-password")
	for i := 0; i < 5; i++ {
		if res := postJSON(t, c, env.URL+"/api/me/password", `{"current":"wrong-wrong","new":"brand-new-pass"}`); res.StatusCode != 400 {
			t.Fatalf("attempt %d: %d", i, res.StatusCode)
		}
	}
	if res := postJSON(t, c, env.URL+"/api/me/password", `{"current":"admin-password","new":"brand-new-pass"}`); res.StatusCode != 429 {
		t.Fatalf("after five wrong: %d, want 429", res.StatusCode)
	}
	env.Clock.Advance(61 * time.Second)
	if res := postJSON(t, c, env.URL+"/api/me/password", `{"current":"admin-password","new":"brand-new-pass"}`); res.StatusCode != 204 {
		t.Fatalf("after the lock: %d", res.StatusCode)
	}
}

// A client that stops sending its request body is cut off after the idle timeout instead of
// holding the handler forever; a body that keeps arriving is never cut off.
func TestStalledBodyTimesOut(t *testing.T) {
	env := testutil.New(t, func(d *httpapi.Deps) { d.BodyIdleTimeout = 200 * time.Millisecond })
	host := strings.TrimPrefix(env.URL, "https://")
	conn, err := tls.Dial("tcp", host, &tls.Config{InsecureSkipVerify: true})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	fmt.Fprintf(conn, "POST /api/login HTTP/1.1\r\nHost: %s\r\nX-Requested-With: vectr\r\nContent-Type: application/json\r\nContent-Length: 100\r\n\r\n{\"user", host)
	conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	res, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatalf("no reply to a stalled body: %v", err)
	}
	res.Body.Close()
	if res.StatusCode != 400 {
		t.Fatalf("status %d", res.StatusCode)
	}
}

func TestSteadySlowBodyIsNotCutOff(t *testing.T) {
	env := testutil.New(t, func(d *httpapi.Deps) { d.BodyIdleTimeout = 200 * time.Millisecond })
	host := strings.TrimPrefix(env.URL, "https://")
	conn, err := tls.Dial("tcp", host, &tls.Config{InsecureSkipVerify: true})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	body := fmt.Sprintf("%-100s", `{"username":"admin","password":"wrong-wrong"}`)
	fmt.Fprintf(conn, "POST /api/login HTTP/1.1\r\nHost: %s\r\nX-Requested-With: vectr\r\nContent-Type: application/json\r\nContent-Length: 100\r\n\r\n", host)
	for i := 0; i < 100; i += 10 { // 1 s in all, never 200 ms without data
		conn.Write([]byte(body[i : i+10]))
		time.Sleep(100 * time.Millisecond)
	}
	conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	res, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 401 {
		t.Fatalf("status %d, want 401 (the whole body was read)", res.StatusCode)
	}
}

// A password form that is still arriving holds no hashing slot: drip-fed unlock posts cannot
// starve sign-in.
func TestSlowUnlockFormHoldsNoHashSlot(t *testing.T) {
	env := testutil.New(t, func(d *httpapi.Deps) { d.HashSlots = make(chan struct{}, 1) })
	path := upload(t, env, "shot.png", pngBytes, map[string]string{"X-Vectr-Password": "hunter22"})
	host := strings.TrimPrefix(env.URL, "https://")
	conn, err := tls.Dial("tcp", host, &tls.Config{InsecureSkipVerify: true})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	fmt.Fprintf(conn, "POST %s HTTP/1.1\r\nHost: %s\r\nContent-Type: application/x-www-form-urlencoded\r\nContent-Length: 100\r\n\r\npassword=hun", path, host)
	time.Sleep(300 * time.Millisecond) // the unlock handler is now waiting for the rest of the form
	if res := postJSON(t, env.Client, env.URL+"/api/login", `{"username":"admin","password":"admin-password"}`); res.StatusCode != 200 {
		t.Fatalf("login while an unlock form is arriving: %d", res.StatusCode)
	}
}

// rawConn opens a TLS connection to env and writes head.
func rawConn(t *testing.T, env *testutil.Env, head string) net.Conn {
	t.Helper()
	host := strings.TrimPrefix(env.URL, "https://")
	conn, err := tls.Dial("tcp", host, &tls.Config{InsecureSkipVerify: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	fmt.Fprint(conn, strings.ReplaceAll(head, "HOST", host))
	return conn
}

// A body the handler never reads (here refused for a missing token) is still bounded: net/http
// drains it after the reply, and the stalled sender is cut off rather than held forever.
func TestUnreadStalledBodyIsCutOff(t *testing.T) {
	env := testutil.New(t, func(d *httpapi.Deps) { d.BodyIdleTimeout = 200 * time.Millisecond })
	conn := rawConn(t, env, "POST /api/upload HTTP/1.1\r\nHost: HOST\r\nAuthorization: wrong\r\nContent-Length: 1000\r\n\r\nabc")
	conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	br := bufio.NewReader(conn)
	res, err := http.ReadResponse(br, nil)
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, res.Body)
	res.Body.Close()
	if res.StatusCode != 401 {
		t.Fatalf("status %d", res.StatusCode)
	}
	if _, err := br.ReadByte(); err != io.EOF {
		t.Fatalf("connection not closed after the idle timeout: %v", err)
	}
}

// Chunked bodies: one large chunk arriving steadily is never cut off (progress is measured on
// the connection, not per Read of the body); a stalled chunk is.
func TestChunkedBodyIdleTimeout(t *testing.T) {
	env := testutil.New(t, func(d *httpapi.Deps) { d.BodyIdleTimeout = 300 * time.Millisecond })
	head := "POST /api/login HTTP/1.1\r\nHost: HOST\r\nX-Requested-With: vectr\r\nContent-Type: application/json\r\nTransfer-Encoding: chunked\r\n\r\n"
	// The value comes last, so every byte must be read: one 2000-byte chunk, 100 bytes every
	// 100 ms (2 s in all).
	body := fmt.Sprintf("%2000s", `{"username":"admin","password":"wrong-wrong"}`)
	conn := rawConn(t, env, head+"7d0\r\n")
	for i := 0; i < len(body); i += 100 {
		conn.Write([]byte(body[i : i+100]))
		time.Sleep(100 * time.Millisecond)
	}
	fmt.Fprint(conn, "\r\n0\r\n\r\n")
	conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	res, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 401 {
		t.Fatalf("steady chunk: status %d, want 401 (the whole body was read)", res.StatusCode)
	}

	stalled := rawConn(t, env, head+"7d0\r\n{\"user")
	stalled.SetReadDeadline(time.Now().Add(5 * time.Second))
	res, err = http.ReadResponse(bufio.NewReader(stalled), nil)
	if err != nil {
		t.Fatalf("no reply to a stalled chunk: %v", err)
	}
	res.Body.Close()
	if res.StatusCode != 400 {
		t.Fatalf("stalled chunk: status %d", res.StatusCode)
	}
}
