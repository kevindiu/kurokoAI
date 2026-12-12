import { useEffect, useRef, useState } from "react";
import ReactMarkdown from "react-markdown";
import remarkGfm from "remark-gfm";
import {
  api,
  type AppProposal,
  type ApprovalRequest,
  type DriftSuggestion,
  type Message,
  type Topic,
  type TopicDetail,
  type TopicFile,
} from "@/lib/api";
import { Badge, Button } from "@/components/ui/primitives";
import { AppCanvas } from "@/components/AppCanvas";
import {
  AppWindow,
  Check,
  GitBranch,
  Loader2,
  MessageSquare,
  Paperclip,
  Send,
  ShieldAlert,
  Sparkles,
  Wrench,
  X,
} from "lucide-react";

export interface LiveTrace {
  id: string;
  name: string;
  status: "running" | "done" | "error";
  detail?: string;
}

export function WorkspaceView({
  detail,
  allTopics,
  streamingText,
  statusText,
  buildStage,
  proposal,
  approval,
  drift,
  traces,
  sending,
  developerMode,
  appReloadKey,
  onSendMessage,
  onAcceptProposal,
  onResolveApproval,
  onAcceptDrift,
  onDismissDrift,
  onRefreshDetail,
}: {
  detail: TopicDetail;
  allTopics: Topic[];
  streamingText: string;
  statusText: string;
  buildStage: string;
  proposal: AppProposal | null;
  approval: ApprovalRequest | null;
  drift: DriftSuggestion | null;
  traces: LiveTrace[];
  sending: boolean;
  developerMode: boolean;
  appReloadKey: number;
  onSendMessage: (msg: string, fileIds?: string[]) => void;
  onAcceptProposal: (p: AppProposal) => void;
  onResolveApproval: (approvalId: string, approved: boolean) => void;
  onAcceptDrift: (d: DriftSuggestion) => void;
  onDismissDrift: () => void;
  onRefreshDetail: () => void;
}) {
  const [input, setInput] = useState("");
  const [showAppPane, setShowAppPane] = useState(detail.topic.app_status === "ready");
  const [mobileTab, setMobileTab] = useState<"chat" | "app">("chat");
  const [uploading, setUploading] = useState(false);
  const [pendingFiles, setPendingFiles] = useState<TopicFile[]>([]);
  const bottomRef = useRef<HTMLDivElement>(null);
  const fileInputRef = useRef<HTMLInputElement>(null);

  useEffect(() => {
    if (detail.topic.app_status === "ready") {
      setShowAppPane(true);
    }
  }, [detail.topic.app_status, detail.topic.app_version]);

  useEffect(() => {
    setPendingFiles([]);
    setMobileTab("chat");
  }, [detail.topic.id]);

  useEffect(() => {
    bottomRef.current?.scrollIntoView({ behavior: "smooth" });
  }, [detail.messages.length, streamingText, buildStage, proposal, approval, drift]);

  const handleSubmit = (e: React.FormEvent) => {
    e.preventDefault();
    if (!input.trim() || sending) return;
    const msg = input.trim();
    const fids = pendingFiles.map((f) => f.id);
    setInput("");
    setPendingFiles([]);
    onSendMessage(msg, fids.length > 0 ? fids : undefined);
  };

  const handleFileChange = async (e: React.ChangeEvent<HTMLInputElement>) => {
    const f = e.target.files?.[0];
    if (!f) return;
    setUploading(true);
    try {
      const res = await api.uploadFile(detail.topic.id, f);
      setPendingFiles((prev) => [...prev, res.file]);
      onRefreshDetail();
    } finally {
      setUploading(false);
      e.target.value = "";
    }
  };

  const hasApp = detail.topic.app_status === "ready";

  // Map tool_call_id -> tool output so persisted Developer Mode traces show both args and results
  const toolResultById = new Map<string, Message>();
  for (const m of detail.messages) {
    if (m.role === "tool" && m.tool_call_id) {
      toolResultById.set(m.tool_call_id, m);
    }
  }

  return (
    <div className="flex flex-1 flex-col lg:flex-row overflow-hidden">
      {/* Mobile / Narrow Screen Tab Switcher (Always available for App, Schedules, & Tools) */}
      <div className="flex lg:hidden border-b border-slate-200 bg-white px-3 py-1.5 gap-2">
        <button
          onClick={() => setMobileTab("chat")}
          className={`flex-1 inline-flex items-center justify-center gap-1.5 rounded-lg py-1.5 text-xs font-semibold cursor-pointer ${
            mobileTab === "chat"
              ? "bg-slate-900 text-white"
              : "text-slate-600 hover:bg-slate-100"
          }`}
        >
          <MessageSquare className="h-3.5 w-3.5" /> Chat
        </button>
        <button
          onClick={() => setMobileTab("app")}
          className={`flex-1 inline-flex items-center justify-center gap-1.5 rounded-lg py-1.5 text-xs font-semibold cursor-pointer ${
            mobileTab === "app"
              ? "bg-slate-900 text-white"
              : "text-slate-600 hover:bg-slate-100"
          }`}
        >
          <AppWindow className="h-3.5 w-3.5" /> {hasApp ? `App (/apps/${detail.topic.slug})` : "Schedules & Tools"}
        </button>
      </div>

      {/* Left Chat Pane */}
      <div
        className={`flex flex-col flex-1 lg:flex-none h-full overflow-hidden transition-all ${
          mobileTab === "app" ? "hidden lg:flex" : "flex"
        } ${showAppPane ? "lg:w-[44%] lg:min-w-[340px]" : "lg:w-full"}`}
      >
        {/* Topic Header */}
        <div className="flex items-center justify-between border-b border-slate-200 bg-white px-5 py-3">
          <div className="flex items-center gap-2.5 min-w-0">
            <span className="text-xl">{detail.topic.icon || "💬"}</span>
            <div className="min-w-0">
              <h2 className="font-semibold text-slate-900 truncate text-sm">
                {detail.topic.title}
              </h2>
              {detail.topic.summary && (
                <p className="text-xs text-slate-500 truncate">{detail.topic.summary}</p>
              )}
            </div>
          </div>

          <div className="hidden lg:flex items-center gap-2">
            <Button
              variant={showAppPane ? "default" : "outline"}
              size="sm"
              onClick={() => setShowAppPane((v) => !v)}
            >
              <AppWindow className="h-3.5 w-3.5" />
              {showAppPane ? "Hide Panel" : hasApp ? "Show App & Tools" : "Schedules & Tools"}
            </Button>
          </div>
        </div>

        {/* Uploaded Files Strip */}
        {detail.files && detail.files.length > 0 && (
          <div className="flex items-center gap-2 overflow-x-auto border-b border-slate-100 bg-slate-50/70 px-5 py-1.5">
            <span className="text-[11px] font-medium text-slate-400 uppercase shrink-0">
              Files:
            </span>
            {detail.files.map((f) => (
              <Badge key={f.id}>{f.filename}</Badge>
            ))}
          </div>
        )}

        {/* Messages Stream */}
        <div className="flex-1 overflow-y-auto px-5 py-5 space-y-4">
          {detail.messages.map((m) => {
            if (m.role === "tool" || m.role === "system") return null;

            const hasText = m.content.trim() !== "";
            const hasTools = m.role === "assistant" && m.tool_calls && m.tool_calls.length > 0;
            if (!hasText && !(developerMode && hasTools)) return null;

            return (
              <div key={m.id} className="space-y-2">
                {/* Persisted Developer Mode Tool Traces */}
                {developerMode && hasTools && (
                  <div className="space-y-1.5">
                    {m.tool_calls!.map((tc) => {
                      const res = toolResultById.get(tc.id);
                      const argsStr =
                        typeof tc.arguments === "string"
                          ? tc.arguments
                          : JSON.stringify(tc.arguments, null, 2);
                      return (
                        <details
                          key={tc.id}
                          className="rounded-xl border border-slate-200 bg-slate-50/80 px-3 py-2 text-xs text-slate-600"
                        >
                          <summary className="flex items-center gap-2 cursor-pointer font-mono font-medium text-slate-700">
                            <Wrench className="h-3 w-3 text-slate-500" />
                            <span>{tc.name}</span>
                            {res && <Badge variant="success">completed</Badge>}
                          </summary>
                          <div className="mt-2 space-y-2 border-t border-slate-200 pt-2">
                            <div>
                              <div className="text-[10px] uppercase font-semibold text-slate-400">
                                Arguments
                              </div>
                              <pre className="mt-0.5 overflow-x-auto rounded bg-slate-900 p-2 text-[11px] text-slate-100">
                                {argsStr}
                              </pre>
                            </div>
                            {res && (
                              <div>
                                <div className="text-[10px] uppercase font-semibold text-slate-400">
                                  Result
                                </div>
                                <pre className="mt-0.5 max-h-40 overflow-auto rounded bg-white border border-slate-200 p-2 text-[11px] text-slate-700">
                                  {res.content.slice(0, 1500)}
                                </pre>
                              </div>
                            )}
                          </div>
                        </details>
                      );
                    })}
                  </div>
                )}

                {hasText && (
                  <div
                    className={`flex ${m.role === "user" ? "justify-end" : "justify-start"}`}
                  >
                    <div
                      className={`max-w-[85%] rounded-2xl px-4 py-2.5 text-sm leading-relaxed ${
                        m.role === "user"
                          ? "bg-slate-900 text-white"
                          : "bg-white border border-slate-200 text-slate-800 shadow-2xs prose-chat"
                      }`}
                    >
                      {m.role === "user" ? (
                        <div className="whitespace-pre-wrap">{m.content}</div>
                      ) : (
                        <ReactMarkdown remarkPlugins={[remarkGfm]}>{m.content}</ReactMarkdown>
                      )}
                    </div>
                  </div>
                )}
              </div>
            );
          })}

          {/* Developer Mode Live Tool Traces */}
          {developerMode && traces.length > 0 && (
            <div className="space-y-1.5">
              {traces.map((tr) => (
                <div
                  key={tr.id}
                  className="inline-flex items-center gap-2 rounded-lg border border-slate-200 bg-slate-50 px-3 py-1.5 text-xs text-slate-600 mr-2"
                >
                  {tr.status === "running" ? (
                    <Loader2 className="h-3 w-3 animate-spin text-blue-600" />
                  ) : (
                    <Wrench className="h-3 w-3 text-emerald-600" />
                  )}
                  <span className="font-mono font-medium">{tr.name}</span>
                </div>
              ))}
            </div>
          )}

          {/* Topic Drift 1-Click Split Banner */}
          {drift && (
            <div className="rounded-xl border border-indigo-200 bg-indigo-50/80 px-4 py-3 text-xs text-indigo-950 flex flex-wrap items-center justify-between gap-2">
              <div className="flex items-center gap-2">
                <GitBranch className="h-4 w-4 text-indigo-600 shrink-0" />
                <span>
                  Sounds like a new topic: <strong>{drift.suggested_icon} {drift.suggested_title}</strong>
                </span>
              </div>
              <div className="flex items-center gap-1.5">
                <Button size="sm" onClick={() => onAcceptDrift(drift)}>
                  Move to New Topic
                </Button>
                <Button variant="ghost" size="sm" onClick={onDismissDrift}>
                  Stay Here
                </Button>
              </div>
            </div>
          )}

          {/* HITL Human-in-the-Loop External Tool Approval Card */}
          {approval && (
            <div className="rounded-2xl border border-amber-300 bg-amber-50 p-4 shadow-xs space-y-2.5">
              <div className="flex items-center gap-2 text-amber-900 font-semibold text-sm">
                <ShieldAlert className="h-4 w-4 text-amber-600" />
                Approval Required: <code className="font-mono text-xs">{approval.tool_name}</code>
              </div>
              <p className="text-xs text-amber-800">{approval.reason}</p>
              <pre className="max-h-32 overflow-auto rounded-lg bg-white/90 border border-amber-200 p-2 text-[11px] font-mono text-slate-700">
                {approval.arguments}
              </pre>
              <div className="flex items-center gap-2">
                <Button
                  size="sm"
                  onClick={() => onResolveApproval(approval.approval_id, true)}
                >
                  <Check className="h-3.5 w-3.5" /> Approve & Run
                </Button>
                <Button
                  variant="outline"
                  size="sm"
                  onClick={() => onResolveApproval(approval.approval_id, false)}
                >
                  <X className="h-3.5 w-3.5" /> Deny
                </Button>
              </div>
            </div>
          )}

          {/* Live App Build Stepper */}
          {buildStage && (
            <div className="rounded-xl border border-blue-200 bg-blue-50/80 px-4 py-3 text-sm text-blue-900 flex items-center gap-3">
              <Loader2 className="h-4 w-4 animate-spin text-blue-600 shrink-0" />
              <div>
                <div className="font-semibold text-xs uppercase tracking-wide text-blue-700">
                  Building Topic Web App
                </div>
                <div className="text-sm">{buildStage}</div>
              </div>
            </div>
          )}

          {/* Streaming assistant delta */}
          {streamingText && (
            <div className="flex justify-start">
              <div className="max-w-[85%] rounded-2xl border border-slate-200 bg-white px-4 py-2.5 text-sm text-slate-800 shadow-2xs prose-chat">
                <ReactMarkdown remarkPlugins={[remarkGfm]}>{streamingText}</ReactMarkdown>
              </div>
            </div>
          )}

          {/* Status indicator */}
          {sending && !streamingText && !buildStage && !approval && statusText && (
            <div className="flex items-center gap-2 text-xs text-slate-400 pl-1">
              <Loader2 className="h-3.5 w-3.5 animate-spin" /> {statusText}
            </div>
          )}

          {/* Friendly 1-Click App Proposal Card */}
          {proposal && !sending && (
            <div className="rounded-2xl border border-blue-200 bg-gradient-to-br from-blue-50 to-white p-4 shadow-xs space-y-2.5">
              <div className="flex items-center gap-2 text-blue-700 font-semibold text-sm">
                <Sparkles className="h-4 w-4" />
                {proposal.title}
              </div>
              <p className="text-xs text-slate-600">{proposal.reason}</p>
              {proposal.features && proposal.features.length > 0 && (
                <ul className="text-xs text-slate-600 list-disc pl-4 space-y-0.5">
                  {proposal.features.map((f, i) => (
                    <li key={i}>{f}</li>
                  ))}
                </ul>
              )}
              <Button size="sm" onClick={() => onAcceptProposal(proposal)}>
                <AppWindow className="h-3.5 w-3.5" /> Create Interactive Web App
              </Button>
            </div>
          )}

          <div ref={bottomRef} />
        </div>

        {/* Chat Input Bar */}
        <form onSubmit={handleSubmit} className="border-t border-slate-200 bg-white p-3.5 space-y-2">
          {pendingFiles.length > 0 && (
            <div className="flex flex-wrap gap-1.5">
              {pendingFiles.map((f) => (
                <span
                  key={f.id}
                  className="inline-flex items-center gap-1 rounded-full bg-blue-50 border border-blue-200 px-2.5 py-0.5 text-xs text-blue-700"
                >
                  {f.filename}
                  <button
                    type="button"
                    onClick={() =>
                      setPendingFiles((prev) => prev.filter((x) => x.id !== f.id))
                    }
                    className="hover:text-blue-900 cursor-pointer"
                  >
                    <X className="h-3 w-3" />
                  </button>
                </span>
              ))}
            </div>
          )}

          <div className="flex items-end gap-2 rounded-xl border border-slate-200 bg-slate-50/50 px-3 py-2 focus-within:border-slate-400 focus-within:bg-white transition-colors">
            <input
              ref={fileInputRef}
              type="file"
              accept="image/*,application/pdf,.csv,.json,.txt,.md"
              className="hidden"
              onChange={handleFileChange}
            />
            <Button
              type="button"
              variant="ghost"
              size="icon"
              disabled={uploading}
              onClick={() => fileInputRef.current?.click()}
              title="Attach image (receipt/screenshot), PDF, CSV, JSON, or text"
            >
              {uploading ? (
                <Loader2 className="h-4 w-4 animate-spin" />
              ) : (
                <Paperclip className="h-4 w-4" />
              )}
            </Button>
            <textarea
              rows={1}
              value={input}
              onChange={(e) => setInput(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === "Enter" && !e.shiftKey) {
                  e.preventDefault();
                  handleSubmit(e);
                }
              }}
              placeholder={
                hasApp
                  ? "Chat, ask about your app data, attach receipts/PDFs, or request features..."
                  : "Continue the conversation, attach images/PDFs, or ask to build a Web App..."
              }
              className="flex-1 max-h-36 resize-none bg-transparent text-sm text-slate-900 placeholder:text-slate-400 focus:outline-none py-1.5"
            />
            <Button type="submit" size="sm" disabled={!input.trim() || sending}>
              {sending ? (
                <Loader2 className="h-3.5 w-3.5 animate-spin" />
              ) : (
                <Send className="h-3.5 w-3.5" />
              )}
            </Button>
          </div>
        </form>
      </div>

      {/* Right Live Topic Web App & Engineering Tools Canvas */}
      <div
        className={`flex-1 h-full overflow-hidden ${
          mobileTab === "app" ? "block" : "hidden"
        } ${showAppPane ? "lg:block" : "lg:hidden"}`}
      >
        <AppCanvas
          topic={detail.topic}
          allTopics={allTopics}
          versions={detail.versions}
          tables={detail.tables}
          hasPreview={Boolean(detail.has_preview)}
          developerMode={developerMode}
          reloadKey={appReloadKey}
          onTopicUpdated={onRefreshDetail}
          onFixError={(errText, stack) =>
            onSendMessage(
              `The web app hit a runtime error. Please fix it automatically and rebuild:\nError: ${errText}\nStack:\n${stack.slice(0, 1200)}`
            )
          }
        />
      </div>
    </div>
  );
}
