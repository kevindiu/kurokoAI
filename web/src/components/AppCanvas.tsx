import { Suspense, lazy, useEffect, useState } from "react";
import { api, type AppVersion, type TableSchema, type Topic } from "@/lib/api";
import { Badge, Button } from "@/components/ui/primitives";

const TopicJobsPanel = lazy(() =>
  import("@/components/TopicJobsPanel").then((m) => ({ default: m.TopicJobsPanel }))
);
const GitPanel = lazy(() =>
  import("@/components/TopicOpsPanel").then((m) => ({ default: m.GitPanel }))
);
const RuntimeLogsPanel = lazy(() =>
  import("@/components/TopicOpsPanel").then((m) => ({ default: m.RuntimeLogsPanel }))
);
const SQLPlaygroundPanel = lazy(() =>
  import("@/components/TopicOpsPanel").then((m) => ({ default: m.SQLPlaygroundPanel }))
);
const SecretsWebhooksPanel = lazy(() =>
  import("@/components/TopicOpsPanel").then((m) => ({ default: m.SecretsWebhooksPanel }))
);
const BlobsPanel = lazy(() =>
  import("@/components/TopicPaaSPanels").then((m) => ({ default: m.BlobsPanel }))
);
const CodeIDEPanel = lazy(() =>
  import("@/components/TopicPaaSPanels").then((m) => ({ default: m.CodeIDEPanel }))
);
const EventBusPanel = lazy(() =>
  import("@/components/TopicPaaSPanels").then((m) => ({ default: m.EventBusPanel }))
);
const MemoryPanel = lazy(() =>
  import("@/components/MemoryPanel").then((m) => ({ default: m.MemoryPanel }))
);
import {
  Brain,
  Check,
  Clock,
  Code2,
  Copy,
  Database,
  ExternalLink,
  FlaskConical,
  FolderArchive,
  GitBranch,
  Globe,
  History,
  KeyRound,
  Lock,
  Radio,
  RefreshCw,
  Rocket,
  RotateCcw,
  Terminal,
  Trash2,
} from "lucide-react";

type PanelTab =
  | "app"
  | "preview"
  | "jobs"
  | "memory"
  | "history"
  | "db"
  | "blobs"
  | "events"
  | "git"
  | "logs"
  | "secrets"
  | "code";

export function AppCanvas({
  topic,
  allTopics,
  versions,
  tables,
  hasPreview,
  developerMode,
  reloadKey,
  onTopicUpdated,
  onFixError,
}: {
  topic: Topic;
  allTopics: Topic[];
  versions: AppVersion[];
  tables: TableSchema[] | null;
  hasPreview: boolean;
  developerMode: boolean;
  reloadKey: number;
  onTopicUpdated: () => void;
  onFixError: (errText: string, stack: string) => void;
}) {
  const hasApp = topic.app_status === "ready";
  const [view, setView] = useState<PanelTab>(hasApp ? "app" : "jobs");
  const [localReload, setLocalReload] = useState(0);
  const [copied, setCopied] = useState(false);
  const [rollingBack, setRollingBack] = useState<number | null>(null);
  const [previewBusy, setPreviewBusy] = useState(false);

  useEffect(() => {
    setView(topic.app_status === "ready" ? "app" : "jobs");
  }, [topic.id, topic.app_status]);

  const appPath = `/apps/${topic.slug}/`;
  const previewPath = `/apps/${topic.slug}~preview/`;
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

  const handlePromotePreview = async () => {
    setPreviewBusy(true);
    try {
      await api.promotePreview(topic.id);
      setLocalReload((n) => n + 1);
      onTopicUpdated();
      setView("app");
    } finally {
      setPreviewBusy(false);
    }
  };

  const handleDiscardPreview = async () => {
    setPreviewBusy(true);
    try {
      await api.discardPreview(topic.id);
      onTopicUpdated();
      if (view === "preview") setView(hasApp ? "app" : "jobs");
    } finally {
      setPreviewBusy(false);
    }
  };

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
      !confirm(
        `Restore v${ver} AND overwrite this topic's PostgreSQL data with its v${ver} backup?`
      )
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

  const tabBtn = (id: PanelTab, label: string, icon?: React.ReactNode) => (
    <button
      key={id}
      onClick={() => setView(id)}
      className={`inline-flex items-center gap-1 px-2.5 py-1 rounded-md font-medium whitespace-nowrap cursor-pointer ${
        view === id ? "bg-slate-900 text-white" : "text-slate-600 hover:bg-slate-100"
      }`}
    >
      {icon}
      {label}
    </button>
  );

  return (
    <div className="flex h-full flex-col bg-white border-l border-slate-200">
      {/* Toolbar */}
      <div className="flex flex-wrap items-center justify-between gap-2 border-b border-slate-200 px-4 py-2.5 bg-slate-50/70">
        <div className="flex items-center gap-2 min-w-0">
          {hasApp ? (
            <>
              <Badge variant="success">Live v{topic.app_version}</Badge>
              <code className="text-xs text-slate-600 truncate font-mono bg-white border border-slate-200 rounded px-2 py-0.5">
                {appPath}
              </code>
            </>
          ) : (
            <Badge>Topic Workspace Tools</Badge>
          )}
        </div>

        {hasApp && (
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
        )}
      </div>

      {/* Staging Preview Ready Banner */}
      {hasPreview && (
        <div className="flex flex-wrap items-center justify-between gap-2 bg-indigo-50 border-b border-indigo-200 px-4 py-2 text-xs text-indigo-950">
          <div className="flex items-center gap-2">
            <FlaskConical className="h-3.5 w-3.5 text-indigo-600" />
            <span>
              Staging Preview live at <code className="font-mono font-semibold">{previewPath}</code>
            </span>
          </div>
          <div className="flex items-center gap-1.5">
            <Button variant="outline" size="sm" onClick={() => setView("preview")}>
              View Preview
            </Button>
            <Button size="sm" disabled={previewBusy} onClick={handlePromotePreview}>
              <Rocket className="h-3.5 w-3.5" /> Promote to Production
            </Button>
            <Button
              variant="ghost"
              size="icon"
              disabled={previewBusy}
              onClick={handleDiscardPreview}
              title="Discard preview"
            >
              <Trash2 className="h-3.5 w-3.5 text-red-500" />
            </Button>
          </div>
        </div>
      )}

      {/* Sub-tabs */}
      <div className="flex items-center gap-1 overflow-x-auto border-b border-slate-200 px-3 py-1.5 bg-white text-xs">
        {hasApp && tabBtn("app", "App")}
        {hasPreview && tabBtn("preview", "Preview", <FlaskConical className="h-3 w-3" />)}
        {tabBtn("jobs", "Schedules", <Clock className="h-3 w-3" />)}
        {tabBtn("memory", "Memory", <Brain className="h-3 w-3" />)}
        {hasApp && tabBtn("db", `Data (${tables?.length || 0})`, <Database className="h-3 w-3" />)}
        {hasApp && tabBtn("blobs", "Blobs", <FolderArchive className="h-3 w-3" />)}
        {tabBtn("events", "Event Bus", <Radio className="h-3 w-3" />)}
        {hasApp && tabBtn("history", `Versions (${versions.length})`, <History className="h-3 w-3" />)}
        {developerMode && (
          <>
            {hasApp && tabBtn("git", "Git Diff", <GitBranch className="h-3 w-3" />)}
            {hasApp && tabBtn("logs", "Logs", <Terminal className="h-3 w-3" />)}
            {tabBtn("secrets", "Secrets & Hooks", <KeyRound className="h-3 w-3" />)}
            {hasApp && tabBtn("code", "Code IDE", <Code2 className="h-3 w-3" />)}
          </>
        )}
      </div>

      {/* Body */}
      <div className="flex-1 overflow-hidden">
        {view === "app" && hasApp && (
          <iframe
            key={`${topic.slug}-${topic.app_version}-${reloadKey}-${localReload}`}
            src={appPath}
            title={topic.title}
            className="h-full w-full border-0 bg-slate-50"
          />
        )}

        {view === "preview" && hasPreview && (
          <iframe
            key={`${topic.slug}-preview-${reloadKey}-${localReload}`}
            src={previewPath}
            title={`${topic.title} (Preview)`}
            className="h-full w-full border-0 bg-slate-50"
          />
        )}

        <Suspense
          fallback={
            <div className="flex h-full items-center justify-center text-xs text-slate-400">
              Loading panel...
            </div>
          }
        >
          {view === "jobs" && <TopicJobsPanel topic={topic} />}

          {view === "memory" && <MemoryPanel topic={topic} />}

          {view === "history" && (
            <div className="h-full overflow-y-auto p-4 space-y-2.5">
              {versions.map((v) => (
                <div
                  key={v.id}
                  className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-slate-200 p-3.5"
                >
                  <div>
                    <div className="flex items-center gap-2">
                      <span className="font-semibold text-sm text-slate-900">
                        Version v{v.version}
                      </span>
                      {v.version === topic.app_version && <Badge variant="success">Active</Badge>}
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
            <SQLPlaygroundPanel topic={topic} tables={tables} developerMode={developerMode} />
          )}

          {view === "blobs" && <BlobsPanel topic={topic} />}

          {view === "events" && <EventBusPanel topic={topic} allTopics={allTopics} />}

          {view === "git" && <GitPanel topic={topic} />}

          {view === "logs" && <RuntimeLogsPanel topic={topic} />}

          {view === "secrets" && <SecretsWebhooksPanel topic={topic} />}

          {view === "code" && (
            <CodeIDEPanel
              topic={topic}
              onDeployed={(isPreview) => {
                setLocalReload((n) => n + 1);
                onTopicUpdated();
                setView(isPreview ? "preview" : "app");
              }}
            />
          )}
        </Suspense>
      </div>
    </div>
  );
}
