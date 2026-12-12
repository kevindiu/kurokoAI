import { useEffect, useState } from "react";
import {
  api,
  type AuditLog,
  type FallbackRoute,
  type GlobalMemory,
  type MCPServer,
  type NotificationChannel,
  type ProviderConfig,
  type RuntimeSettings,
  type Skill,
  type UsageSummary,
} from "@/lib/api";
import { Badge, Button, Input, Modal } from "@/components/ui/primitives";
import { TuningPanel } from "@/components/TuningPanel";
import { Bell, Brain, Check, Loader2, Pin, Plus, ShieldCheck, Sparkles, Trash2, Plug } from "lucide-react";

export function SettingsModal({
  open,
  onClose,
  onSaved,
}: {
  open: boolean;
  onClose: () => void;
  onSaved?: (s: RuntimeSettings) => void;
}) {
  const [tab, setTab] = useState<
    "providers" | "routing" | "tuning" | "skills" | "memory" | "mcp" | "notifications" | "usage" | "audit"
  >("providers");
  const [settings, setSettings] = useState<RuntimeSettings | null>(null);
  const [skills, setSkills] = useState<Skill[]>([]);
  const [newSkill, setNewSkill] = useState<Skill>({
    slug: "",
    name: "",
    description: "",
    icon: "⚡",
    prompt_template: "{{input}}",
    system_prompt: "",
    enabled: true,
  });
  const [globalMems, setGlobalMems] = useState<GlobalMemory[]>([]);
  const [newGlobalMem, setNewGlobalMem] = useState<GlobalMemory>({
    category: "preference",
    content: "",
    pinned: false,
  });
  const [usage, setUsage] = useState<UsageSummary | null>(null);
  const [channels, setChannels] = useState<NotificationChannel[]>([]);
  const [auditLogs, setAuditLogs] = useState<AuditLog[]>([]);
  const [newChannel, setNewChannel] = useState<NotificationChannel>({
    name: "",
    kind: "telegram",
    config: {},
    enabled: true,
  });
  const [notifTestMsg, setNotifTestMsg] = useState<Record<string, string>>({});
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
    api
      .listNotifications()
      .then((r) => setChannels(r.channels))
      .catch(() => {});
    api
      .listAuditLogs(100)
      .then((r) => setAuditLogs(r.logs))
      .catch(() => {});
    api
      .listSkills(false)
      .then((r) => setSkills(r.skills || []))
      .catch(() => {});
    api
      .listGlobalMemories()
      .then((r) => setGlobalMems(r.memories || []))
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
      <div className="flex flex-wrap gap-1.5 border-b border-slate-200 pb-3 mb-5">
        {(
          [
            ["providers", "Providers"],
            ["routing", "Routing"],
            ["tuning", "Tuning"],
            ["skills", `Skills (${skills.length})`],
            ["memory", `Memory (${globalMems.length})`],
            ["mcp", `MCP (${mcpTools.length})`],
            ["notifications", `Alerts (${channels.length})`],
            ["usage", "Usage"],
            ["audit", "Audit"],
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
              <label className="flex items-center gap-2.5 text-sm text-slate-700 cursor-pointer">
                <input
                  type="checkbox"
                  checked={settings.routing.enable_prompt_cache ?? true}
                  onChange={(e) =>
                    setSettings({
                      ...settings,
                      routing: { ...settings.routing, enable_prompt_cache: e.target.checked },
                    })
                  }
                  className="h-4 w-4 rounded accent-slate-900"
                />
                Enable Prompt Caching (Anthropic ephemeral cache — saves 50–80% input tokens)
              </label>
            </div>
          </div>

          {/* Resilience: Retries & Fallback Chain */}
          <div className="rounded-xl border border-slate-200 bg-slate-50/70 p-4 space-y-3">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div>
                <h4 className="text-sm font-semibold text-slate-900">
                  Fallback Chain &amp; Automatic Retries
                </h4>
                <p className="text-xs text-slate-500">
                  Automatically retry transient 429/5xx errors and seamlessly fail over to backup models.
                </p>
              </div>
              <div className="flex items-center gap-2">
                <label className="text-xs font-medium text-slate-600">Retries:</label>
                <Input
                  type="number"
                  min={0}
                  max={5}
                  className="h-8 w-16 text-xs font-mono"
                  value={settings.routing.retry_attempts ?? 2}
                  onChange={(e) =>
                    setSettings({
                      ...settings,
                      routing: {
                        ...settings.routing,
                        retry_attempts: Math.max(0, Math.min(5, Number(e.target.value) || 0)),
                      },
                    })
                  }
                />
              </div>
            </div>

            <div className="space-y-2">
              {(settings.routing.fallbacks || []).map((fb: FallbackRoute, idx: number) => (
                <div key={idx} className="grid grid-cols-1 sm:grid-cols-12 gap-2 items-center">
                  <select
                    className="sm:col-span-5 h-9 rounded-lg border border-slate-200 bg-white px-2.5 text-xs"
                    value={fb.provider}
                    onChange={(e) => {
                      const next = [...(settings.routing.fallbacks || [])];
                      next[idx] = { ...next[idx], provider: e.target.value };
                      setSettings({
                        ...settings,
                        routing: { ...settings.routing, fallbacks: next },
                      });
                    }}
                  >
                    <option value="">Select backup provider...</option>
                    {enabledProviders.map((p) => (
                      <option key={p.id} value={p.id}>
                        {p.name}
                      </option>
                    ))}
                  </select>
                  <Input
                    className="sm:col-span-6 h-9 text-xs"
                    placeholder="Backup model (blank = provider default)"
                    value={fb.model}
                    onChange={(e) => {
                      const next = [...(settings.routing.fallbacks || [])];
                      next[idx] = { ...next[idx], model: e.target.value };
                      setSettings({
                        ...settings,
                        routing: { ...settings.routing, fallbacks: next },
                      });
                    }}
                  />
                  <Button
                    variant="ghost"
                    size="icon"
                    className="sm:col-span-1"
                    onClick={() => {
                      const next = (settings.routing.fallbacks || []).filter((_, i) => i !== idx);
                      setSettings({
                        ...settings,
                        routing: { ...settings.routing, fallbacks: next },
                      });
                    }}
                  >
                    <Trash2 className="h-3.5 w-3.5 text-slate-400 hover:text-red-500" />
                  </Button>
                </div>
              ))}
              <Button
                variant="outline"
                size="sm"
                onClick={() =>
                  setSettings({
                    ...settings,
                    routing: {
                      ...settings.routing,
                      fallbacks: [
                        ...(settings.routing.fallbacks || []),
                        { provider: enabledProviders[0]?.id || "", model: "" },
                      ],
                    },
                  })
                }
              >
                <Plus className="h-3.5 w-3.5" /> Add Fallback Route
              </Button>
            </div>
          </div>
        </div>
      )}

      {tab === "tuning" && (
        <TuningPanel
          settings={settings}
          onChange={setSettings}
          onResetDefaults={async () => {
            if (!confirm("Reset all Harness, Topic, Builder, and Runtime parameters to defaults? (API keys are preserved.)")) {
              return;
            }
            const res = await api.resetSettingsDefaults();
            setSettings(res.settings);
            setSaveMsg("Defaults restored!");
            setTimeout(() => setSaveMsg(""), 2500);
          }}
        />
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

      {tab === "notifications" && (
        <div className="space-y-4">
          <div className="rounded-xl border border-slate-200 bg-slate-50/60 p-4 space-y-3">
            <h3 className="text-sm font-semibold text-slate-800 flex items-center gap-2">
              <Bell className="h-4 w-4 text-blue-600" /> Add Outbound Notification Channel
            </h3>
            <p className="text-xs text-slate-500">
              Used by Cron Jobs, Crash-Loop Alerts, AI <code className="font-mono">send_notification</code>, and Topic Apps calling <code className="font-mono">app.Notify()</code>.
            </p>
            <div className="grid grid-cols-1 md:grid-cols-2 gap-2.5">
              <Input
                placeholder="Channel Name (e.g. My Telegram)"
                value={newChannel.name}
                onChange={(e) => setNewChannel({ ...newChannel, name: e.target.value })}
              />
              <select
                className="h-9 rounded-lg border border-slate-200 bg-white px-3 text-sm"
                value={newChannel.kind}
                onChange={(e) =>
                  setNewChannel({
                    ...newChannel,
                    kind: e.target.value as NotificationChannel["kind"],
                    config: {},
                  })
                }
              >
                <option value="telegram">Telegram Bot</option>
                <option value="discord">Discord Webhook</option>
                <option value="slack">Slack Incoming Webhook</option>
                <option value="ntfy">ntfy.sh Topic</option>
                <option value="webhook">Generic JSON Webhook</option>
              </select>
            </div>

            {newChannel.kind === "telegram" && (
              <div className="grid grid-cols-1 md:grid-cols-2 gap-2.5">
                <Input
                  type="password"
                  placeholder="Bot Token (from @BotFather)"
                  value={newChannel.config.bot_token || ""}
                  onChange={(e) =>
                    setNewChannel({
                      ...newChannel,
                      config: { ...newChannel.config, bot_token: e.target.value },
                    })
                  }
                />
                <Input
                  placeholder="Chat ID (e.g. 123456789)"
                  value={newChannel.config.chat_id || ""}
                  onChange={(e) =>
                    setNewChannel({
                      ...newChannel,
                      config: { ...newChannel.config, chat_id: e.target.value },
                    })
                  }
                />
              </div>
            )}

            {(newChannel.kind === "discord" ||
              newChannel.kind === "slack" ||
              newChannel.kind === "webhook") && (
              <Input
                type="password"
                placeholder="Webhook URL (https://...)"
                value={newChannel.config.webhook_url || ""}
                onChange={(e) =>
                  setNewChannel({
                    ...newChannel,
                    config: { ...newChannel.config, webhook_url: e.target.value },
                  })
                }
              />
            )}

            {newChannel.kind === "ntfy" && (
              <Input
                placeholder="ntfy Topic URL (e.g. https://ntfy.sh/my-private-topic)"
                value={newChannel.config.topic_url || ""}
                onChange={(e) =>
                  setNewChannel({
                    ...newChannel,
                    config: { ...newChannel.config, topic_url: e.target.value },
                  })
                }
              />
            )}

            <Button
              size="sm"
              onClick={async () => {
                if (!newChannel.name.trim()) return;
                const res = await api.saveNotification(newChannel);
                setChannels(res.channels);
                setNewChannel({ name: "", kind: "telegram", config: {}, enabled: true });
              }}
            >
              <Plus className="h-3.5 w-3.5" /> Save Channel
            </Button>
          </div>

          <div className="space-y-2">
            {channels.length === 0 ? (
              <p className="text-sm text-slate-400 text-center py-4">
                No notification channels configured yet.
              </p>
            ) : (
              channels.map((ch) => (
                <div
                  key={ch.id || ch.name}
                  className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-slate-200 px-4 py-3 text-xs"
                >
                  <div>
                    <span className="font-semibold text-sm text-slate-900">{ch.name}</span>{" "}
                    <Badge variant="blue">{ch.kind}</Badge>
                    {notifTestMsg[ch.name] && (
                      <span className="ml-2 text-emerald-600">{notifTestMsg[ch.name]}</span>
                    )}
                  </div>
                  <div className="flex items-center gap-1.5">
                    <Button
                      variant="outline"
                      size="sm"
                      onClick={async () => {
                        const r = await api.testNotification(ch);
                        setNotifTestMsg((prev) => ({
                          ...prev,
                          [ch.name]: r.ok ? "Sent!" : r.error || "Failed",
                        }));
                      }}
                    >
                      Send Test
                    </Button>
                    <Button
                      variant="ghost"
                      size="icon"
                      onClick={async () => {
                        if (!ch.id) return;
                        await api.deleteNotification(ch.id);
                        const r = await api.listNotifications();
                        setChannels(r.channels);
                      }}
                    >
                      <Trash2 className="h-4 w-4 text-red-500" />
                    </Button>
                  </div>
                </div>
              ))
            )}
          </div>
        </div>
      )}

      {tab === "audit" && (
        <div className="space-y-3">
          <div className="flex items-center justify-between">
            <h3 className="text-sm font-semibold text-slate-800 flex items-center gap-2">
              <ShieldCheck className="h-4 w-4 text-emerald-600" /> Security Audit Trail
            </h3>
            <Button
              variant="outline"
              size="sm"
              onClick={() => api.listAuditLogs(100).then((r) => setAuditLogs(r.logs))}
            >
              Refresh
            </Button>
          </div>
          {auditLogs.length === 0 ? (
            <p className="text-sm text-slate-400 text-center py-6">
              No security events recorded yet.
            </p>
          ) : (
            <div className="space-y-1.5 max-h-[50vh] overflow-y-auto">
              {auditLogs.map((a) => (
                <div
                  key={a.id}
                  className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-slate-200 px-3 py-2 text-xs"
                >
                  <div className="flex flex-wrap items-center gap-2">
                    <Badge
                      variant={
                        a.action.includes("failed") ||
                        a.action.includes("circuit") ||
                        a.action.includes("denied")
                          ? "warn"
                          : "default"
                      }
                    >
                      {a.action}
                    </Badge>
                    <span className="font-mono text-slate-800">{a.target}</span>
                    {a.detail && <span className="text-slate-500">{a.detail}</span>}
                  </div>
                  <div className="text-[11px] text-slate-400 font-mono">
                    {a.actor} · {new Date(a.created_at).toLocaleString()}
                  </div>
                </div>
              ))}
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

      {tab === "skills" && (
        <div className="space-y-4">
          <p className="text-sm text-slate-500">
            Create reusable Slash Commands (type <code className="font-mono">/slug</code> in any chat) with custom prompt templates (<code className="font-mono">{"{{input}}"}</code>) and system instructions.
          </p>

          <div className="rounded-xl border border-slate-200 bg-slate-50/70 p-4 space-y-2.5">
            <div className="text-xs font-semibold uppercase text-slate-500 flex items-center gap-1.5">
              <Sparkles className="h-3.5 w-3.5 text-indigo-600" /> Add or Update Skill
            </div>
            <div className="grid grid-cols-1 sm:grid-cols-6 gap-2">
              <Input
                className="sm:col-span-1 text-center"
                placeholder="⚡"
                value={newSkill.icon}
                onChange={(e) => setNewSkill({ ...newSkill, icon: e.target.value })}
              />
              <Input
                className="sm:col-span-2 font-mono text-xs"
                placeholder="slug (e.g. receipt-scan)"
                value={newSkill.slug}
                onChange={(e) => setNewSkill({ ...newSkill, slug: e.target.value })}
              />
              <Input
                className="sm:col-span-3 text-xs"
                placeholder="Display name"
                value={newSkill.name}
                onChange={(e) => setNewSkill({ ...newSkill, name: e.target.value })}
              />
            </div>
            <Input
              className="text-xs"
              placeholder="Short description shown in / autocomplete"
              value={newSkill.description}
              onChange={(e) => setNewSkill({ ...newSkill, description: e.target.value })}
            />
            <textarea
              rows={2}
              className="w-full rounded-lg border border-slate-200 bg-white p-2 text-xs font-mono"
              placeholder="Prompt template — use {{input}} for text typed after /slug"
              value={newSkill.prompt_template}
              onChange={(e) => setNewSkill({ ...newSkill, prompt_template: e.target.value })}
            />
            <textarea
              rows={2}
              className="w-full rounded-lg border border-slate-200 bg-white p-2 text-xs"
              placeholder="Optional extra system prompt instructions for this skill..."
              value={newSkill.system_prompt}
              onChange={(e) => setNewSkill({ ...newSkill, system_prompt: e.target.value })}
            />
            <Button
              size="sm"
              disabled={!newSkill.slug.trim() && !newSkill.name.trim()}
              onClick={async () => {
                const res = await api.saveSkill(newSkill);
                setSkills(res.skills || []);
                setNewSkill({
                  slug: "",
                  name: "",
                  description: "",
                  icon: "⚡",
                  prompt_template: "{{input}}",
                  system_prompt: "",
                  enabled: true,
                });
              }}
            >
              <Plus className="h-3.5 w-3.5" /> Save Skill
            </Button>
          </div>

          <div className="space-y-2">
            {skills.map((sk) => (
              <div
                key={sk.id || sk.slug}
                className="flex items-start justify-between gap-3 rounded-xl border border-slate-200 bg-white p-3.5"
              >
                <div className="min-w-0 space-y-1">
                  <div className="flex items-center gap-2 flex-wrap">
                    <span>{sk.icon || "⚡"}</span>
                    <code className="font-mono text-xs font-semibold text-indigo-700 bg-indigo-50 px-1.5 py-0.5 rounded">
                      /{sk.slug}
                    </code>
                    <span className="text-sm font-semibold text-slate-900">{sk.name}</span>
                    <Badge variant={sk.enabled ? "success" : "warn"}>
                      {sk.enabled ? "enabled" : "disabled"}
                    </Badge>
                  </div>
                  {sk.description && <p className="text-xs text-slate-500">{sk.description}</p>}
                </div>
                <div className="flex items-center gap-1 shrink-0">
                  <Button
                    variant="outline"
                    size="sm"
                    onClick={async () => {
                      const res = await api.saveSkill({ ...sk, enabled: !sk.enabled });
                      setSkills(res.skills || []);
                    }}
                  >
                    {sk.enabled ? "Disable" : "Enable"}
                  </Button>
                  <Button
                    variant="ghost"
                    size="icon"
                    onClick={async () => {
                      if (!sk.id) return;
                      await api.deleteSkill(sk.id);
                      const r = await api.listSkills(false);
                      setSkills(r.skills || []);
                    }}
                  >
                    <Trash2 className="h-3.5 w-3.5 text-slate-400 hover:text-red-500" />
                  </Button>
                </div>
              </div>
            ))}
          </div>
        </div>
      )}

      {tab === "memory" && (
        <div className="space-y-4">
          <p className="text-sm text-slate-500">
            Global Profile Memories apply automatically across <strong>every Topic Space</strong> (e.g. your location, preferred language/currency, dietary restrictions, or coding style).
          </p>

          <div className="flex flex-wrap items-center gap-2 rounded-xl border border-slate-200 bg-slate-50/70 p-3">
            <select
              className="h-9 rounded-lg border border-slate-200 bg-white px-2.5 text-xs"
              value={newGlobalMem.category}
              onChange={(e) => setNewGlobalMem({ ...newGlobalMem, category: e.target.value })}
            >
              <option value="preference">preference</option>
              <option value="profile">profile</option>
              <option value="workflow">workflow</option>
              <option value="constraint">constraint</option>
            </select>
            <Input
              className="flex-1 min-w-[200px]"
              placeholder="e.g. I live in Hong Kong, prefer Cantonese & HKD, and love clean minimalist UIs"
              value={newGlobalMem.content}
              onChange={(e) => setNewGlobalMem({ ...newGlobalMem, content: e.target.value })}
            />
            <Button
              size="sm"
              disabled={!newGlobalMem.content.trim()}
              onClick={async () => {
                const res = await api.saveGlobalMemory(newGlobalMem);
                setGlobalMems(res.memories || []);
                setNewGlobalMem({ category: "preference", content: "", pinned: false });
              }}
            >
              <Plus className="h-3.5 w-3.5" /> Add Memory
            </Button>
          </div>

          <div className="space-y-2">
            {globalMems.length === 0 ? (
              <div className="rounded-xl border border-dashed border-slate-200 p-8 text-center text-xs text-slate-400">
                <Brain className="h-5 w-5 mx-auto mb-1.5 text-slate-300" />
                No global profile memories yet.
              </div>
            ) : (
              globalMems.map((m) => (
                <div
                  key={m.id}
                  className="flex items-start justify-between gap-3 rounded-xl border border-slate-200 bg-white p-3"
                >
                  <div className="space-y-1 min-w-0">
                    <div className="flex items-center gap-1.5">
                      <Badge>{m.category}</Badge>
                      {m.pinned && <Badge variant="success">Pinned</Badge>}
                    </div>
                    <p className="text-xs text-slate-700 whitespace-pre-wrap">{m.content}</p>
                  </div>
                  <div className="flex items-center gap-1 shrink-0">
                    <button
                      onClick={async () => {
                        const res = await api.saveGlobalMemory({ ...m, pinned: !m.pinned });
                        setGlobalMems(res.memories || []);
                      }}
                      title={m.pinned ? "Unpin" : "Pin"}
                      className={`p-1.5 rounded hover:bg-slate-100 cursor-pointer ${
                        m.pinned ? "text-amber-500" : "text-slate-400"
                      }`}
                    >
                      <Pin className="h-3.5 w-3.5" />
                    </button>
                    <button
                      onClick={async () => {
                        if (!m.id) return;
                        await api.deleteGlobalMemory(m.id);
                        const r = await api.listGlobalMemories();
                        setGlobalMems(r.memories || []);
                      }}
                      title="Delete"
                      className="p-1.5 rounded text-slate-400 hover:bg-red-50 hover:text-red-600 cursor-pointer"
                    >
                      <Trash2 className="h-3.5 w-3.5" />
                    </button>
                  </div>
                </div>
              ))
            )}
          </div>
        </div>
      )}

      {(tab === "providers" || tab === "routing" || tab === "tuning") && (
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
