import { useCallback, useEffect, useState } from "react";
import {
  api,
  streamAGUIChat,
  type AppProposal,
  type Topic,
  type TopicDetail,
} from "@/lib/api";
import { Button, Input } from "@/components/ui/primitives";
import { TopicHome } from "@/components/TopicHome";
import { WorkspaceView, type LiveTrace } from "@/components/WorkspaceView";
import { SettingsModal } from "@/components/SettingsModal";
import {
  AppWindow,
  Code2,
  Home,
  Lock,
  Plus,
  Settings,
  Trash2,
} from "lucide-react";

export function App() {
  const [authChecked, setAuthChecked] = useState(false);
  const [authenticated, setAuthenticated] = useState(true);
  const [passwordInput, setPasswordInput] = useState("");
  const [authError, setAuthError] = useState("");

  const [topics, setTopics] = useState<Topic[]>([]);
  const [selectedTopicId, setSelectedTopicId] = useState<string | null>(null);
  const [detail, setDetail] = useState<TopicDetail | null>(null);

  const [sending, setSending] = useState(false);
  const [streamingText, setStreamingText] = useState("");
  const [statusText, setStatusText] = useState("");
  const [buildStage, setBuildStage] = useState("");
  const [proposal, setProposal] = useState<AppProposal | null>(null);
  const [traces, setTraces] = useState<LiveTrace[]>([]);
  const [appReloadKey, setAppReloadKey] = useState(0);

  const [settingsOpen, setSettingsOpen] = useState(false);
  const [developerMode, setDeveloperMode] = useState(false);
  const [errorBanner, setErrorBanner] = useState("");

  const loadTopics = useCallback(async () => {
    try {
      const res = await api.listTopics();
      setTopics(res.topics);
    } catch {
      // handled by auth gate if 401
    }
  }, []);

  const loadDetail = useCallback(async (id: string) => {
    try {
      const d = await api.getTopic(id);
      setDetail(d);
    } catch (e) {
      setErrorBanner((e as Error).message);
    }
  }, []);

  useEffect(() => {
    api
      .authStatus()
      .then((res) => {
        setAuthenticated(res.authenticated);
        setAuthChecked(true);
        if (res.authenticated) {
          loadTopics();
          api
            .getSettings()
            .then((s) => setDeveloperMode(s.settings.developer_mode))
            .catch(() => {});
        }
      })
      .catch(() => setAuthChecked(true));
  }, [loadTopics]);

  useEffect(() => {
    if (selectedTopicId) {
      setProposal(null);
      setTraces([]);
      loadDetail(selectedTopicId);
    } else {
      setDetail(null);
    }
  }, [selectedTopicId, loadDetail]);

  const handleLogin = async (e: React.FormEvent) => {
    e.preventDefault();
    setAuthError("");
    try {
      await api.login(passwordInput);
      setAuthenticated(true);
      setPasswordInput("");
      loadTopics();
    } catch (err) {
      setAuthError((err as Error).message);
    }
  };

  const runChat = useCallback(
    async (message: string, topicId?: string) => {
      setSending(true);
      setErrorBanner("");
      setStreamingText("");
      setStatusText("Starting...");
      setBuildStage("");
      setProposal(null);
      setTraces([]);

      let activeTopicId = topicId;

      try {
        await streamAGUIChat({ topic_id: topicId, message }, (ev) => {
          switch (ev.type) {
            case "topic_routed": {
              const t = ev.payload.topic as Topic;
              activeTopicId = t.id;
              setSelectedTopicId(t.id);
              loadTopics();
              loadDetail(t.id);
              break;
            }
            case "status":
              setStatusText(String(ev.payload.text || ""));
              break;
            case "text_delta":
              setStreamingText((prev) => prev + String(ev.payload.delta || ""));
              break;
            case "tool_start":
              setTraces((prev) => [
                ...prev,
                {
                  id: String(ev.payload.id),
                  name: String(ev.payload.name),
                  status: "running",
                },
              ]);
              break;
            case "tool_end":
              setTraces((prev) =>
                prev.map((tr) =>
                  tr.id === String(ev.payload.id)
                    ? { ...tr, status: ev.payload.ok ? "done" : "error" }
                    : tr
                )
              );
              break;
            case "app_proposal":
              setProposal(ev.payload as unknown as AppProposal);
              break;
            case "app_build_progress":
              setBuildStage(String(ev.payload.detail || "Building web app..."));
              break;
            case "app_ready":
              setBuildStage("");
              setAppReloadKey((k) => k + 1);
              if (activeTopicId) loadDetail(activeTopicId);
              loadTopics();
              break;
            case "error":
              setErrorBanner(String(ev.payload.message || "Unexpected error"));
              break;
            case "done":
              if (activeTopicId) loadDetail(activeTopicId);
              loadTopics();
              break;
          }
        });
      } catch (e) {
        setErrorBanner((e as Error).message);
      } finally {
        setSending(false);
        setStreamingText("");
        setStatusText("");
        setBuildStage("");
      }
    },
    [loadDetail, loadTopics]
  );

  const handleDeleteTopic = async (id: string, e: React.MouseEvent) => {
    e.stopPropagation();
    if (!confirm("Delete this topic space and its isolated PostgreSQL database?")) return;
    await api.deleteTopic(id);
    if (selectedTopicId === id) {
      setSelectedTopicId(null);
      setDetail(null);
    }
    loadTopics();
  };

  if (!authChecked) {
    return <div className="h-screen bg-slate-50" />;
  }

  if (!authenticated) {
    return (
      <div className="flex h-screen items-center justify-center bg-slate-50 p-4">
        <form
          onSubmit={handleLogin}
          className="w-full max-w-sm rounded-2xl border border-slate-200 bg-white p-6 shadow-sm space-y-4"
        >
          <div className="flex items-center gap-2 text-slate-900 font-bold text-lg">
            <Lock className="h-5 w-5" /> kurokoAI
          </div>
          <p className="text-sm text-slate-500">
            Enter your personal workspace password to continue.
          </p>
          <Input
            type="password"
            placeholder="Password"
            value={passwordInput}
            onChange={(e) => setPasswordInput(e.target.value)}
            autoFocus
          />
          {authError && <p className="text-xs text-red-600">{authError}</p>}
          <Button type="submit" className="w-full">
            Sign In
          </Button>
        </form>
      </div>
    );
  }

  return (
    <div className="flex h-screen w-screen overflow-hidden bg-slate-50 text-slate-900">
      {/* Sidebar */}
      <aside className="flex w-64 shrink-0 flex-col border-r border-slate-200 bg-white">
        <div className="flex items-center justify-between px-4 py-3.5 border-b border-slate-100">
          <button
            onClick={() => setSelectedTopicId(null)}
            className="flex items-center gap-2 font-bold text-slate-900 tracking-tight cursor-pointer"
          >
            <span className="flex h-7 w-7 items-center justify-center rounded-lg bg-slate-900 text-white text-xs font-bold">
              黒
            </span>
            <span>kurokoAI</span>
          </button>
          <Button
            variant="ghost"
            size="icon"
            onClick={() => setSelectedTopicId(null)}
            title="New Omni-Chat"
          >
            <Plus className="h-4 w-4" />
          </Button>
        </div>

        <div className="p-2">
          <button
            onClick={() => setSelectedTopicId(null)}
            className={`flex w-full items-center gap-2.5 rounded-lg px-3 py-2 text-sm font-medium transition-colors cursor-pointer ${
              selectedTopicId === null
                ? "bg-slate-100 text-slate-900"
                : "text-slate-600 hover:bg-slate-50"
            }`}
          >
            <Home className="h-4 w-4" /> Home & All Spaces
          </button>
        </div>

        <div className="px-4 pt-2 pb-1 text-[11px] font-semibold uppercase tracking-wider text-slate-400">
          Topic Spaces
        </div>

        <div className="flex-1 overflow-y-auto px-2 space-y-0.5">
          {topics.map((t) => (
            <div
              key={t.id}
              onClick={() => setSelectedTopicId(t.id)}
              className={`group flex items-center justify-between rounded-lg px-2.5 py-2 text-sm cursor-pointer transition-colors ${
                selectedTopicId === t.id
                  ? "bg-slate-900 text-white"
                  : "text-slate-700 hover:bg-slate-100"
              }`}
            >
              <div className="flex items-center gap-2 min-w-0">
                <span className="shrink-0">{t.icon || "💬"}</span>
                <span className="truncate">{t.title}</span>
              </div>
              <div className="flex items-center gap-1 shrink-0">
                {t.app_status === "ready" && (
                  <AppWindow
                    className={`h-3.5 w-3.5 ${
                      selectedTopicId === t.id ? "text-emerald-300" : "text-emerald-600"
                    }`}
                  />
                )}
                <button
                  onClick={(e) => handleDeleteTopic(t.id, e)}
                  className="opacity-0 group-hover:opacity-100 p-0.5 rounded hover:bg-red-500/20 cursor-pointer"
                  title="Delete topic"
                >
                  <Trash2 className="h-3.5 w-3.5 text-red-400" />
                </button>
              </div>
            </div>
          ))}
        </div>

        {/* Footer Controls */}
        <div className="border-t border-slate-200 p-2.5 space-y-1">
          <button
            onClick={() => setDeveloperMode((v) => !v)}
            className={`flex w-full items-center justify-between rounded-lg px-3 py-2 text-xs font-medium cursor-pointer transition-colors ${
              developerMode
                ? "bg-blue-50 text-blue-700"
                : "text-slate-600 hover:bg-slate-100"
            }`}
          >
            <span className="flex items-center gap-2">
              <Code2 className="h-3.5 w-3.5" /> Developer Mode
            </span>
            <span>{developerMode ? "ON" : "OFF"}</span>
          </button>
          <button
            onClick={() => setSettingsOpen(true)}
            className="flex w-full items-center gap-2 rounded-lg px-3 py-2 text-xs font-medium text-slate-600 hover:bg-slate-100 cursor-pointer"
          >
            <Settings className="h-3.5 w-3.5" /> Settings & AI Providers
          </button>
        </div>
      </aside>

      {/* Main Content Area */}
      <main className="flex flex-1 flex-col overflow-hidden">
        {errorBanner && (
          <div className="flex items-center justify-between bg-red-50 border-b border-red-200 px-5 py-2 text-xs text-red-700">
            <span>{errorBanner}</span>
            <button
              onClick={() => setErrorBanner("")}
              className="font-semibold underline cursor-pointer"
            >
              Dismiss
            </button>
          </div>
        )}

        {selectedTopicId && detail ? (
          <WorkspaceView
            detail={detail}
            streamingText={streamingText}
            statusText={statusText}
            buildStage={buildStage}
            proposal={proposal}
            traces={traces}
            sending={sending}
            developerMode={developerMode}
            appReloadKey={appReloadKey}
            onSendMessage={(msg) => runChat(msg, detail.topic.id)}
            onAcceptProposal={(p) =>
              runChat(
                `Please build the proposed web app "${p.title}" now. Specification: ${p.spec}`,
                detail.topic.id
              )
            }
            onRefreshDetail={() => {
              loadDetail(detail.topic.id);
              loadTopics();
            }}
          />
        ) : (
          <TopicHome
            topics={topics}
            sending={sending}
            onSendOmni={(msg) => runChat(msg)}
            onSelectTopic={(id) => setSelectedTopicId(id)}
          />
        )}
      </main>

      <SettingsModal
        open={settingsOpen}
        onClose={() => setSettingsOpen(false)}
        onSaved={(s) => setDeveloperMode(s.developer_mode)}
      />
    </div>
  );
}

export default App;
