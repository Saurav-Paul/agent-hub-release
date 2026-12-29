package mcpserver

import (
	"context"
	"errors"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"agent-hub/internal/api"
	"agent-hub/internal/events"
	"agent-hub/internal/gateway"
	"agent-hub/internal/vault"
)

type listVaultOut struct {
	Entries []vault.Entry `json:"entries"`
}

type saveVaultIn struct {
	Name        string  `json:"name" jsonschema:"capitals, digits and _, e.g. OY_PROD_DB_PASSWORD"`
	Description string  `json:"description,omitempty" jsonschema:"what the secret is for and where it comes from"`
	Value       *string `json:"value,omitempty" jsonschema:"the secret, only if the user gave it to you; omit it to create the entry for the user to fill in. It can't be read back."`
}

func addVaultTools(s *mcp.Server, v *vault.Store, gw *gateway.Gateway) {
	mcp.AddTool(s, &mcp.Tool{
		Name:        "list_vault",
		Annotations: readOnly,
		Description: "List the user's vault: secrets kept in agent-hub that MCP server settings use as {{vault:NAME}}. " +
			"Shows names, descriptions, whether a value is set and which servers use each; never the values.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, *listVaultOut, error) {
		entries, err := api.VaultEntries(ctx, v, gw.Registry())
		if err != nil {
			return nil, nil, err
		}
		return nil, &listVaultOut{Entries: entries}, nil
	})

	mcp.AddTool(s, &mcp.Tool{
		Name: "save_vault_entry",
		Description: "Create a vault entry, or fill in one that has no value yet. Use it instead of writing a secret into a " +
			"file, a note or a config: store it here and refer to it as {{vault:NAME}}. You can't read values, or replace one " +
			"that is set; the user does that in agent-hub's Vault.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in saveVaultIn) (*mcp.CallToolResult, *vault.Entry, error) {
		ctx = events.WithSource(ctx, clientName(req))
		var desc *string
		if in.Description != "" {
			desc = &in.Description
		}
		e, err := v.Put(ctx, in.Name, desc, in.Value, nil, true)
		if errors.Is(err, vault.ErrInvalid) {
			return errorResult(err.Error()), nil, nil
		}
		return nil, e, err
	})
}
