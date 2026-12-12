import { Suspense, lazy, useCallback, useEffect, useRef, useState } from "react";
import {
  api,
  streamAGUIChat,
  type AppProposal,
  type ApprovalRequest,
  type DriftSuggestion,
  type Skill,
  type Topic,
  type TopicDetail,
} from "@/lib/api";
import { Button, Input, Modal } from "@/components/ui/primitives";
import { TopicHome } from "@/components/TopicHome";
import { WorkspaceView, type LiveTrace, type SubAgentRun } from "@/components/WorkspaceView";

const FleetDashboard = lazy(() =>
  import("@/components/FleetDashboard").then((m) => ({ default: m.FleetDashboard }))
);
const SettingsModal = lazy(() =>
  import("@/components/SettingsModal").then((m) => ({ default: m.SettingsModal }))
);
import {
  Activity,
  AppWindow,
  Archive,
  Code2,
  GitMerge,
  Home,
  Lock,
  Pencil,
  Pin,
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
  const [showArchived, setShowArchived] = useState(false);
  const [activePage, setActivePage] = useState<"home" | "fleet" | "topic">("home");
  const [selectedTopicId, setSelectedTopicId] = useState<string | null>(null);
  const [detail, setDetail] = useState<TopicDetail | null>(null);

  const [sending, setSending] = useState(false);
  const [streamingText, setStreamingText] = useState("");
  const [streamingReasoning, setStreamingReasoning] = useState("");
  const [statusText, setStatusText] = useState("");
  const [buildStage, setBuildStage] = useState("");
  const [proposal, setProposal] = useState<AppProposal | null>(null);
  const [approval, setApproval] = useState<ApprovalRequest | null>(null);
  const [drift, setDrift] = useState<DriftSuggestion | null>(null);
  const [traces, setTraces] = useState<LiveTrace[]>([]);
  const [subagents, setSubagents] = useState<SubAgentRun[]>([]);
  const [skills, setSkills] = useState<Skill[]>([]);
  const [appReloadKey, setAppReloadKey] = useState(0);
  const abortRef = useRef<AbortController | null>(null);

  const [settingsOpen, setSettingsOpen] = useState(false);
  const [developerMode, setDeveloperMode] = useState(false);
  const [errorBanner, setErrorBanner] = useState("");

  // Merge topic modal state
  const [mergeSource, setMergeSource] = useState<Topic | null>(null);
  const [mergeTargetId, setMergeTargetId] = useState("");

  const loadTopics = useCallback(async () => {
    try {
      const res = await api.listTopics(showArchived);
      setTopics(res.topics);
    } catch {
      // handled by auth gate if 401
    }
  }, [showArchived]);

  const loadDetail = useCallback(async (id: string) => {
    try {
      const d = await api.getTopic(id);
      setDetail(d);
    } catch (e) {
      setErrorBanner((e as Error).message);
    }
  }, []);

  const loadSkills = useCallback(async () => {
    try {
      const res = await api.listSkills(true);
      setSkills(res.skills || []);
    } catch {
      // ignore if unauthenticated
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
          loadSkills();
          api
            .getSettings()
            .then((s) => setDeveloperMode(s.settings.developer_mode))
            .catch(() => {});
        }
      })
      .catch(() => setAuthChecked(true));
  }, [loadTopics, loadSkills]);

  useEffect(() => {
    if (authenticated && authChecked) {
      loadTopics();
    }
  }, [showArchived, authenticated, authChecked, loadTopics]);

  useEffect(() => {
    if (selectedTopicId) {
      setProposal(null);
      setApproval(null);
      setDrift(null);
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

  const handleStopGenerating = useCallback(() => {
    abortRef.current?.abort();
    abortRef.current = null;
  }, []);

  const runChat = useCallback(
    async (
      message: string,
      topicId?: string,
      fileIds?: string[],
      opts?: { regenerate?: boolean; editMessageId?: string }
    ) => {
      abortRef.current?.abort();
      const controller = new AbortController();
      abortRef.current = controller;

      setSending(true);
      setErrorBanner("");
      setStreamingText("");
      setStreamingReasoning("");
      setStatusText(opts?.regenerate ? "Regenerating reply..." : "Starting...");
      setBuildStage("");
      setProposal(null);
      setApproval(null);
      setDrift(null);
      setTraces([]);
      setSubagents([]);

      let activeTopicId = topicId;

      try {
        await streamAGUIChat(
          {
            topic_id: topicId,
            message,
            file_ids: fileIds,
            regenerate: opts?.regenerate,
            edit_message_id: opts?.editMessageId,
          },
          (ev) => {
            switch (ev.type) {
              case "topic_routed": {
                const t = ev.payload.topic as Topic;
                activeTopicId = t.id;
                setSelectedTopicId(t.id);
                setActivePage("topic");
                loadTopics();
                loadDetail(t.id);
                break;
              }
              case "topic_drift":
                setDrift(ev.payload as unknown as DriftSuggestion);
                break;
              case "status":
                setStatusText(String(ev.payload.text || ""));
                break;
              case "reasoning_delta":
                setStreamingReasoning((prev) => prev + String(ev.payload.delta || ""));
                break;
              case "text_delta":
                setStreamingText((prev) => prev + String(ev.payload.delta || ""));
                break;
              case "subagent_start":
                setSubagents((prev) => [
                  ...prev,
                  {
                    id: String(ev.payload.id),
                    role: String(ev.payload.role || "Sub-Agent"),
                    prompt: String(ev.payload.prompt || ""),
                    status: "running",
                  },
                ]);
                break;
              case "subagent_end":
                setSubagents((prev) =>
                  prev.map((sa) =>
                    sa.id === String(ev.payload.id)
                      ? {
                          ...sa,
                          status: ev.payload.status === "error" ? "error" : "done",
                          preview: String(ev.payload.preview || ""),
                          error: String(ev.payload.error || ""),
                          steps: Number(ev.payload.steps || 0),
                          duration_ms: Number(ev.payload.duration_ms || 0),
                        }
                      : sa
                  )
                );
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
              case "approval_required":
                setApproval(ev.payload as unknown as ApprovalRequest);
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
          },
          controller.signal
        );
      } catch (e) {
        if ((e as Error).name !== "AbortError") {
          setErrorBanner((e as Error).message);
        } else if (activeTopicId) {
          loadDetail(activeTopicId);
        }
      } finally {
        abortRef.current = null;
        setSending(false);
        setStreamingText("");
        setStreamingReasoning("");
        setStatusText("");
        setBuildStage("");
        setApproval(null);
      }
    },
    [loadDetail, loadTopics]
  );

  const handleResolveApproval = async (approvalId: string, approved: boolean) => {
    setApproval(null);
    try {
      await api.approveTool(approvalId, approved);
    } catch (e) {
      setErrorBanner((e as Error).message);
    }
  };

  const handleAcceptDrift = async (d: DriftSuggestion) => {
    if (!detail) return;
    try {
      const res = await api.splitTopic(detail.topic.id, {
        from_message_id: d.message_id,
        title: d.suggested_title,
        slug: d.suggested_slug,
        icon: d.suggested_icon,
        summary: d.summary,
      });
      setDrift(null);
      setSelectedTopicId(res.topic.id);
      loadTopics();
    } catch (e) {
      setErrorBanner((e as Error).message);
    }
  };

  const handleRenameTopic = async (t: Topic, e: React.MouseEvent) => {
    e.stopPropagation();
    const nextTitle = prompt("Rename topic:", t.title);
    if (!nextTitle || nextTitle.trim() === "" || nextTitle === t.title) return;
    await api.updateTopic(t.id, { title: nextTitle.trim() });
    loadTopics();
    if (selectedTopicId === t.id) loadDetail(t.id);
  };

  const handleTogglePin = async (t: Topic, e: React.MouseEvent) => {
    e.stopPropagation();
    await api.updateTopic(t.id, { pinned: !t.pinned });
    loadTopics();
  };

  const handleToggleArchive = async (t: Topic, e: React.MouseEvent) => {
    e.stopPropagation();
    await api.updateTopic(t.id, { archived: !t.archived });
    if (!t.archived && selectedTopicId === t.id) {
      setSelectedTopicId(null);
      setDetail(null);
    }
    loadTopics();
  };

  const handleConfirmMerge = async () => {
    if (!mergeSource || !mergeTargetId) return;
    await api.mergeTopic(mergeTargetId, mergeSource.id);
    const nextId = mergeTargetId;
    setMergeSource(null);
    setMergeTargetId("");
    setSelectedTopicId(nextId);
    loadTopics();
    loadDetail(nextId);
  };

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

        <div className="p-2 space-y-0.5">
          <button
            onClick={() => {
              setSelectedTopicId(null);
              setActivePage("home");
            }}
            className={`flex w-full items-center gap-2.5 rounded-lg px-3 py-2 text-sm font-medium transition-colors cursor-pointer ${
              activePage === "home"
                ? "bg-slate-100 text-slate-900"
                : "text-slate-600 hover:bg-slate-50"
            }`}
          >
            <Home className="h-4 w-4" /> Home &amp; All Spaces
          </button>
          <button
            onClick={() => {
              setSelectedTopicId(null);
              setActivePage("fleet");
            }}
            className={`flex w-full items-center gap-2.5 rounded-lg px-3 py-2 text-sm font-medium transition-colors cursor-pointer ${
              activePage === "fleet"
                ? "bg-slate-100 text-slate-900"
                : "text-slate-600 hover:bg-slate-50"
            }`}
          >
            <Activity className="h-4 w-4" /> Fleet &amp; Cloud
          </button>
        </div>

        <div className="flex items-center justify-between px-4 pt-2 pb-1">
          <span className="text-[11px] font-semibold uppercase tracking-wider text-slate-400">
            Topic Spaces
          </span>
          <button
            onClick={() => setShowArchived((v) => !v)}
            className={`text-[11px] font-medium cursor-pointer ${
              showArchived ? "text-blue-600" : "text-slate-400 hover:text-slate-600"
            }`}
          >
            {showArchived ? "Hide Archived" : "Archived"}
          </button>
        </div>

        <div className="flex-1 overflow-y-auto px-2 space-y-0.5">
          {topics.map((t) => {
            const active = selectedTopicId === t.id;
            return (
              <div
                key={t.id}
                onClick={() => {
                  setSelectedTopicId(t.id);
                  setActivePage("topic");
                }}
                className={`group flex items-center justify-between rounded-lg px-2.5 py-2 text-sm cursor-pointer transition-colors ${
                  active
                    ? "bg-slate-900 text-white"
                    : "text-slate-700 hover:bg-slate-100"
                }`}
              >
                <div className="flex items-center gap-2 min-w-0">
                  <span className="shrink-0">{t.icon || "💬"}</span>
                  <span className={`truncate ${t.archived ? "opacity-50 line-through" : ""}`}>
                    {t.title}
                  </span>
                </div>
                <div className="flex items-center gap-0.5 shrink-0">
                  {t.pinned && (
                    <Pin
                      className={`h-3 w-3 mr-0.5 ${
                        active ? "text-amber-300" : "text-amber-500"
                      }`}
                    />
                  )}
                  {t.app_status === "ready" && (
                    <AppWindow
                      className={`h-3.5 w-3.5 group-hover:hidden ${
                        active ? "text-emerald-300" : "text-emerald-600"
                      }`}
                    />
                  )}
                  <div className="hidden group-hover:flex items-center gap-0.5">
                    <button
                      onClick={(e) => handleTogglePin(t, e)}
                      className="p-0.5 rounded hover:bg-slate-500/20 cursor-pointer"
                      title={t.pinned ? "Unpin" : "Pin"}
                    >
                      <Pin className="h-3 w-3" />
                    </button>
                    <button
                      onClick={(e) => handleRenameTopic(t, e)}
                      className="p-0.5 rounded hover:bg-slate-500/20 cursor-pointer"
                      title="Rename"
                    >
                      <Pencil className="h-3 w-3" />
                    </button>
                    {topics.length > 1 && (
                      <button
                        onClick={(e) => {
                          e.stopPropagation();
                          setMergeSource(t);
                          setMergeTargetId("");
                        }}
                        className="p-0.5 rounded hover:bg-slate-500/20 cursor-pointer"
                        title="Merge into another topic"
                      >
                        <GitMerge className="h-3 w-3" />
                      </button>
                    )}
                    <button
                      onClick={(e) => handleToggleArchive(t, e)}
                      className="p-0.5 rounded hover:bg-slate-500/20 cursor-pointer"
                      title={t.archived ? "Unarchive" : "Archive"}
                    >
                      <Archive className="h-3 w-3" />
                    </button>
                    <button
                      onClick={(e) => handleDeleteTopic(t.id, e)}
                      className="p-0.5 rounded hover:bg-red-500/20 cursor-pointer"
                      title="Delete topic"
                    >
                      <Trash2 className="h-3 w-3 text-red-400" />
                    </button>
                  </div>
                </div>
              </div>
            );
          })}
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

        {activePage === "fleet" ? (
          <Suspense
            fallback={
              <div className="flex flex-1 items-center justify-center text-xs text-slate-400">
                Loading Fleet Dashboard...
              </div>
            }
          >
            <FleetDashboard
              onSelectTopic={(id) => {
                setSelectedTopicId(id);
                setActivePage("topic");
              }}
            />
          </Suspense>
        ) : selectedTopicId && detail ? (
          <WorkspaceView
            detail={detail}
            allTopics={topics}
            skills={skills}
            streamingText={streamingText}
            streamingReasoning={streamingReasoning}
            statusText={statusText}
            buildStage={buildStage}
            proposal={proposal}
            approval={approval}
            drift={drift}
            traces={traces}
            subagents={subagents}
            sending={sending}
            developerMode={developerMode}
            appReloadKey={appReloadKey}
            onSendMessage={(msg, fileIds) => runChat(msg, detail.topic.id, fileIds)}
            onStopGenerating={handleStopGenerating}
            onRegenerate={() => runChat("", detail.topic.id, undefined, { regenerate: true })}
            onEditMessage={(msgId, newContent) =>
              runChat(newContent, detail.topic.id, undefined, { editMessageId: msgId })
            }
            onAcceptProposal={(p) =>
              runChat(
                `Please build the proposed web app "${p.title}" now. Specification: ${p.spec}`,
                detail.topic.id
              )
            }
            onResolveApproval={handleResolveApproval}
            onAcceptDrift={handleAcceptDrift}
            onDismissDrift={() => setDrift(null)}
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
            onSelectTopic={(id) => {
              setSelectedTopicId(id);
              setActivePage("topic");
            }}
          />
        )}
      </main>

      {/* Merge Topic Modal */}
      <Modal
        open={mergeSource !== null}
        onClose={() => setMergeSource(null)}
        title={`Merge "${mergeSource?.title || ""}"`}
        description="Move all messages, memories, and files from this topic into another Topic Space."
      >
        <div className="space-y-4">
          <select
            className="h-10 w-full rounded-lg border border-slate-200 bg-white px-3 text-sm"
            value={mergeTargetId}
            onChange={(e) => setMergeTargetId(e.target.value)}
          >
            <option value="">Select destination topic...</option>
            {topics
              .filter((t) => t.id !== mergeSource?.id && !t.archived)
              .map((t) => (
                <option key={t.id} value={t.id}>
                  {t.icon} {t.title}
                </option>
              ))}
          </select>
          <div className="flex justify-end gap-2">
            <Button variant="outline" onClick={() => setMergeSource(null)}>
              Cancel
            </Button>
            <Button disabled={!mergeTargetId} onClick={handleConfirmMerge}>
              <GitMerge className="h-4 w-4" /> Merge Topics
            </Button>
          </div>
        </div>
      </Modal>

      {settingsOpen && (
        <Suspense fallback={null}>
          <SettingsModal
            open={settingsOpen}
            onClose={() => {
              setSettingsOpen(false);
              loadSkills();
            }}
            onSaved={(s) => setDeveloperMode(s.developer_mode)}
          />
        </Suspense>
      )}
    </div>
  );
}

export default App;
