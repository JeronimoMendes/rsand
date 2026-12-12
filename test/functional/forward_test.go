package functional_test

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/JeronimoMendes/rsand/internal/client"
	"github.com/JeronimoMendes/rsand/protocol"
)

// The in-memory Backend's Sandboxes listen on the Host's loopback.
func TestForwardCarriesConcurrentConnectionsToASandboxPort(t *testing.T) {
	ctx := t.Context()
	c, tr := connectTransport(t, defaultLimits, nil)
	if _, err := c.CreateSandbox(ctx, protocol.SandboxCreateParams{Name: "web"}, nil); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprintf(w, "hello %s", r.URL.Path)
	}))
	t.Cleanup(srv.Close)
	port := srv.Listener.Addr().(*net.TCPAddr).Port

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() { _ = client.Forward(ctx, tr, ln, protocol.DialParams{Sandbox: "web", Port: port}, nil) }()

	var wg sync.WaitGroup
	for i := range 5 {
		wg.Go(func() {
			path := fmt.Sprintf("/%d", i)
			resp, err := http.Get("http://" + ln.Addr().String() + path)
			if err != nil {
				t.Error(err)
				return
			}
			defer func() { _ = resp.Body.Close() }()
			body, _ := io.ReadAll(resp.Body)
			if string(body) != "hello "+path {
				t.Errorf("GET %s = %q", path, body)
			}
		})
	}
	wg.Wait()

	conn, err := tr.Dial(ctx, protocol.DialParams{Sandbox: "nope", Port: port})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.ReadAll(conn)
	if err := conn.Close(); err == nil || !strings.Contains(err.Error(), "no Sandbox named nope") {
		t.Fatalf("dial to an unknown Sandbox: err = %v", err)
	}
}
