package mcpserver

import (
	"context"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"agent-hub/docs"
)

type docsIn struct {
	Page  string `json:"page,omitempty" jsonschema:"page slug returned by get_docs"`
	Query string `json:"query,omitempty" jsonschema:"words to find in the manual"`
}
type docsOut struct {
	Pages *[]docs.Page `json:"pages,omitempty"`
	Page  *docs.Page   `json:"page,omitempty"`
}

func addDocsTool(s *mcp.Server) {
	mcp.AddTool(s, &mcp.Tool{Name: "get_docs", Annotations: readOnly, Description: "Read the agent-hub manual shipped with this core. Omit arguments for the contents, pass query to search, or page to read one Markdown page. No personal notes are searched."}, func(_ context.Context, _ *mcp.CallToolRequest, in docsIn) (*mcp.CallToolResult, docsOut, error) {
		slug, q := strings.TrimSpace(in.Page), strings.TrimSpace(in.Query)
		if slug == "" {
			pages, err := docs.Search(q)
			return nil, docsOut{Pages: &pages}, err
		}
		if q != "" {
			return nil, docsOut{}, fmt.Errorf("choose either page or query")
		}
		page, found, err := docs.Get(slug)
		if err != nil {
			return nil, docsOut{}, err
		}
		if !found {
			return nil, docsOut{}, fmt.Errorf("unknown Docs page %q, call get_docs without arguments for the contents", slug)
		}
		return nil, docsOut{Page: &page}, nil
	})
}
