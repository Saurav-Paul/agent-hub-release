package mcpserver

import (
	"errors"
	"net"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestConnectionFailuresAreDistinctFromAmbiguousTimeouts(t *testing.T) {
	for _, tc := range []struct {
		msg           string
		fail, restore bool
	}{
		{"connect ETIMEDOUT 10.2.2.4:5432", true, true},
		{"connect ECONNREFUSED 127.0.0.1:8000", true, true},
		{"query timeout", true, false},
		{"read tcp host: i/o timeout", true, false},
		{"connect ETIMEDOUT 10.2.2.4:5432", false, false},
	} {
		res := &mcp.CallToolResult{IsError: tc.fail, Content: []mcp.Content{&mcp.TextContent{Text: tc.msg}}}
		if connectFailure(res, nil) != tc.restore {
			t.Errorf("%+v", tc)
		}
	}
	if !connectFailure(nil, &net.OpError{Op: "dial", Err: errors.New("timeout")}) || connectFailure(nil, errors.New("context deadline exceeded")) {
		t.Fatal("wrong dial classification")
	}
}
