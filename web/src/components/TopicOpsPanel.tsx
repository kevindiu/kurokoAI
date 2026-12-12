import { useCallback, useEffect, useRef, useState } from "react";
import {
  api,
  type GitCommit,
  type ProcessStats,
  type TableSchema,
  type Topic,
  type TopicSecret,
  type TopicWebhook,
} from "@/lib/api";
import { Badge, Button, Input } from "@/components/ui/primitives";
import {
  Check,
  Copy,
  Download,
  GitCommitHorizontal,
  KeyRound,
  Moon,
  Play,
  Plus,
  RefreshCw,
  Terminal,
  Trash2,
  Webhook,
} from "lucide-react";

// --- 1. Embedded Git & Visual Diff Panel ---

export function GitPanel({ topic }: { topic: Topic }) {
  const [commits, setCommits] = useState<GitCommit[]>([]);
  const [fromRef, setFromRef] = useState("");
  const [toRef, setToRef] = useState("HEAD");
  const [diffText, setDiffText] = useState("");

  useEffect(() => {
    api
      .gitLog(topic.id)
      .then((r) => {
        setCommits(r.commits);
        if (r.commits.length >= 2) {
          setFromRef(r.commits[1].tag || r.commits[1].short_hash);
          setToRef(r.commits[0].tag || r.commits[0].short_hash);
        } else if (r.commits.length === 1) {
          setFromRef("");
          setToRef(r.commits[0].tag || r.commits[0].short_hash);
        }
      })
      .catch(() => {});
  }, [topic.id, topic.app_version]);

  useEffect(() => {
    if (commits.length === 0) return;
    api
      .gitDiff(topic.id, fromRef, toRef)
      .then((r) => setDiffText(r.diff))
      .catch(() => setDiffText(""));
  }, [topic.id, fromRef, toRef, commits.length]);

  return (
    <div className="flex h-full flex-col overflow-hidden">
      <div className="flex flex-wrap items-center justify-between gap-2 border-b border-slate-200 px-4 py-2.5 bg-slate-50/70">
        <div className="flex items-center gap-2 text-xs">
          <span className="font-semibold text-slate-700">Compare:</span>
          <select
            className="h-7 rounded border border-slate-200 bg-white px-2 text-xs font-mono"
            value={fromRef}
            onChange={(e) => setFromRef(e.target.value)}
          >
            <option value="">(Parent / Initial)</option>
            {commits.map((c) => (
              <option key={c.hash} value={c.tag || c.short_hash}>
                {c.tag ? `${c.tag} (${c.short_hash})` : c.short_hash}
              </option>
            ))}
          </select>
          <span className="text-slate-400">→</span>
          <select
            className="h-7 rounded border border-slate-200 bg-white px-2 text-xs font-mono"
            value={toRef}
            onChange={(e) => setToRef(e.target.value)}
          >
            {commits.map((c) => (
              <option key={c.hash} value={c.tag || c.short_hash}>
                {c.tag ? `${c.tag} (${c.short_hash})` : c.short_hash}
              </option>
            ))}
          </select>
        </div>
        <a
          href={`/api/topics/${topic.id}/git/archive`}
          className="inline-flex h-7 items-center gap-1 rounded-md border border-slate-200 bg-white px-2.5 text-xs font-medium text-slate-700 hover:bg-slate-50"
        >
          <Download className="h-3.5 w-3.5" /> Export Git Repo (.zip)
        </a>
      </div>

      <div className="grid grid-cols-1 md:grid-cols-3 flex-1 overflow-hidden">
        <div className="border-r border-slate-200 overflow-y-auto p-3 space-y-1.5">
          <div className="text-[11px] font-semibold uppercase text-slate-400 px-1">
            Commits ({commits.length})
          </div>
          {commits.map((c) => (
            <button
              key={c.hash}
              onClick={() => {
                setFromRef("");
                setToRef(c.tag || c.short_hash);
              }}
              className="w-full text-left rounded-lg border border-slate-200 p-2.5 hover:bg-slate-50 cursor-pointer space-y-1"
            >
              <div className="flex items-center gap-1.5">
                <GitCommitHorizontal className="h-3.5 w-3.5 text-slate-400 shrink-0" />
                <code className="text-[11px] font-mono text-blue-600">{c.short_hash}</code>
                {c.tag && <Badge variant="blue">{c.tag}</Badge>}
              </div>
              <div className="text-xs text-slate-800 line-clamp-2">{c.message}</div>
              <div className="text-[10px] text-slate-400">
                {new Date(c.date).toLocaleString()}
              </div>
            </button>
          ))}
        </div>

        <div className="md:col-span-2 overflow-auto bg-slate-950 p-3 font-mono text-[11px] leading-relaxed">
          {!diffText ? (
            <div className="text-slate-500 p-4">No diff available yet.</div>
          ) : (
            diffText.split("\n").map((line, i) => {
              let cls = "text-slate-300";
              if (line.startsWith("+") && !line.startsWith("+++")) {
                cls = "bg-emerald-950/70 text-emerald-300";
              } else if (line.startsWith("-") && !line.startsWith("---")) {
                cls = "bg-red-950/70 text-red-300";
              } else if (line.startsWith("@@")) {
                cls = "text-sky-400";
              }
              return (
                <div key={i} className={`whitespace-pre px-1.5 ${cls}`}>
                  {line || " "}
                </div>
              );
            })
          )}
        </div>
      </div>
    </div>
  );
}

// --- 2. Live Logs & Process Observability Panel ---

export function RuntimeLogsPanel({ topic }: { topic: Topic }) {
  const [stats, setStats] = useState<ProcessStats | null>(null);
  const [logs, setLogs] = useState("");
  const [busy, setBusy] = useState(false);
  const logBottomRef = useRef<HTMLDivElement>(null);

  const fetchStatus = useCallback(() => {
    api
      .runtimeStatus(topic.id)
      .then((r) => setStats(r.status))
      .catch(() => {});
  }, [topic.id]);

  useEffect(() => {
    fetchStatus();
    const timer = setInterval(fetchStatus, 5000);
    return () => clearInterval(timer);
  }, [fetchStatus]);

  useEffect(() => {
    setLogs("");
    const es = new EventSource(`/api/topics/${topic.id}/runtime/logs`);
    es.addEventListener("log", (ev: MessageEvent) => {
      try {
        const parsed = JSON.parse(ev.data) as { chunk?: string };
        if (parsed.chunk) {
          setLogs((prev) => (prev + parsed.chunk).slice(-60000));
        }
      } catch {
        // ignore
      }
    });
    return () => es.close();
  }, [topic.id]);

  useEffect(() => {
    logBottomRef.current?.scrollIntoView({ behavior: "smooth" });
  }, [logs]);

  const handleRestart = async () => {
    setBusy(true);
    try {
      const r = await api.runtimeRestart(topic.id);
      setStats(r.status);
    } finally {
      setBusy(false);
    }
  };

  const handleSleep = async () => {
    setBusy(true);
    try {
      const r = await api.runtimeSleep(topic.id);
      setStats(r.status);
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="flex h-full flex-col overflow-hidden">
      {stats?.circuit_open && (
        <div className="flex flex-wrap items-center justify-between gap-2 bg-red-50 border-b border-red-200 px-4 py-2.5 text-xs text-red-800">
          <span>
            <strong>Crash-Loop Circuit Breaker Tripped</strong> ({stats.crash_count} crashes in 60s). App auto-restart paused to protect host.
          </span>
          <Button size="sm" variant="destructive" disabled={busy} onClick={handleRestart}>
            Reset &amp; Restart
          </Button>
        </div>
      )}

      <div className="flex flex-wrap items-center justify-between gap-2 border-b border-slate-200 px-4 py-2.5 bg-slate-50/70">
        <div className="flex flex-wrap items-center gap-2 text-xs">
          {stats?.circuit_open ? (
            <Badge variant="warn">Circuit Open</Badge>
          ) : stats?.running ? (
            <Badge variant="success">Running (PID {stats.pid})</Badge>
          ) : (
            <Badge>Sleeping (0 MB)</Badge>
          )}
          {stats?.running && (
            <>
              <span className="text-slate-600">
                RAM: <strong>{(stats.rss_kb / 1024).toFixed(1)} MB</strong> / {stats.mem_limit || "128MiB"}
              </span>
              <span className="text-slate-600">
                Uptime: <strong>{stats.uptime_seconds}s</strong>
              </span>
            </>
          )}
          <span className="text-slate-500">Cold starts: {stats?.cold_starts ?? 0}</span>
        </div>

        <div className="flex items-center gap-1.5">
          <Button variant="outline" size="sm" disabled={busy} onClick={handleRestart}>
            <RefreshCw className="h-3.5 w-3.5" /> Restart
          </Button>
          <Button variant="outline" size="sm" disabled={busy || !stats?.running} onClick={handleSleep}>
            <Moon className="h-3.5 w-3.5" /> Sleep
          </Button>
        </div>
      </div>

      <div className="flex-1 overflow-auto bg-slate-950 p-4 font-mono text-xs text-slate-200">
        <div className="flex items-center gap-2 text-slate-400 mb-2 text-[11px]">
          <Terminal className="h-3.5 w-3.5" /> Live SSE Tail — /data/apps/{topic.slug}/runtime.log
        </div>
        <pre className="whitespace-pre-wrap break-all">
          {logs || "Waiting for app runtime logs..."}
        </pre>
        <div ref={logBottomRef} />
      </div>
    </div>
  );
}

// --- 3. SQL Playground & Data Export Panel ---

export function SQLPlaygroundPanel({
  topic,
  tables,
  developerMode,
}: {
  topic: Topic;
  tables: TableSchema[] | null;
  developerMode: boolean;
}) {
  const [sql, setSql] = useState("");
  const [allowWrite, setAllowWrite] = useState(false);
  const [cols, setCols] = useState<string[]>([]);
  const [rows, setRows] = useState<unknown[][]>([]);
  const [affected, setAffected] = useState<number | null>(null);
  const [err, setErr] = useState("");
  const [running, setRunning] = useState(false);

  useEffect(() => {
    if (tables && tables.length > 0 && !sql) {
      setSql(`SELECT * FROM ${tables[0].schema}.${tables[0].table} LIMIT 50;`);
    }
  }, [tables, sql]);

  const handleRun = async () => {
    if (!sql.trim()) return;
    setRunning(true);
    setErr("");
    try {
      const res = await api.runTopicSQL(topic.id, sql, allowWrite);
      setCols(res.columns);
      setRows(res.rows);
      setAffected(res.rows_affected);
    } catch (e) {
      setErr((e as Error).message);
    } finally {
      setRunning(false);
    }
  };

  return (
    <div className="h-full overflow-y-auto p-4 space-y-4">
      {/* 1-Click Data Export Bar */}
      <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-slate-200 bg-slate-50/70 p-3">
        <div>
          <div className="text-xs font-semibold text-slate-800">Export Topic Data</div>
          <div className="text-[11px] text-slate-500 font-mono">
            DB: {topic.app_db_name || "(none yet)"}
          </div>
        </div>
        {topic.app_db_name && (
          <div className="flex flex-wrap gap-1.5">
            <a
              href={`/api/topics/${topic.id}/db/export?format=csv`}
              className="inline-flex h-7 items-center gap-1 rounded-md border border-slate-200 bg-white px-2.5 text-xs font-medium text-slate-700 hover:bg-slate-50"
            >
              <Download className="h-3 w-3" /> CSV
            </a>
            <a
              href={`/api/topics/${topic.id}/db/export?format=json`}
              className="inline-flex h-7 items-center gap-1 rounded-md border border-slate-200 bg-white px-2.5 text-xs font-medium text-slate-700 hover:bg-slate-50"
            >
              <Download className="h-3 w-3" /> JSON
            </a>
            <a
              href={`/api/topics/${topic.id}/db/export?format=sql`}
              className="inline-flex h-7 items-center gap-1 rounded-md border border-slate-200 bg-white px-2.5 text-xs font-medium text-slate-700 hover:bg-slate-50"
            >
              <Download className="h-3 w-3" /> SQL Dump
            </a>
          </div>
        )}
      </div>

      {/* Schema Browser */}
      {tables && tables.length > 0 && (
        <div className="grid grid-cols-1 sm:grid-cols-2 gap-2.5">
          {tables.map((t) => (
            <div
              key={`${t.schema}.${t.table}`}
              onClick={() => setSql(`SELECT * FROM ${t.schema}.${t.table} LIMIT 50;`)}
              className="rounded-xl border border-slate-200 p-3 hover:border-slate-300 cursor-pointer"
            >
              <div className="flex items-center justify-between mb-1.5">
                <span className="font-mono text-xs font-semibold text-slate-900">
                  {t.schema}.{t.table}
                </span>
                <Badge>{t.row_count} rows</Badge>
              </div>
              <div className="space-y-0.5">
                {t.columns.map((c) => (
                  <div
                    key={c.name}
                    className="flex items-center justify-between text-[11px] font-mono text-slate-600"
                  >
                    <span>{c.name}</span>
                    <span className="text-slate-400">{c.data_type}</span>
                  </div>
                ))}
              </div>
            </div>
          ))}
        </div>
      )}

      {/* SQL Playground (Developer Mode) */}
      {developerMode && topic.app_db_name && (
        <div className="space-y-2.5">
          <div className="flex items-center justify-between">
            <span className="text-xs font-semibold text-slate-800">SQL Playground</span>
            <label className="flex items-center gap-1.5 text-xs text-slate-600 cursor-pointer">
              <input
                type="checkbox"
                checked={allowWrite}
                onChange={(e) => setAllowWrite(e.target.checked)}
                className="h-3.5 w-3.5 accent-amber-600"
              />
              Allow Write (INSERT/UPDATE/DELETE)
            </label>
          </div>
          <textarea
            rows={4}
            value={sql}
            onChange={(e) => setSql(e.target.value)}
            placeholder="SELECT * FROM ..."
            className="w-full rounded-xl border border-slate-200 bg-slate-950 p-3 font-mono text-xs text-slate-100 focus:outline-none"
          />
          <div className="flex items-center gap-2">
            <Button size="sm" disabled={running} onClick={handleRun}>
              <Play className="h-3.5 w-3.5" /> Run Query
            </Button>
            {affected !== null && (
              <span className="text-xs text-slate-500">
                {rows.length} rows returned · {affected} affected
              </span>
            )}
          </div>
          {err && (
            <div className="rounded-lg border border-red-200 bg-red-50 p-2.5 text-xs text-red-700 font-mono">
              {err}
            </div>
          )}
          {cols.length > 0 && (
            <div className="overflow-x-auto rounded-xl border border-slate-200">
              <table className="w-full text-left text-xs">
                <thead className="bg-slate-50 border-b border-slate-200">
                  <tr>
                    {cols.map((c) => (
                      <th key={c} className="px-3 py-2 font-mono font-semibold text-slate-600">
                        {c}
                      </th>
                    ))}
                  </tr>
                </thead>
                <tbody>
                  {rows.map((r, ri) => (
                    <tr key={ri} className="border-b border-slate-100 last:border-0">
                      {r.map((cell, ci) => (
                        <td key={ci} className="px-3 py-1.5 font-mono text-slate-700">
                          {cell === null ? "NULL" : String(cell)}
                        </td>
                      ))}
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </div>
      )}
    </div>
  );
}

// --- 4. Secrets Vault & Inbound Webhooks Panel ---

export function SecretsWebhooksPanel({ topic }: { topic: Topic }) {
  const [secrets, setSecrets] = useState<TopicSecret[]>([]);
  const [secKey, setSecKey] = useState("");
  const [secVal, setSecVal] = useState("");

  const [hooks, setHooks] = useState<TopicWebhook[]>([]);
  const [hookName, setHookName] = useState("");
  const [hookType, setHookType] = useState<"app_webhook" | "agent_prompt">("app_webhook");
  const [hookTarget, setHookTarget] = useState("/_webhook");
  const [copiedId, setCopiedId] = useState<string | null>(null);

  const loadAll = useCallback(async () => {
    api.listSecrets(topic.id).then((r) => setSecrets(r.secrets)).catch(() => {});
    api.listWebhooks(topic.id).then((r) => setHooks(r.webhooks)).catch(() => {});
  }, [topic.id]);

  useEffect(() => {
    loadAll();
  }, [loadAll]);

  const handleAddSecret = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!secKey.trim() || !secVal.trim()) return;
    await api.upsertSecret(topic.id, secKey.trim(), secVal.trim());
    setSecKey("");
    setSecVal("");
    loadAll();
  };

  const handleAddHook = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!hookName.trim()) return;
    await api.createWebhook(topic.id, {
      name: hookName.trim(),
      action_type: hookType,
      target_path: hookTarget.trim() || "/_webhook",
    });
    setHookName("");
    loadAll();
  };

  return (
    <div className="h-full overflow-y-auto p-4 space-y-6">
      {/* Encrypted Secrets Vault */}
      <div className="space-y-3">
        <div>
          <h3 className="text-sm font-semibold text-slate-900 flex items-center gap-2">
            <KeyRound className="h-4 w-4 text-amber-600" /> Topic Secrets Vault (AES-GCM)
          </h3>
          <p className="text-xs text-slate-500 mt-0.5">
            Injected exclusively into this topic&apos;s Go App as <code className="font-mono">app.Secret(&quot;KEY&quot;)</code>. Never shared with other topics.
          </p>
        </div>
        <form onSubmit={handleAddSecret} className="flex flex-wrap gap-2">
          <Input
            placeholder="KEY (e.g. WEATHER_API_KEY)"
            value={secKey}
            onChange={(e) => setSecKey(e.target.value)}
            className="flex-1 min-w-[150px] font-mono text-xs"
          />
          <Input
            type="password"
            placeholder="Secret value"
            value={secVal}
            onChange={(e) => setSecVal(e.target.value)}
            className="flex-1 min-w-[150px]"
          />
          <Button type="submit" size="sm">
            <Plus className="h-3.5 w-3.5" /> Save
          </Button>
        </form>
        <div className="space-y-1.5">
          {secrets.map((s) => (
            <div
              key={s.id}
              className="flex items-center justify-between rounded-lg border border-slate-200 px-3 py-2 text-xs"
            >
              <div>
                <code className="font-mono font-semibold text-slate-800">SECRET_{s.key}</code>
                <span className="ml-2 text-slate-400 font-mono">{s.value}</span>
              </div>
              <Button
                variant="ghost"
                size="icon"
                onClick={async () => {
                  await api.deleteSecret(topic.id, s.key);
                  loadAll();
                }}
              >
                <Trash2 className="h-3.5 w-3.5 text-red-500" />
              </Button>
            </div>
          ))}
        </div>
      </div>

      {/* Inbound Webhooks */}
      <div className="space-y-3 border-t border-slate-200 pt-5">
        <div>
          <h3 className="text-sm font-semibold text-slate-900 flex items-center gap-2">
            <Webhook className="h-4 w-4 text-emerald-600" /> Inbound Webhooks
          </h3>
          <p className="text-xs text-slate-500 mt-0.5">
            Trigger this topic from iOS Shortcuts, GitHub, Home Assistant, or Zapier via HTTP POST.
          </p>
        </div>

        <form onSubmit={handleAddHook} className="grid grid-cols-1 sm:grid-cols-3 gap-2">
          <Input
            placeholder="Name (e.g. Apple Pay Shortcut)"
            value={hookName}
            onChange={(e) => setHookName(e.target.value)}
          />
          <select
            className="h-9 rounded-lg border border-slate-200 bg-white px-3 text-xs"
            value={hookType}
            onChange={(e) => setHookType(e.target.value as "app_webhook" | "agent_prompt")}
          >
            <option value="app_webhook">Forward to App Route</option>
            <option value="agent_prompt">Run AI Agent Prompt</option>
          </select>
          <div className="flex gap-1.5">
            <Input
              placeholder={hookType === "app_webhook" ? "/_webhook" : "Instruction prompt"}
              value={hookTarget}
              onChange={(e) => setHookTarget(e.target.value)}
              className="text-xs"
            />
            <Button type="submit" size="sm">
              <Plus className="h-3.5 w-3.5" />
            </Button>
          </div>
        </form>

        <div className="space-y-2">
          {hooks.map((h) => {
            const url = `${window.location.origin}/hooks/${topic.slug}/${h.token}`;
            return (
              <div
                key={h.id}
                className="rounded-xl border border-slate-200 p-3 text-xs space-y-1.5"
              >
                <div className="flex items-center justify-between">
                  <div className="flex items-center gap-2">
                    <span className="font-semibold text-slate-900">{h.name}</span>
                    <Badge>{h.action_type}</Badge>
                    <Badge variant="success">{h.trigger_count} calls</Badge>
                  </div>
                  <div className="flex items-center gap-1">
                    <Button
                      variant="outline"
                      size="sm"
                      onClick={() => {
                        navigator.clipboard.writeText(url);
                        setCopiedId(h.id);
                        setTimeout(() => setCopiedId(null), 1600);
                      }}
                    >
                      {copiedId === h.id ? (
                        <Check className="h-3 w-3 text-emerald-600" />
                      ) : (
                        <Copy className="h-3 w-3" />
                      )}
                      Copy URL
                    </Button>
                    <Button
                      variant="ghost"
                      size="icon"
                      onClick={async () => {
                        await api.deleteWebhook(topic.id, h.id);
                        loadAll();
                      }}
                    >
                      <Trash2 className="h-3.5 w-3.5 text-red-500" />
                    </Button>
                  </div>
                </div>
                <code className="block truncate rounded bg-slate-50 px-2 py-1 text-[11px] font-mono text-slate-600">
                  POST {url}
                </code>
              </div>
            );
          })}
        </div>
      </div>
    </div>
  );
}
