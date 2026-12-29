package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const coreUnavailable = "agent-hub isn't running on this Mac. Start agent-hub and restart Claude Desktop."

// Use the SDK connections directly to preserve request IDs, capabilities,
// cancellations and both directions of JSON-RPC, including unknown methods.
// Only tests vary the port. No key, environment proxy, or redirect is used.
func bridgeStdio(ctx context.Context, desktop mcp.Transport, port int) error {
	ctx, cancel := context.WithCancelCause(ctx)
	local, err := desktop.Connect(ctx)
	if err != nil {
		cancel(err)
		return err
	}
	defer local.Close()
	endpoint := fmt.Sprintf("http://127.0.0.1:%d/mcp", port)
	tr := &bridgeTransport{Transport: &http.Transport{DialContext: (&net.Dialer{Timeout: 3 * time.Second}).DialContext}}
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	upstream, err := (&mcp.StreamableClientTransport{Endpoint: endpoint, HTTPClient: client, MaxRetries: -1}).Connect(ctx)
	if err != nil {
		cancel(err)
		return err
	}
	var calls sync.WaitGroup
	defer func() { cancel(nil); calls.Wait(); upstream.Close() }()
	// Read independently so a server request (for example roots/list) can be
	// answered even while the original tool call is still waiting for HTTP.
	calls.Go(func() {
		for {
			msg, err := upstream.Read(ctx)
			if err != nil {
				cancel(err)
				return
			}
			if resp, ok := msg.(*jsonrpc.Response); ok && tr.version.Load() == nil && upstream.SessionID() != "" {
				var init struct {
					ProtocolVersion string `json:"protocolVersion"`
				}
				if json.Unmarshal(resp.Result, &init) == nil && init.ProtocolVersion != "" && tr.version.CompareAndSwap(nil, &init.ProtocolVersion) && init.ProtocolVersion < "2026-07-28" {
					calls.Go(func() {
						if err := desktopEvents(ctx, client, endpoint, upstream.SessionID(), local); err != nil {
							cancel(err)
						}
					})
				}
			}
			if err := local.Write(ctx, msg); err != nil {
				cancel(err)
				return
			}
		}
	})
	for {
		msg, err := local.Read(ctx)
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			if ctx.Err() != nil {
				return context.Cause(ctx)
			}
			return err
		}
		req, request := msg.(*jsonrpc.Request)
		if request {
			desktopIdentity(req)
		}
		send := func() {
			postCtx := ctx
			if request && (req.Method == "initialize" || req.Method == "server/discover") {
				// Also bound the wait if another service accepts the port but never
				// returns MCP headers. Do not impose this timeout on tool calls.
				var stop context.CancelFunc
				postCtx, stop = context.WithCancel(ctx)
				// Write returns at the headers. The SDK may still be reading
				// the initialize response asynchronously after it returns.
				time.AfterFunc(8*time.Second, stop)
			}
			err := upstream.Write(postCtx, msg)
			if err == nil || ctx.Err() != nil {
				return
			}
			if request && req.IsCall() {
				reason := "Could not reach the local agent-hub. Restart Claude Desktop to reconnect."
				var network net.Error
				if errors.As(err, &network) {
					reason = coreUnavailable
				}
				if werr := local.Write(ctx, &jsonrpc.Response{ID: req.ID, Error: &jsonrpc.Error{Code: -32000, Message: reason}}); werr != nil {
					cancel(werr)
				}
			} else {
				cancel(err)
			}
		}
		// Serialize initialization and notifications. Long calls must not hold
		// up cancellation, other calls or replies to server-initiated requests.
		if request && req.IsCall() && req.Method != "initialize" && req.Method != "server/discover" {
			calls.Go(send)
		} else {
			send()
		}
	}
}

// The core labels activity by clientInfo.name. Older MCP clients send it
// at initialize, newer ones send it in each request's metadata.
func desktopIdentity(req *jsonrpc.Request) {
	if req.Method != "initialize" && !bytes.Contains(req.Params, []byte(mcp.MetaKeyClientInfo)) {
		return
	}
	var params, meta, info map[string]json.RawMessage
	if json.Unmarshal(req.Params, &params) != nil {
		return
	}
	container, key := params, "clientInfo"
	if req.Method != "initialize" {
		if json.Unmarshal(params["_meta"], &meta) != nil {
			return
		}
		container, key = meta, mcp.MetaKeyClientInfo
	}
	if json.Unmarshal(container[key], &info) != nil || info == nil {
		return
	}
	info["name"] = json.RawMessage(`"claude-desktop"`)
	container[key], _ = json.Marshal(info)
	if meta != nil {
		params["_meta"], _ = json.Marshal(meta)
	}
	req.Params, _ = json.Marshal(params)
}

// The SDK sets this header and opens the standalone event stream only
// when used through ClientSession. A transparent bridge owns both itself.
type bridgeTransport struct {
	*http.Transport
	version atomic.Pointer[string]
}

func (t *bridgeTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	if v := t.version.Load(); v != nil {
		r.Header.Set("Mcp-Protocol-Version", *v)
	}
	r.Header.Set("User-Agent", "claude-desktop")
	return t.Transport.RoundTrip(r)
}

// Older protocol versions deliver unsolicited requests and notifications
// on a separate GET. Responses on POST streams are handled by the SDK.
func desktopEvents(ctx context.Context, c *http.Client, endpoint, session string, local mcp.Connection) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("Mcp-Session-Id", session)
	resp, err := c.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusMethodNotAllowed {
		return nil
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("local MCP event stream: %s", resp.Status)
	}
	scan := bufio.NewScanner(resp.Body)
	scan.Buffer(nil, mcp.DefaultMaxLineLength)
	var data []byte
	for scan.Scan() {
		line := scan.Bytes()
		if field, ok := bytes.CutPrefix(line, []byte("data:")); ok {
			if len(data)+len(field) > mcp.DefaultMaxLineLength {
				return errors.New("MCP event too large")
			}
			data = append(append(data, bytes.TrimPrefix(field, []byte(" "))...), '\n')
		}
		if len(line) != 0 || len(data) == 0 {
			continue
		}
		if len(bytes.TrimSpace(data)) > 0 {
			msg, err := jsonrpc.DecodeMessage(data)
			if err != nil {
				return err
			}
			if err := local.Write(ctx, msg); err != nil {
				return err
			}
		}
		data = nil
	}
	if err := scan.Err(); err != nil {
		return err
	}
	return io.ErrUnexpectedEOF
}
