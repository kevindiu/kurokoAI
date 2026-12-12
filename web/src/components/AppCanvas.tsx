import { useEffect, useState } from "react";
import { api, type AppVersion, type TableSchema, type Topic } from "@/lib/api";
import { Badge, Button } from "@/components/ui/primitives";
import {
  Check,
  Code2,
  Copy,
  Database,
  ExternalLink,
  Globe,
  History,
  Lock,
  RefreshCw,
  RotateCcw,
} from "lucide-react";

export function AppCanvas({
  topic,
  versions,
  tables,
  developerMode,
  reloadKey,
  onTopicUpdated,
  onFixError,
}: {
  topic: Topic;
  versions: AppVersion[];
  tables: TableSchema[] | null;
  developerMode: boolean;
  reloadKey: number;
  onTopicUpdated: () => void;
  onFixError: (errText: string, stack: string) => void;
}) {
  const [view, setView] = useState<"app" | "db" | "code" | "history">("app");
  const [localReload, setLocalReload] = useState(0);
  const [copied, setCopied] = useState(false);
  const [sourceCode, setSourceCode] = useState("");
  const [rollingBack, setRollingBack] = useState<number | null>(null);

  const appPath = `/apps/${topic.slug}/`;
  const shareURL =
    topic.app_visibility === "shared" && topic.share_token
      ? `${window.location.origin}${appPath}?share=${topic.share_token}`
      : `${window.location.origin}${appPath}`;

  // Listen for runtime panic self-healing button clicks inside the Topic App iframe
  useEffect(() => {
    const handler = (ev: MessageEvent) => {
      if (
        ev.data &&
        typeof ev.data === "object" &&
        ev.data.type === "kuroko:fix_error" &&
        ev.data.slug === topic.slug
      ) {
        onFixError(ev.data.error || "Runtime error", ev.data.stack || "");
      }
    };
    window.addEventListener("message", handler);
    return () => window.removeEventListener("message", handler);
  }, [topic.slug, onFixError]);

  useEffect(() => {
    if (view === "code" && topic.app_status === "ready") {
      api
        .getAppSource(topic.id)
        .then((r) => setSourceCode(r.source))
        .catch(() => setSourceCode("// Source unavailable"));
    }
  }, [view, topic.id, topic.app_version, topic.app_status]);

  const handleCopyURL = () => {
    navigator.clipboard.writeText(shareURL);
    setCopied(true);
    setTimeout(() => setCopied(false), 1800);
  };

  const toggleVisibility = async () => {
    const next = topic.app_visibility === "shared" ? "private" : "shared";
    await api.updateTopic(topic.id, { app_visibility: next });
    onTopicUpdated();
  };

  const handleRollback = async (ver: number, restoreDB = false) => {
    if (
      restoreDB &&
      !confirm(`Restore v${ver} AND overwrite this topic's PostgreSQL data with its v${ver} backup?`)
    ) {
      return;
    }
    setRollingBack(ver);
    try {
      await api.rollbackTopicApp(topic.id, ver, restoreDB);
      setLocalReload((n) => n + 1);
      onTopicUpdated();
      setView("app");
    } finally {
      setRollingBack(null);
    }
  };

  return (
    <div className="flex h-full flex-col bg-white border-l border-slate-200">
      {/* Toolbar */}
      <div className="flex flex-wrap items-center justify-between gap-2 border-b border-slate-200 px-4 py-2.5 bg-slate-50/70">
        <div className="flex items-center gap-2 min-w-0">
          <Badge variant="success">Live v{topic.app_version}</Badge>
          <code className="text-xs text-slate-600 truncate font-mono bg-white border border-slate-200 rounded px-2 py-0.5">
            {appPath}
          </code>
        </div>

        <div className="flex items-center gap-1.5">
          <Button
            variant="outline"
            size="sm"
            onClick={toggleVisibility}
            title="Toggle private or shareable link"
          >
            {topic.app_visibility === "shared" ? (
              <>
                <Globe className="h-3.5 w-3.5 text-emerald-600" /> Shared
              </>
            ) : (
              <>
                <Lock className="h-3.5 w-3.5 text-slate-500" /> Private
              </>
            )}
          </Button>
          <Button variant="outline" size="sm" onClick={handleCopyURL}>
            {copied ? (
              <Check className="h-3.5 w-3.5 text-emerald-600" />
            ) : (
              <Copy className="h-3.5 w-3.5" />
            )}
            {copied ? "Copied" : "Copy Link"}
          </Button>
          <a
            href={appPath}
            target="_blank"
            rel="noreferrer"
            className="inline-flex h-8 items-center gap-1 rounded-md border border-slate-200 bg-white px-2.5 text-xs font-medium text-slate-700 hover:bg-slate-50"
          >
            <ExternalLink className="h-3.5 w-3.5" /> Open
          </a>
          <Button
            variant="ghost"
            size="icon"
            onClick={() => setLocalReload((n) => n + 1)}
            title="Reload app"
          >
            <RefreshCw className="h-3.5 w-3.5" />
          </Button>
        </div>
      </div>

      {/* Sub-tabs (Version history always available; DB & Go code visible in Developer Mode) */}
      <div className="flex items-center gap-1 border-b border-slate-200 px-4 py-1.5 bg-white text-xs">
        <button
          onClick={() => setView("app")}
          className={`px-2.5 py-1 rounded-md font-medium cursor-pointer ${
            view === "app" ? "bg-slate-900 text-white" : "text-slate-600 hover:bg-slate-100"
          }`}
        >
          App Preview
        </button>
        <button
          onClick={() => setView("history")}
          className={`inline-flex items-center gap-1 px-2.5 py-1 rounded-md font-medium cursor-pointer ${
            view === "history"
              ? "bg-slate-900 text-white"
              : "text-slate-600 hover:bg-slate-100"
          }`}
        >
          <History className="h-3 w-3" /> Versions ({versions.length})
        </button>
        {developerMode && (
          <>
            <button
              onClick={() => setView("db")}
              className={`inline-flex items-center gap-1 px-2.5 py-1 rounded-md font-medium cursor-pointer ${
                view === "db"
                  ? "bg-slate-900 text-white"
                  : "text-slate-600 hover:bg-slate-100"
              }`}
            >
              <Database className="h-3 w-3" /> PostgreSQL ({tables?.length || 0})
            </button>
            <button
              onClick={() => setView("code")}
              className={`inline-flex items-center gap-1 px-2.5 py-1 rounded-md font-medium cursor-pointer ${
                view === "code"
                  ? "bg-slate-900 text-white"
                  : "text-slate-600 hover:bg-slate-100"
              }`}
            >
              <Code2 className="h-3 w-3" /> Go Source
            </button>
          </>
        )}
      </div>

      {/* Body */}
      <div className="flex-1 overflow-hidden">
        {view === "app" && (
          <iframe
            key={`${topic.slug}-${topic.app_version}-${reloadKey}-${localReload}`}
            src={appPath}
            title={topic.title}
            className="h-full w-full border-0 bg-slate-50"
          />
        )}

        {view === "history" && (
          <div className="h-full overflow-y-auto p-4 space-y-2.5">
            {versions.map((v) => (
              <div
                key={v.id}
                className="flex items-center justify-between rounded-xl border border-slate-200 p-3.5"
              >
                <div>
                  <div className="flex items-center gap-2">
                    <span className="font-semibold text-sm text-slate-900">
                      Version v{v.version}
                    </span>
                    {v.version === topic.app_version && (
                      <Badge variant="success">Active</Badge>
                    )}
                    {v.status === "failed" && <Badge variant="warn">Failed</Badge>}
                  </div>
                  <p className="text-xs text-slate-500 mt-1">{v.changelog}</p>
                </div>
                {v.status === "ready" && v.version !== topic.app_version && (
                  <div className="flex items-center gap-1.5">
                    <Button
                      variant="outline"
                      size="sm"
                      disabled={rollingBack === v.version}
                      onClick={() => handleRollback(v.version, false)}
                    >
                      <RotateCcw className="h-3.5 w-3.5" /> Code Only
                    </Button>
                    {v.has_db_backup && (
                      <Button
                        variant="secondary"
                        size="sm"
                        disabled={rollingBack === v.version}
                        onClick={() => handleRollback(v.version, true)}
                      >
                        <Database className="h-3.5 w-3.5" /> + DB Backup
                      </Button>
                    )}
                  </div>
                )}
              </div>
            ))}
          </div>
        )}

        {view === "db" && (
          <div className="h-full overflow-y-auto p-4 space-y-3">
            <div className="text-xs text-slate-500">
              Isolated Database: <code className="font-mono text-slate-800">{topic.app_db_name}</code>
            </div>
            {!tables || tables.length === 0 ? (
              <p className="text-sm text-slate-400">No tables created yet.</p>
            ) : (
              tables.map((t) => (
                <div
                  key={`${t.schema}.${t.table}`}
                  className="rounded-xl border border-slate-200 p-3.5"
                >
                  <div className="flex items-center justify-between mb-2">
                    <span className="font-mono text-sm font-semibold text-slate-900">
                      {t.schema}.{t.table}
                    </span>
                    <Badge>{t.row_count} rows</Badge>
                  </div>
                  <div className="space-y-1">
                    {t.columns.map((c) => (
                      <div
                        key={c.name}
                        className="flex items-center justify-between text-xs text-slate-600 font-mono"
                      >
                        <span>{c.name}</span>
                        <span className="text-slate-400">{c.data_type}</span>
                      </div>
                    ))}
                  </div>
                </div>
              ))
            )}
          </div>
        )}

        {view === "code" && (
          <pre className="h-full overflow-auto bg-slate-950 p-4 text-xs text-slate-100 font-mono">
            {sourceCode}
          </pre>
        )}
      </div>
    </div>
  );
}
