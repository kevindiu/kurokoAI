import { useEffect, useState } from "react";
import {
  api,
  type MCPServer,
  type ProviderConfig,
  type RuntimeSettings,
  type UsageSummary,
} from "@/lib/api";
import { Badge, Button, Input, Modal } from "@/components/ui/primitives";
import { Check, Loader2, Plus, Trash2, Plug } from "lucide-react";

export function SettingsModal({
  open,
  onClose,
  onSaved,
}: {
  open: boolean;
  onClose: () => void;
  onSaved?: (s: RuntimeSettings) => void;
}) {
  const [tab, setTab] = useState<"providers" | "routing" | "mcp" | "usage">("providers");
  const [settings, setSettings] = useState<RuntimeSettings | null>(null);
  const [usage, setUsage] = useState<UsageSummary | null>(null);
  const [saving, setSaving] = useState(false);
  const [testingId, setTestingId] = useState<string | null>(null);
  const [testResult, setTestResult] = useState<Record<string, { ok: boolean; msg: string }>>({});
  const [mcpServers, setMcpServers] = useState<MCPServer[]>([]);
  const [mcpTools, setMcpTools] = useState<{ name: string; description: string }[]>([]);
  const [newMCP, setNewMCP] = useState<MCPServer>({
    name: "",
    transport: "stdio",
    command_or_url: "",
    args: [],
    env: {},
    enabled: true,
  });
  const [argsText, setArgsText] = useState("");
  const [saveMsg, setSaveMsg] = useState("");

  useEffect(() => {
    if (!open) return;
    setSaveMsg("");
    api.getSettings().then((r) => setSettings(r.settings)).catch(console.error);
    api
      .listMCP()
      .then((r) => {
        setMcpServers(r.servers);
        setMcpTools(r.tools);
      })
      .catch(console.error);
    api
      .getUsage(30)
      .then((r) => setUsage(r.usage))
      .catch(() => {});
  }, [open]);

  if (!settings) {
    return (
      <Modal open={open} onClose={onClose} title="Settings">
        <div className="flex items-center justify-center py-12 text-slate-400">
          <Loader2 className="h-5 w-5 animate-spin mr-2" /> Loading settings...
        </div>
      </Modal>
    );
  }

  const updateProvider = (idx: number, patch: Partial<ProviderConfig>) => {
    const next = [...settings.providers];
    next[idx] = { ...next[idx], ...patch };
    setSettings({ ...settings, providers: next });
  };

  const addCustomProvider = () => {
    const id = "custom-" + Math.random().toString(36).slice(2, 6);
    setSettings({
      ...settings,
      providers: [
        ...settings.providers,
        {
          id,
          name: "Custom OpenAI-Compatible",
          kind: "openai_compat",
          api_key: "",
          base_url: "https://api.deepseek.com/v1",
          default_model: "deepseek-chat",
          enabled: true,
        },
      ],
    });
  };

  const handleSave = async () => {
    setSaving(true);
    setSaveMsg("");
    try {
      const res = await api.saveSettings(settings);
      setSettings(res.settings);
      setSaveMsg("Saved!");
      onSaved?.(res.settings);
      setTimeout(() => setSaveMsg(""), 2500);
    } catch (e) {
      setSaveMsg((e as Error).message);
    } finally {
      setSaving(false);
    }
  };

  const handleTest = async (p: ProviderConfig) => {
    setTestingId(p.id);
    try {
      const res = await api.testProvider(p, p.default_model);
      setTestResult((prev) => ({
        ...prev,
        [p.id]: { ok: res.ok, msg: res.ok ? "Connected!" : res.error || "Failed" },
      }));
    } catch (e) {
      setTestResult((prev) => ({
        ...prev,
        [p.id]: { ok: false, msg: (e as Error).message },
      }));
    } finally {
      setTestingId(null);
    }
  };

  const handleAddMCP = async () => {
    if (!newMCP.name || !newMCP.command_or_url) return;
    await api.saveMCP({
      ...newMCP,
      args: argsText
        .split(" ")
        .map((s) => s.trim())
        .filter(Boolean),
    });
    setNewMCP({
      name: "",
      transport: "stdio",
      command_or_url: "",
      args: [],
      env: {},
      enabled: true,
    });
    setArgsText("");
    const r = await api.listMCP();
    setMcpServers(r.servers);
    setMcpTools(r.tools);
  };

  const handleDeleteMCP = async (id?: string) => {
    if (!id) return;
    await api.deleteMCP(id);
    const r = await api.listMCP();
    setMcpServers(r.servers);
    setMcpTools(r.tools);
  };

  const enabledProviders = settings.providers.filter((p) => p.enabled);

  return (
    <Modal
      open={open}
      onClose={onClose}
      title="Settings"
      description="Configure AI models, role routing, and external MCP tool servers."
    >
      <div className="flex gap-2 border-b border-slate-200 pb-3 mb-5">
        {(
          [
            ["providers", "AI Providers"],
            ["routing", "Model Routing"],
            ["mcp", `MCP Tools (${mcpTools.length})`],
            ["usage", "Usage & Cost"],
          ] as const
        ).map(([k, label]) => (
          <button
            key={k}
            onClick={() => setTab(k)}
            className={`px-3.5 py-1.5 rounded-lg text-sm font-medium transition-colors cursor-pointer ${
              tab === k
                ? "bg-slate-900 text-white"
                : "text-slate-600 hover:bg-slate-100"
            }`}
          >
            {label}
          </button>
        ))}
      </div>

      {tab === "providers" && (
        <div className="space-y-4">
          {settings.providers.map((p, idx) => (
            <div
              key={p.id}
              className="rounded-xl border border-slate-200 bg-slate-50/60 p-4 space-y-3"
            >
              <div className="flex items-center justify-between gap-2">
                <div className="flex items-center gap-2.5">
                  <input
                    type="checkbox"
                    checked={p.enabled}
                    onChange={(e) => updateProvider(idx, { enabled: e.target.checked })}
                    className="h-4 w-4 rounded accent-slate-900"
                  />
                  <span className="font-semibold text-slate-900">{p.name}</span>
                  <Badge>{p.kind}</Badge>
                </div>
                <div className="flex items-center gap-2">
                  {testResult[p.id] && (
                    <Badge variant={testResult[p.id].ok ? "success" : "warn"}>
                      {testResult[p.id].msg}
                    </Badge>
                  )}
                  <Button
                    variant="outline"
                    size="sm"
                    disabled={testingId === p.id}
                    onClick={() => handleTest(p)}
                  >
                    {testingId === p.id ? (
                      <Loader2 className="h-3.5 w-3.5 animate-spin" />
                    ) : (
                      "Test"
                    )}
                  </Button>
                </div>
              </div>

              <div className="grid grid-cols-1 md:grid-cols-2 gap-3">
                <div>
                  <label className="text-xs font-medium text-slate-600 block mb-1">
                    API Key
                  </label>
                  <Input
                    type="password"
                    placeholder="sk-... or API key"
                    value={p.api_key}
                    onChange={(e) =>
                      updateProvider(idx, {
                        api_key: e.target.value,
                        enabled: e.target.value.length > 0 ? true : p.enabled,
                      })
                    }
                  />
                </div>
                <div>
                  <label className="text-xs font-medium text-slate-600 block mb-1">
                    Default Model
                  </label>
                  <Input
                    value={p.default_model}
                    onChange={(e) => updateProvider(idx, { default_model: e.target.value })}
                  />
                </div>
                {(p.kind === "openai_compat" || p.base_url) && (
                  <div className="md:col-span-2">
                    <label className="text-xs font-medium text-slate-600 block mb-1">
                      Base URL
                    </label>
                    <Input
                      value={p.base_url}
                      placeholder="https://openrouter.ai/api/v1 or http://localhost:11434/v1"
                      onChange={(e) => updateProvider(idx, { base_url: e.target.value })}
                    />
                  </div>
                )}
              </div>
            </div>
          ))}

          <Button variant="outline" size="sm" onClick={addCustomProvider}>
            <Plus className="h-3.5 w-3.5" /> Add Custom OpenAI-Compatible Provider
          </Button>
        </div>
      )}

      {tab === "routing" && (
        <div className="space-y-4">
          <p className="text-sm text-slate-500">
            Assign the ideal model to each Harness role. Use a fast model for auto-topic routing
            and a strong model for building Go Web Apps.
          </p>
          {(
            [
              ["Chat Agent", "chat_provider", "chat_model"],
              ["Fast Router & Compactor", "fast_provider", "fast_model"],
              ["Go Web App Builder", "builder_provider", "builder_model"],
              ["Embeddings (pgvector)", "embedding_provider", "embedding_model"],
            ] as const
          ).map(([label, provKey, modelKey]) => (
            <div
              key={label}
              className="grid grid-cols-1 md:grid-cols-2 gap-3 rounded-xl border border-slate-200 p-3.5"
            >
              <div>
                <label className="text-xs font-semibold text-slate-700 block mb-1">
                  {label} — Provider
                </label>
                <select
                  className="h-9 w-full rounded-lg border border-slate-200 bg-white px-3 text-sm"
                  value={settings.routing[provKey]}
                  onChange={(e) =>
                    setSettings({
                      ...settings,
                      routing: { ...settings.routing, [provKey]: e.target.value },
                    })
                  }
                >
                  <option value="">(None / Fallback)</option>
                  {enabledProviders.map((p) => (
                    <option key={p.id} value={p.id}>
                      {p.name}
                    </option>
                  ))}
                </select>
              </div>
              <div>
                <label className="text-xs font-semibold text-slate-700 block mb-1">
                  Model Name
                </label>
                <Input
                  value={settings.routing[modelKey]}
                  placeholder="e.g. gpt-4.1, claude-sonnet-4-5, gemini-2.5-flash"
                  onChange={(e) =>
                    setSettings({
                      ...settings,
                      routing: { ...settings.routing, [modelKey]: e.target.value },
                    })
                  }
                />
              </div>
            </div>
          ))}

          <div className="grid grid-cols-1 md:grid-cols-2 gap-3 pt-2">
            <div>
              <label className="text-xs font-semibold text-slate-700 block mb-1">
                Context Compaction Budget (Tokens)
              </label>
              <Input
                type="number"
                value={settings.context_budget_tokens}
                onChange={(e) =>
                  setSettings({
                    ...settings,
                    context_budget_tokens: Number(e.target.value) || 64000,
                  })
                }
              />
            </div>
            <div className="space-y-2.5 pt-2">
              <label className="flex items-center gap-2.5 text-sm text-slate-700 cursor-pointer">
                <input
                  type="checkbox"
                  checked={settings.developer_mode}
                  onChange={(e) =>
                    setSettings({ ...settings, developer_mode: e.target.checked })
                  }
                  className="h-4 w-4 rounded accent-slate-900"
                />
                Show Developer Mode (Traces, SQL Schemas, Go Source)
              </label>
              <label className="flex items-center gap-2.5 text-sm text-slate-700 cursor-pointer">
                <input
                  type="checkbox"
                  checked={settings.require_mcp_approval}
                  onChange={(e) =>
                    setSettings({ ...settings, require_mcp_approval: e.target.checked })
                  }
                  className="h-4 w-4 rounded accent-slate-900"
                />
                Require Human Approval (HITL) before running external MCP tools
              </label>
            </div>
          </div>
        </div>
      )}

      {tab === "mcp" && (
        <div className="space-y-4">
          <div className="rounded-xl border border-slate-200 p-4 space-y-3 bg-slate-50/60">
            <h3 className="text-sm font-semibold text-slate-800 flex items-center gap-2">
              <Plug className="h-4 w-4" /> Connect MCP Server
            </h3>
            <div className="grid grid-cols-1 md:grid-cols-3 gap-2.5">
              <Input
                placeholder="Name (e.g. filesystem)"
                value={newMCP.name}
                onChange={(e) => setNewMCP({ ...newMCP, name: e.target.value })}
              />
              <select
                className="h-9 rounded-lg border border-slate-200 bg-white px-3 text-sm"
                value={newMCP.transport}
                onChange={(e) =>
                  setNewMCP({ ...newMCP, transport: e.target.value as "stdio" | "http" })
                }
              >
                <option value="stdio">stdio (Local Command)</option>
                <option value="http">HTTP / Streamable MCP</option>
              </select>
              <Input
                placeholder={
                  newMCP.transport === "http" ? "https://mcp.example.com" : "Command (e.g. npx)"
                }
                value={newMCP.command_or_url}
                onChange={(e) => setNewMCP({ ...newMCP, command_or_url: e.target.value })}
              />
            </div>
            {newMCP.transport === "stdio" && (
              <Input
                placeholder="Space-separated args (e.g. -y @modelcontextprotocol/server-memory)"
                value={argsText}
                onChange={(e) => setArgsText(e.target.value)}
              />
            )}
            <Button size="sm" onClick={handleAddMCP}>
              <Plus className="h-3.5 w-3.5" /> Add & Connect Server
            </Button>
          </div>

          <div className="space-y-2">
            {mcpServers.length === 0 ? (
              <p className="text-sm text-slate-400 text-center py-4">
                No MCP servers connected yet.
              </p>
            ) : (
              mcpServers.map((s) => (
                <div
                  key={s.id || s.name}
                  className="flex items-center justify-between rounded-xl border border-slate-200 px-4 py-3"
                >
                  <div>
                    <div className="font-medium text-sm text-slate-900">
                      {s.name} <Badge>{s.transport}</Badge>
                    </div>
                    <div className="text-xs text-slate-500 mt-0.5 font-mono">
                      {s.command_or_url} {s.args?.join(" ")}
                    </div>
                  </div>
                  <Button
                    variant="ghost"
                    size="icon"
                    onClick={() => handleDeleteMCP(s.id)}
                    aria-label="Remove MCP server"
                  >
                    <Trash2 className="h-4 w-4 text-red-500" />
                  </Button>
                </div>
              ))
            )}
          </div>

          {mcpTools.length > 0 && (
            <div className="pt-2">
              <div className="text-xs font-semibold text-slate-500 uppercase mb-2">
                Discovered MCP Tools
              </div>
              <div className="flex flex-wrap gap-1.5">
                {mcpTools.map((t) => (
                  <Badge key={t.name} variant="blue">
                    {t.name}
                  </Badge>
                ))}
              </div>
            </div>
          )}
        </div>
      )}

      {tab === "usage" && (
        <div className="space-y-4">
          {!usage ? (
            <p className="text-sm text-slate-400">No usage recorded yet.</p>
          ) : (
            <>
              <div className="grid grid-cols-3 gap-3">
                <div className="rounded-xl border border-slate-200 p-3.5">
                  <div className="text-[11px] font-semibold uppercase text-slate-400">
                    30-Day Est. Cost
                  </div>
                  <div className="text-xl font-bold text-slate-900 mt-1">
                    ${usage.total_est_cost_usd.toFixed(4)}
                  </div>
                </div>
                <div className="rounded-xl border border-slate-200 p-3.5">
                  <div className="text-[11px] font-semibold uppercase text-slate-400">
                    Total Tokens
                  </div>
                  <div className="text-xl font-bold text-slate-900 mt-1">
                    {(
                      usage.total_prompt_tokens + usage.total_completion_tokens
                    ).toLocaleString()}
                  </div>
                </div>
                <div className="rounded-xl border border-slate-200 p-3.5">
                  <div className="text-[11px] font-semibold uppercase text-slate-400">
                    LLM Calls
                  </div>
                  <div className="text-xl font-bold text-slate-900 mt-1">
                    {usage.total_calls.toLocaleString()}
                  </div>
                </div>
              </div>

              <div className="space-y-2">
                <div className="text-xs font-semibold uppercase text-slate-500">By Model</div>
                {usage.by_model.map((m) => (
                  <div
                    key={`${m.provider}-${m.model}`}
                    className="flex items-center justify-between rounded-lg border border-slate-200 px-3.5 py-2 text-xs"
                  >
                    <div>
                      <span className="font-mono font-semibold text-slate-800">{m.model}</span>
                      <span className="ml-2 text-slate-400">({m.provider})</span>
                    </div>
                    <div className="flex items-center gap-3 font-mono text-slate-600">
                      <span>{m.calls} calls</span>
                      <span>{(m.prompt_tokens + m.completion_tokens).toLocaleString()} tok</span>
                      <span className="font-semibold text-slate-900">
                        ${m.est_cost_usd.toFixed(4)}
                      </span>
                    </div>
                  </div>
                ))}
              </div>

              <div className="space-y-2">
                <div className="text-xs font-semibold uppercase text-slate-500">By Topic</div>
                {usage.by_topic.map((t) => (
                  <div
                    key={t.topic_id || t.topic_title}
                    className="flex items-center justify-between rounded-lg border border-slate-200 px-3.5 py-2 text-xs"
                  >
                    <span className="font-medium text-slate-800">{t.topic_title}</span>
                    <div className="flex items-center gap-3 font-mono text-slate-600">
                      <span>{t.calls} calls</span>
                      <span className="font-semibold text-slate-900">
                        ${t.est_cost_usd.toFixed(4)}
                      </span>
                    </div>
                  </div>
                ))}
              </div>
            </>
          )}
        </div>
      )}

      {(tab === "providers" || tab === "routing") && (
        <div className="mt-6 flex items-center justify-end gap-3 border-t border-slate-200 pt-4">
          {saveMsg && (
            <span className="text-sm text-emerald-600 flex items-center gap-1">
              <Check className="h-4 w-4" /> {saveMsg}
            </span>
          )}
          <Button variant="outline" onClick={onClose}>
            Close
          </Button>
          <Button onClick={handleSave} disabled={saving}>
            {saving && <Loader2 className="h-4 w-4 animate-spin" />}
            Save Changes
          </Button>
        </div>
      )}
    </Modal>
  );
}
