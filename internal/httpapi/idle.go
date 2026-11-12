package httpapi

import (
	"context"
	"io"
	"net"
	"net/http"
	"sync"
	"time"
)

// Request bodies get an idle limit instead of a whole-request ReadTimeout (which would kill a
// slow multi-GB upload): while a body is being received, every byte arriving on the connection
// pushes the read deadline idle further out. Progress is measured on the connection itself,
// since one Read of a chunked body can wait on many socket reads. The server must be wired with
// IdleListener and ConnContext (cmd/vectr and testutil do); without them bodies have no limit.
// HTTP/1 only: Vectr serves plain HTTP/1.1 behind its proxy.

// IdleListener wraps each accepted connection so request bodies can be given an idle limit.
func IdleListener(ln net.Listener) net.Listener { return idleListener{ln} }

type idleListener struct{ net.Listener }

func (l idleListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return &idleConn{Conn: c}, nil
}

type idleConnKey struct{}

// ConnContext is the http.Server hook that lets handlers find the connection IdleListener made,
// also beneath TLS.
func ConnContext(ctx context.Context, c net.Conn) context.Context {
	if t, ok := c.(interface{ NetConn() net.Conn }); ok {
		c = t.NetConn()
	}
	if ic, ok := c.(*idleConn); ok {
		ctx = context.WithValue(ctx, idleConnKey{}, ic)
	}
	return ctx
}

type idleConn struct {
	net.Conn
	mu   sync.Mutex
	idle time.Duration // 0: not receiving a body; the server manages deadlines itself
}

func (c *idleConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if n > 0 {
		c.mu.Lock()
		if c.idle > 0 {
			c.Conn.SetReadDeadline(time.Now().Add(c.idle))
		}
		c.mu.Unlock()
	}
	return n, err
}

// watch starts the idle limit; stop ends it, clearing the deadline when the body was read to the
// end (net/http's background read for a closed peer must not then cancel the handler). Without
// clear, the last deadline stays: net/http's drain of an unread body after the handler is bounded.
func (c *idleConn) watch(d time.Duration) {
	c.mu.Lock()
	c.idle = d
	c.Conn.SetReadDeadline(time.Now().Add(d))
	c.mu.Unlock()
}

func (c *idleConn) stop(clear bool) {
	c.mu.Lock()
	c.idle = 0
	if clear {
		c.Conn.SetReadDeadline(time.Time{})
	}
	c.mu.Unlock()
}

// idleBodies applies the idle limit from the moment a request with a body starts, read or not.
func idleBodies(h http.Handler, idle time.Duration) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, ok := r.Context().Value(idleConnKey{}).(*idleConn)
		if ok && r.Body != nil && r.Body != http.NoBody {
			c.watch(idle)
			defer c.stop(false)
			r.Body = idleBody{r.Body, c}
		}
		h.ServeHTTP(w, r)
	})
}

type idleBody struct {
	io.ReadCloser
	c *idleConn
}

func (b idleBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if err == io.EOF {
		b.c.stop(true)
	}
	return n, err
}
