package mcpserver

import (
	"context"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"agent-hub/internal/scope"
)

// place knows which folder a session works in, for items limited to folders.
// Claude Code reports it as an MCP root; Codex sends it in the
// X-Agent-Hub-Cwd header, set in its config from $PWD.
type place struct {
	scopes *scope.Store
	header string

	mu    sync.Mutex
	asked bool
	root  string
}

func newPlace(scopes *scope.Store, header string) *place {
	h := strings.TrimSpace(header)
	if h != "" {
		h = scope.Real(h)
	}
	return &place{scopes: scopes, header: h}
}

// folder is the caller's folder, or "" when it can't be told.
func (p *place) folder(ctx context.Context, ss *mcp.ServerSession) string {
	if p == nil {
		return ""
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.asked && ss != nil {
		if ip := ss.InitializeParams(); ip != nil && ip.Capabilities != nil && ip.Capabilities.RootsV2 != nil {
			p.asked = true
			rctx, cancel := context.WithTimeout(ctx, 3*time.Second)
			res, err := ss.ListRoots(rctx, nil)
			cancel()
			if err == nil && res != nil {
				for _, r := range res.Roots {
					if u, err := url.Parse(r.URI); err == nil && u.Scheme == "file" && u.Path != "" {
						p.root = scope.Real(u.Path)
						break
					}
				}
			}
		}
	}
	if p.root != "" {
		return p.root
	}
	return p.header
}

func sessionOf(req *mcp.CallToolRequest) *mcp.ServerSession {
	if req == nil {
		return nil
	}
	return req.Session
}

// allows says whether kind/name may be used where the caller works, and if
// not, why, for the agent to pass on.
func (p *place) allows(ctx context.Context, req *mcp.CallToolRequest, kind, name string) (bool, string) {
	if p == nil || p.scopes == nil {
		return true, ""
	}
	folders := p.scopes.Folders(ctx, kind, name)
	if len(folders) == 0 {
		return true, ""
	}
	here := p.folder(ctx, sessionOf(req))
	if scope.Allows(folders, here) {
		return true, ""
	}
	where := "an unknown folder"
	if here != "" {
		where = here
	}
	return false, kind + " " + name + " is limited to " + strings.Join(folders, ", ") +
		" and this session works in " + where + ". If the user wants it here, they can change that in agent-hub, or ask you to call set_scope."
}

// indexNote decides how an item appears in the instructions, written before
// the first call: hidden when the caller's folder is known and outside the
// item's, noted when the folder is not known yet.
func (p *place) indexNote(ctx context.Context, kind, name string) (note string, show bool) {
	if p == nil || p.scopes == nil {
		return "", true
	}
	folders := p.scopes.Folders(ctx, kind, name)
	if len(folders) == 0 {
		return "", true
	}
	if p.header != "" {
		return "", scope.Allows(folders, p.header)
	}
	return " (only in " + strings.Join(folders, ", ") + ")", true
}
