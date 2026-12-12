package mcpclient

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"strings"
	"sync"

	"github.com/kevindiu/kurokoAI/internal/db"
	"github.com/kevindiu/kurokoAI/internal/llm"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// ToolBinding maps a prefixed harness tool name back to an MCP server session.
type ToolBinding struct {
	ServerName string
	ToolName   string
	Def        llm.ToolDef
}

// Manager maintains active MCP server connections using the official modelcontextprotocol/go-sdk.
type Manager struct {
	mu       sync.RWMutex
	sessions map[string]*mcp.ClientSession
	tools    map[string]ToolBinding
}

func NewManager() *Manager {
	return &Manager{
		sessions: make(map[string]*mcp.ClientSession),
		tools:    make(map[string]ToolBinding),
	}
}

// Sync connects enabled MCP servers and refreshes discovered tool schemas.
func (m *Manager) Sync(ctx context.Context, servers []db.MCPServer) {
	m.CloseAll()

	for _, srv := range servers {
		if !srv.Enabled {
			continue
		}
		if err := m.connectOne(ctx, srv); err != nil {
			slog.Warn("failed to connect MCP server", "name", srv.Name, "err", err)
		}
	}
}

func (m *Manager) connectOne(ctx context.Context, srv db.MCPServer) error {
	client := mcp.NewClient(&mcp.Implementation{
		Name:    "kurokoAI",
		Version: "1.0.0",
	}, nil)

	var transport mcp.Transport
	switch strings.ToLower(srv.Transport) {
	case "http", "sse", "streamable":
		transport = &mcp.StreamableClientTransport{
			Endpoint: srv.CommandOrURL,
		}
	default: // stdio
		cmd := exec.Command(srv.CommandOrURL, srv.Args...)
		cmd.Env = os.Environ()
		for k, v := range srv.Env {
			cmd.Env = append(cmd.Env, fmt.Sprintf("%s=%s", k, v))
		}
		transport = &mcp.CommandTransport{Command: cmd}
	}

	session, err := client.Connect(ctx, transport, nil)
	if err != nil {
		return fmt.Errorf("connect %s: %w", srv.Name, err)
	}

	res, err := session.ListTools(ctx, &mcp.ListToolsParams{})
	if err != nil {
		_ = session.Close()
		return fmt.Errorf("list tools %s: %w", srv.Name, err)
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	m.sessions[srv.Name] = session
	for _, t := range res.Tools {
		prefixed := sanitizeToolName("mcp_" + srv.Name + "_" + t.Name)
		schema := map[string]any{"type": "object", "properties": map[string]any{}}
		if t.InputSchema != nil {
			if raw, err := json.Marshal(t.InputSchema); err == nil {
				var parsed map[string]any
				if json.Unmarshal(raw, &parsed) == nil && parsed != nil {
					schema = parsed
				}
			}
		}
		m.tools[prefixed] = ToolBinding{
			ServerName: srv.Name,
			ToolName:   t.Name,
			Def: llm.ToolDef{
				Name:        prefixed,
				Description: fmt.Sprintf("[MCP:%s] %s", srv.Name, t.Description),
				Parameters:  schema,
			},
		}
	}
	slog.Info("connected MCP server", "name", srv.Name, "tools", len(res.Tools))
	return nil
}

// ToolDefs returns all currently available MCP tool definitions.
func (m *Manager) ToolDefs() []llm.ToolDef {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]llm.ToolDef, 0, len(m.tools))
	for _, b := range m.tools {
		out = append(out, b.Def)
	}
	return out
}

// ToolCount returns the total number of discovered MCP tools across connected servers.
func (m *Manager) ToolCount() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.tools)
}

// SearchTools matches MCP tools by keyword across server name, tool name, and description
// to support Deferred Tool Loading when many MCP servers are connected.
func (m *Manager) SearchTools(query string, limit int) []llm.ToolDef {
	if limit <= 0 {
		limit = 8
	}
	q := strings.ToLower(strings.TrimSpace(query))
	m.mu.RLock()
	defer m.mu.RUnlock()

	var out []llm.ToolDef
	for _, b := range m.tools {
		if q == "" ||
			strings.Contains(strings.ToLower(b.Def.Name), q) ||
			strings.Contains(strings.ToLower(b.Def.Description), q) ||
			strings.Contains(strings.ToLower(b.ServerName), q) {
			out = append(out, b.Def)
			if len(out) >= limit {
				break
			}
		}
	}
	return out
}

// ServerSummaries lists connected MCP server names and their tool counts for compact system prompts.
func (m *Manager) ServerSummaries() []string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	counts := map[string]int{}
	for _, b := range m.tools {
		counts[b.ServerName]++
	}
	out := make([]string, 0, len(counts))
	for srv, n := range counts {
		out = append(out, fmt.Sprintf("%s (%d tools)", srv, n))
	}
	return out
}

// IsMCPTool reports whether a tool name belongs to a connected MCP server.
func (m *Manager) IsMCPTool(name string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	_, ok := m.tools[name]
	return ok
}

// Call executes an MCP tool call and returns a stringified result for the LLM.
func (m *Manager) Call(ctx context.Context, prefixedName string, rawArgs json.RawMessage) (string, error) {
	m.mu.RLock()
	binding, ok := m.tools[prefixedName]
	session := m.sessions[binding.ServerName]
	m.mu.RUnlock()

	if !ok || session == nil {
		return "", fmt.Errorf("mcp tool %q not available", prefixedName)
	}

	var args map[string]any
	if len(rawArgs) > 0 {
		_ = json.Unmarshal(rawArgs, &args)
	}
	if args == nil {
		args = map[string]any{}
	}

	res, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      binding.ToolName,
		Arguments: args,
	})
	if err != nil {
		return "", err
	}

	var parts []string
	for _, c := range res.Content {
		if raw, err := json.Marshal(c); err == nil {
			var obj map[string]any
			if json.Unmarshal(raw, &obj) == nil {
				if txt, ok := obj["text"].(string); ok {
					parts = append(parts, txt)
					continue
				}
			}
			parts = append(parts, string(raw))
		}
	}
	if len(parts) == 0 {
		return `{"ok": true}`, nil
	}
	return strings.Join(parts, "\n"), nil
}

// CloseAll disconnects all active MCP client sessions.
func (m *Manager) CloseAll() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for name, sess := range m.sessions {
		_ = sess.Close()
		delete(m.sessions, name)
	}
	clear(m.tools)
}

func sanitizeToolName(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	return b.String()
}
