package mcpclient

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/kevindiu/kurokoAI/internal/llm"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestSanitizeToolName(t *testing.T) {
	cases := map[string]string{
		"mcp_GitHub_create-issue": "mcp_github_create_issue",
		"mcp_my.server/v1:run":    "mcp_my_server_v1_run",
		"already_clean_123":       "already_clean_123",
	}
	for in, want := range cases {
		if got := sanitizeToolName(in); got != want {
			t.Errorf("sanitizeToolName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestManagerSearchSummariesAndCloseAll(t *testing.T) {
	m := NewManager()
	m.tools["mcp_github_list_prs"] = ToolBinding{
		ServerName: "github",
		ToolName:   "list_prs",
		Def: llm.ToolDef{
			Name:        "mcp_github_list_prs",
			Description: "[MCP:github] List open pull requests",
		},
	}
	m.tools["mcp_github_create_issue"] = ToolBinding{
		ServerName: "github",
		ToolName:   "create_issue",
		Def: llm.ToolDef{
			Name:        "mcp_github_create_issue",
			Description: "[MCP:github] Create a GitHub issue",
		},
	}
	m.tools["mcp_postgres_query"] = ToolBinding{
		ServerName: "postgres",
		ToolName:   "query",
		Def: llm.ToolDef{
			Name:        "mcp_postgres_query",
			Description: "[MCP:postgres] Run read-only SQL query",
		},
	}

	if got := m.ToolCount(); got != 3 {
		t.Fatalf("expected ToolCount 3, got %d", got)
	}
	if len(m.ToolDefs()) != 3 {
		t.Fatalf("expected 3 ToolDefs, got %d", len(m.ToolDefs()))
	}
	if !m.IsMCPTool("mcp_github_list_prs") || m.IsMCPTool("web_fetch") {
		t.Fatal("unexpected IsMCPTool result")
	}

	// Keyword search (Deferred Tool Loading)
	sqlTools := m.SearchTools("SQL", 5)
	if len(sqlTools) != 1 || sqlTools[0].Name != "mcp_postgres_query" {
		t.Fatalf("expected postgres query tool for 'SQL', got %+v", sqlTools)
	}
	limited := m.SearchTools("", 2)
	if len(limited) != 2 {
		t.Fatalf("expected limit=2 to cap results, got %d", len(limited))
	}

	summaries := strings.Join(m.ServerSummaries(), ", ")
	if !strings.Contains(summaries, "github (2 tools)") || !strings.Contains(summaries, "postgres (1 tools)") {
		t.Fatalf("unexpected ServerSummaries: %s", summaries)
	}

	// Missing session returns clear error
	if _, err := m.Call(context.Background(), "mcp_github_list_prs", nil); err == nil {
		t.Fatal("expected error calling tool without active session")
	}

	m.CloseAll()
	if m.ToolCount() != 0 {
		t.Fatalf("expected 0 tools after CloseAll, got %d", m.ToolCount())
	}
}

func TestManager_InMemoryMCPServerRoundtrip(t *testing.T) {
	ctx := context.Background()
	serverTransport, clientTransport := mcp.NewInMemoryTransports()

	srv := mcp.NewServer(&mcp.Implementation{Name: "test-echo", Version: "1.0.0"}, nil)
	type echoArgs struct {
		Text string `json:"text"`
	}
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "echo",
		Description: "Echo back input text",
	}, func(ctx context.Context, req *mcp.CallToolRequest, args echoArgs) (*mcp.CallToolResult, any, error) {
		return &mcp.CallToolResult{
			Content: []mcp.Content{
				&mcp.TextContent{Text: "echo:" + args.Text},
			},
		}, nil, nil
	})

	srvSession, err := srv.Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatalf("server connect: %v", err)
	}
	defer srvSession.Close()

	client := mcp.NewClient(&mcp.Implementation{Name: "kuroko-test", Version: "1.0.0"}, nil)
	clientSession, err := client.Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}

	m := NewManager()
	defer m.CloseAll()
	m.sessions["demo"] = clientSession
	m.tools["mcp_demo_echo"] = ToolBinding{
		ServerName: "demo",
		ToolName:   "echo",
		Def:        llm.ToolDef{Name: "mcp_demo_echo"},
	}

	out, err := m.Call(ctx, "mcp_demo_echo", json.RawMessage(`{"text":"hello kuroko"}`))
	if err != nil {
		t.Fatalf("Call failed: %v", err)
	}
	if out != "echo:hello kuroko" {
		t.Fatalf("expected 'echo:hello kuroko', got %q", out)
	}
}
