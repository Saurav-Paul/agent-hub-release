package mcpserver

import (
	"context"
	"fmt"
	"slices"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// OnlyTools limits a server to the named tools: others are left out of the
// tool list and refused when called. A tool added to agent-hub later stays
// out until it is named, so headless agents get nothing by default.
func OnlyTools(s *mcp.Server, allowed []string) *mcp.Server {
	s.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			if call, ok := req.(*mcp.CallToolRequest); ok && !slices.Contains(allowed, call.Params.Name) {
				return nil, fmt.Errorf("%s is not available to headless agents", call.Params.Name)
			}
			res, err := next(ctx, method, req)
			if list, ok := res.(*mcp.ListToolsResult); ok && err == nil {
				kept := list.Tools[:0:0]
				for _, t := range list.Tools {
					if slices.Contains(allowed, t.Name) {
						kept = append(kept, t)
					}
				}
				list.Tools = kept
			}
			return res, err
		}
	})
	return s
}
