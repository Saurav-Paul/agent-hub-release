// Package gateway connects agent-hub to downstream MCP servers on demand and
// forwards tool calls to them.
package gateway

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"agent-hub/internal/events"
)

const connectTimeout = 60 * time.Second // npx/uvx may download on first start

// Gateway keeps at most one live session per server. A session opens on first
// use and closes after IdleTimeout without calls, so an idle hub runs no
// downstream processes.
type Gateway struct {
	reg         *Registry
	client      *mcp.Client
	IdleTimeout time.Duration

	mu    sync.Mutex
	conns map[string]*conn

	// Secrets fills in {{vault:NAME}} in a server's env, headers and url
	// when it starts. Nil leaves them as written.
	Secrets func(ctx context.Context, text string) (string, error)
}

type conn struct {
	mu        sync.Mutex // held while connecting; the session is set once under it
	updatedAt string     // registry version the session was opened with
	tools     []*mcp.Tool
	refs      []string // vault entries the session was started with
	// Guarded by Gateway.mu.
	session  *mcp.ClientSession
	inflight int
	lastUsed time.Time
}

func New(reg *Registry) *Gateway {
	return &Gateway{
		reg:         reg,
		client:      mcp.NewClient(&mcp.Implementation{Name: "agent-hub-gateway", Version: "0.1.0"}, nil),
		IdleTimeout: 5 * time.Minute,
		conns:       map[string]*conn{},
	}
}

func (g *Gateway) Registry() *Registry { return g.reg }

// Run closes idle sessions until ctx ends, then closes them all.
func (g *Gateway) Run(ctx context.Context) {
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			g.closeWhere(func(*conn) bool { return true })
			return
		case <-t.C:
			cutoff := time.Now().Add(-g.IdleTimeout)
			g.closeWhere(func(c *conn) bool { return c.inflight == 0 && c.lastUsed.Before(cutoff) })
		}
	}
}

// Connected reports whether a server currently has a live session.
func (g *Gateway) Connected(name string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	c := g.conns[name]
	return c != nil && c.session != nil
}

// Tools lists a server's tools, connecting if needed.
func (g *Gateway) Tools(ctx context.Context, name string) ([]*mcp.Tool, error) {
	c, release, err := g.acquire(ctx, name, "")
	if err != nil {
		return nil, err
	}
	defer release()
	return c.tools, nil
}

// Call forwards one tool call. A session that died since the last call is
// replaced once before giving up.
func (g *Gateway) Call(ctx context.Context, name, tool string, args map[string]any) (*mcp.CallToolResult, error) {
	return g.CallAt(ctx, name, "", tool, args)
}

// ErrChanged is a call refused because the server's settings changed
// since the revision it was decided on.
var ErrChanged = errors.New("the server's settings changed")

// CallAt forwards a call decided on for one revision of the server's
// settings (its UpdatedAt); a session on any other revision refuses it.
// An empty rev takes whatever is current.
func (g *Gateway) CallAt(ctx context.Context, name, rev, tool string, args map[string]any) (*mcp.CallToolResult, error) {
	for attempt := 0; ; attempt++ {
		c, release, err := g.acquire(ctx, name, rev)
		if err != nil {
			return nil, err
		}
		res, err := c.session.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: args})
		release()
		if err != nil && errors.Is(err, mcp.ErrConnectionClosed) && attempt == 0 {
			g.drop(name, c)
			continue
		}
		return res, err
	}
}

// acquire returns a live session for name and marks it in use.
func (g *Gateway) acquire(ctx context.Context, name, rev string) (*conn, func(), error) {
	cfg, err := g.reg.Get(ctx, name)
	if err != nil {
		return nil, nil, err
	}
	if rev != "" && cfg.UpdatedAt != rev {
		return nil, nil, fmt.Errorf("%w: %s", ErrChanged, name)
	}
	if !cfg.Enabled {
		return nil, nil, fmt.Errorf("server %s is disabled", name)
	}

	g.mu.Lock()
	c := g.conns[name]
	if c == nil || c.updatedAt != cfg.UpdatedAt {
		if c != nil {
			// Settings changed: retire the old session once its calls finish.
			go g.closeWhenIdle(c)
		}
		c = &conn{updatedAt: cfg.UpdatedAt}
		g.conns[name] = c
	}
	c.inflight++
	g.mu.Unlock()

	release := func() {
		g.mu.Lock()
		c.inflight--
		c.lastUsed = time.Now()
		g.mu.Unlock()
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	g.mu.Lock()
	connected := c.session != nil
	g.mu.Unlock()
	if !connected {
		if err := g.connect(c, cfg); err != nil {
			release()
			g.drop(name, c)
			return nil, nil, fmt.Errorf("connect to %s: %w", name, err)
		}
	}
	return c, release, nil
}

func (g *Gateway) connect(c *conn, cfg *Server) error {
	run, refs, err := g.withSecrets(cfg)
	if err != nil {
		return err
	}
	c.refs = refs
	transport, err := transportFor(run)
	if err != nil {
		return err
	}
	// Not the request context: the session outlives the call that opened it.
	ctx, cancel := context.WithTimeout(context.Background(), connectTimeout)
	defer cancel()
	session, err := g.client.Connect(ctx, transport, nil)
	if err != nil {
		return err
	}
	var tools []*mcp.Tool
	for t, err := range session.Tools(ctx, nil) {
		if err != nil {
			session.Close()
			return fmt.Errorf("list tools: %w", err)
		}
		tools = append(tools, t)
	}
	c.tools = tools
	g.mu.Lock()
	c.session = session
	g.mu.Unlock()
	log.Printf("gateway: connected %s (%d tools)", cfg.Name, len(tools))
	g.status(cfg.Name)

	// Forget the session as soon as it ends (process exit, server gone).
	go func() {
		session.Wait()
		g.drop(cfg.Name, c)
	}()
	return nil
}

// withSecrets is cfg with vault references filled in, and the entries used.
func (g *Gateway) withSecrets(cfg *Server) (*Server, []string, error) {
	if g.Secrets == nil {
		return cfg, nil, nil
	}
	ctx := context.Background()
	run := *cfg
	var refs []string
	expand := func(v string) (string, error) {
		refs = append(refs, vaultNames(v)...)
		return g.Secrets(ctx, v)
	}
	var err error
	if run.URL, err = expand(cfg.URL); err != nil {
		return nil, nil, err
	}
	for _, m := range []*map[string]string{&run.Env, &run.Headers} {
		out := map[string]string{}
		for k, v := range *m {
			if out[k], err = expand(v); err != nil {
				return nil, nil, err
			}
		}
		*m = out
	}
	return &run, refs, nil
}

// CloseUsing ends sessions started with vault entry name, so the next call
// starts them with its new value.
func (g *Gateway) CloseUsing(name string) {
	g.closeWhere(func(c *conn) bool {
		for _, r := range c.refs {
			if r == name {
				return true
			}
		}
		return false
	})
}

func transportFor(cfg *Server) (mcp.Transport, error) {
	switch cfg.Transport {
	case "stdio":
		cmd := exec.Command(cfg.Command, cfg.Args...)
		cmd.Env = os.Environ()
		for k, v := range cfg.Env {
			cmd.Env = append(cmd.Env, k+"="+v)
		}
		cmd.Stderr = &prefixWriter{prefix: "[" + cfg.Name + "] "}
		return &mcp.CommandTransport{Command: cmd}, nil
	case "http":
		hc := &http.Client{Transport: headerTransport{headers: cfg.Headers, base: http.DefaultTransport}}
		return &mcp.StreamableClientTransport{Endpoint: cfg.URL, HTTPClient: hc}, nil
	}
	return nil, fmt.Errorf("unsupported transport %q", cfg.Transport)
}

// drop forgets c if it is still the current session for name, and closes it.
func (g *Gateway) drop(name string, c *conn) {
	g.mu.Lock()
	if g.conns[name] == c {
		delete(g.conns, name)
	}
	s := c.session
	g.mu.Unlock()
	if s != nil {
		s.Close()
		g.status(name)
	}
}

func (g *Gateway) closeWhere(match func(*conn) bool) {
	g.mu.Lock()
	closing := map[string]*mcp.ClientSession{}
	for name, c := range g.conns {
		if c.session != nil && match(c) {
			closing[name] = c.session
			delete(g.conns, name)
			log.Printf("gateway: closing %s", name)
		}
	}
	g.mu.Unlock()
	for name, s := range closing {
		s.Close()
		g.status(name)
	}
}

// closeWhenIdle retires a replaced session once its calls finish, waiting at
// most two minutes so a stuck call cannot keep an old process alive.
func (g *Gateway) closeWhenIdle(c *conn) {
	c.mu.Lock() // wait for any connect in progress
	c.mu.Unlock()
	for i := 0; ; i++ {
		g.mu.Lock()
		s, busy := c.session, c.inflight > 0
		g.mu.Unlock()
		if s == nil {
			return
		}
		if !busy || i >= 120 {
			s.Close()
			return
		}
		time.Sleep(time.Second)
	}
}

type headerTransport struct {
	headers map[string]string
	base    http.RoundTripper
}

func (t headerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	for k, v := range t.headers {
		r.Header.Set(k, v)
	}
	return t.base.RoundTrip(r)
}

// prefixWriter sends a child's stderr to the hub log, one tagged line each.
type prefixWriter struct {
	prefix string
	buf    []byte
}

func (w *prefixWriter) Write(p []byte) (int, error) {
	w.buf = append(w.buf, p...)
	for {
		i := bytes.IndexByte(w.buf, '\n')
		if i < 0 {
			break
		}
		log.Print(w.prefix + string(w.buf[:i]))
		w.buf = w.buf[i+1:]
	}
	return len(p), nil
}

// status tells live subscribers that a server's running state changed.
func (g *Gateway) status(name string) {
	g.reg.bus.Publish(events.Event{Type: "server.status", Key: name})
}
