import { useCallback, useEffect, useState } from "react";
import {
  api,
  type BlobMeta,
  type Topic,
  type TopicEvent,
  type TopicSubscription,
} from "@/lib/api";
import { Badge, Button, Input } from "@/components/ui/primitives";
import {
  Check,
  Copy,
  ExternalLink,
  FlaskConical,
  FolderArchive,
  Loader2,
  Plus,
  Radio,
  Rocket,
  Send,
  Trash2,
} from "lucide-react";

// --- 1. Editable Go Code IDE + Preview / Production Deploy ---

export function CodeIDEPanel({
  topic,
  onDeployed,
}: {
  topic: Topic;
  onDeployed: (isPreview: boolean) => void;
}) {
  const [code, setCode] = useState("");
  const [changelog, setChangelog] = useState("");
  const [loading, setLoading] = useState(true);
  const [deploying, setDeploying] = useState<"preview" | "prod" | null>(null);
  const [msg, setMsg] = useState<{ ok: boolean; text: string } | null>(null);

  useEffect(() => {
    setLoading(true);
    api
      .getAppSource(topic.id)
      .then((r) => setCode(r.source))
      .catch(() => setCode("// No Go source yet — ask the AI in chat to generate your app first."))
      .finally(() => setLoading(false));
  }, [topic.id, topic.app_version]);

  const handleDeploy = async (preview: boolean) => {
    setDeploying(preview ? "preview" : "prod");
    setMsg(null);
    try {
      const res = await api.saveAndBuildSource(
        topic.id,
        code,
        changelog.trim() || (preview ? "Preview edit" : "Manual IDE update"),
        preview
      );
      setChangelog("");
      setMsg({
        ok: true,
        text: preview
          ? `Preview live at ${res.result.url}`
          : `Production v${res.result.version} verified & deployed!`,
      });
      onDeployed(preview);
    } catch (e) {
      setMsg({ ok: false, text: (e as Error).message });
    } finally {
      setDeploying(null);
    }
  };

  return (
    <div className="flex h-full flex-col overflow-hidden">
      <div className="flex flex-wrap items-center justify-between gap-2 border-b border-slate-200 px-3.5 py-2.5 bg-slate-50/70">
        <Input
          placeholder="Commit / release note (optional)"
          value={changelog}
          onChange={(e) => setChangelog(e.target.value)}
          className="flex-1 min-w-[180px] h-8 text-xs"
        />
        <div className="flex items-center gap-1.5">
          <Button
            variant="outline"
            size="sm"
            disabled={deploying !== null || loading}
            onClick={() => handleDeploy(true)}
          >
            {deploying === "preview" ? (
              <Loader2 className="h-3.5 w-3.5 animate-spin" />
            ) : (
              <FlaskConical className="h-3.5 w-3.5 text-indigo-600" />
            )}
            Deploy Preview
          </Button>
          <Button
            size="sm"
            disabled={deploying !== null || loading}
            onClick={() => handleDeploy(false)}
          >
            {deploying === "prod" ? (
              <Loader2 className="h-3.5 w-3.5 animate-spin" />
            ) : (
              <Rocket className="h-3.5 w-3.5" />
            )}
            Verify &amp; Deploy
          </Button>
        </div>
      </div>

      {msg && (
        <div
          className={`px-4 py-2 text-xs font-mono whitespace-pre-wrap border-b ${
            msg.ok
              ? "bg-emerald-50 border-emerald-200 text-emerald-800"
              : "bg-red-50 border-red-200 text-red-700 max-h-40 overflow-auto"
          }`}
        >
          {msg.text}
        </div>
      )}

      <textarea
        value={code}
        onChange={(e) => setCode(e.target.value)}
        spellCheck={false}
        onKeyDown={(e) => {
          if (e.key === "Tab") {
            e.preventDefault();
            const start = e.currentTarget.selectionStart;
            const end = e.currentTarget.selectionEnd;
            const next = code.slice(0, start) + "\t" + code.slice(end);
            setCode(next);
            requestAnimationFrame(() => {
              e.currentTarget.selectionStart = e.currentTarget.selectionEnd = start + 1;
            });
          }
        }}
        className="flex-1 w-full resize-none bg-slate-950 p-4 font-mono text-xs text-slate-100 leading-relaxed focus:outline-none"
      />
    </div>
  );
}

// --- 2. Per-Topic Object / Blob Storage Browser ---

export function BlobsPanel({ topic }: { topic: Topic }) {
  const [blobs, setBlobs] = useState<BlobMeta[]>([]);
  const [copiedId, setCopiedId] = useState<string | null>(null);

  const load = useCallback(() => {
    api
      .listBlobs(topic.id)
      .then((r) => setBlobs(r.blobs))
      .catch(() => {});
  }, [topic.id]);

  useEffect(() => {
    load();
  }, [load]);

  return (
    <div className="h-full overflow-y-auto p-4 space-y-4">
      <div>
        <h3 className="text-sm font-semibold text-slate-900 flex items-center gap-2">
          <FolderArchive className="h-4 w-4 text-blue-600" /> Topic Blob / Object Storage
        </h3>
        <p className="text-xs text-slate-500 mt-0.5">
          Isolated file storage (<code className="font-mono">app.PutBlob()</code> →{" "}
          <code className="font-mono">/apps/{topic.slug}/_blobs/...</code>) for images, receipts,
          and generated documents.
        </p>
      </div>

      {blobs.length === 0 ? (
        <div className="rounded-xl border border-dashed border-slate-200 p-8 text-center text-xs text-slate-400">
          No blobs stored by this topic app yet.
        </div>
      ) : (
        <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
          {blobs.map((b) => (
            <div
              key={b.id}
              className="rounded-xl border border-slate-200 p-3 flex flex-col justify-between gap-2.5 bg-white"
            >
              {b.mime_type.startsWith("image/") && (
                <img
                  src={b.url}
                  alt={b.filename}
                  className="h-32 w-full rounded-lg object-cover bg-slate-100"
                />
              )}
              <div>
                <div className="font-semibold text-xs text-slate-900 truncate">{b.filename}</div>
                <div className="text-[11px] text-slate-400 font-mono mt-0.5">
                  {b.mime_type} · {(b.size_bytes / 1024).toFixed(1)} KB
                </div>
              </div>
              <div className="flex items-center justify-between pt-1 border-t border-slate-100">
                <div className="flex items-center gap-1.5">
                  <a
                    href={b.url}
                    target="_blank"
                    rel="noreferrer"
                    className="inline-flex items-center gap-1 text-xs text-blue-600 hover:underline font-medium"
                  >
                    Open <ExternalLink className="h-3 w-3" />
                  </a>
                  <button
                    onClick={() => {
                      navigator.clipboard.writeText(window.location.origin + b.url);
                      setCopiedId(b.id);
                      setTimeout(() => setCopiedId(null), 1500);
                    }}
                    className="inline-flex items-center gap-1 text-xs text-slate-500 hover:text-slate-800 cursor-pointer ml-2"
                  >
                    {copiedId === b.id ? (
                      <Check className="h-3 w-3 text-emerald-600" />
                    ) : (
                      <Copy className="h-3 w-3" />
                    )}
                    Copy URL
                  </button>
                </div>
                <Button
                  variant="ghost"
                  size="icon"
                  onClick={async () => {
                    await api.deleteBlob(topic.id, b.id);
                    load();
                  }}
                >
                  <Trash2 className="h-3.5 w-3.5 text-red-500" />
                </Button>
              </div>
            </div>
          ))}
        </div>
      )}
    </div>
  );
}

// --- 3. Cross-Topic Event Bus Panel ---

export function EventBusPanel({
  topic,
  allTopics,
}: {
  topic: Topic;
  allTopics: Topic[];
}) {
  const [subs, setSubs] = useState<TopicSubscription[]>([]);
  const [events, setEvents] = useState<TopicEvent[]>([]);
  const [eventType, setEventType] = useState("expense.added");
  const [targetTopicId, setTargetTopicId] = useState("");
  const [targetAction, setTargetAction] = useState<"app_webhook" | "agent_prompt">("app_webhook");
  const [targetPayload, setTargetPayload] = useState("/_events");
  const [testPayload, setTestPayload] = useState('{"amount": 120, "note": "Test event"}');
  const [pubMsg, setPubMsg] = useState("");

  const load = useCallback(() => {
    api.listSubscriptions(topic.id).then((r) => setSubs(r.subscriptions)).catch(() => {});
    api.listEvents(topic.id).then((r) => setEvents(r.events)).catch(() => {});
  }, [topic.id]);

  useEffect(() => {
    load();
  }, [load]);

  const otherTopics = allTopics.filter((t) => t.id !== topic.id && !t.archived);

  const handleCreateSub = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!targetTopicId || !eventType.trim()) return;
    await api.createSubscription(topic.id, {
      event_type: eventType.trim(),
      target_topic_id: targetTopicId,
      target_action: targetAction,
      target_payload: targetPayload.trim() || "/_events",
    });
    setTargetTopicId("");
    load();
  };

  const handleTestPublish = async () => {
    let parsed: unknown = {};
    try {
      parsed = JSON.parse(testPayload);
    } catch {
      parsed = { raw: testPayload };
    }
    const r = await api.publishEvent(topic.id, eventType.trim() || "test.event", parsed);
    setPubMsg(`Dispatched to ${r.delivered} subscriber(s)`);
    setTimeout(() => setPubMsg(""), 2500);
    load();
  };

  return (
    <div className="h-full overflow-y-auto p-4 space-y-5">
      <div>
        <h3 className="text-sm font-semibold text-slate-900 flex items-center gap-2">
          <Radio className="h-4 w-4 text-indigo-600" /> Cross-Topic Event Bus
        </h3>
        <p className="text-xs text-slate-500 mt-0.5">
          Connect topics together: when this topic publishes an event via{" "}
          <code className="font-mono">app.PublishEvent()</code>, subscribed topics react
          automatically. Tip: you can also reference any topic in chat with{" "}
          <code className="font-mono">@slug</code>!
        </p>
      </div>

      {/* Create Subscription Rule */}
      <form
        onSubmit={handleCreateSub}
        className="rounded-xl border border-slate-200 bg-slate-50/70 p-3.5 space-y-2.5"
      >
        <div className="text-xs font-semibold text-slate-700">
          When <code className="font-mono">@{topic.slug}</code> emits event:
        </div>
        <div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
          <Input
            placeholder="Event type (e.g. expense.added or *)"
            value={eventType}
            onChange={(e) => setEventType(e.target.value)}
            className="font-mono text-xs"
          />
          <select
            className="h-9 rounded-lg border border-slate-200 bg-white px-3 text-xs"
            value={targetTopicId}
            onChange={(e) => setTargetTopicId(e.target.value)}
          >
            <option value="">Deliver to target topic...</option>
            {otherTopics.map((t) => (
              <option key={t.id} value={t.id}>
                {t.icon} @{t.slug} ({t.title})
              </option>
            ))}
          </select>
        </div>
        <div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
          <select
            className="h-9 rounded-lg border border-slate-200 bg-white px-3 text-xs"
            value={targetAction}
            onChange={(e) =>
              setTargetAction(e.target.value as "app_webhook" | "agent_prompt")
            }
          >
            <option value="app_webhook">POST to Target App Route</option>
            <option value="agent_prompt">Run Target AI Agent Prompt</option>
          </select>
          <Input
            placeholder={targetAction === "app_webhook" ? "/_events" : "Prompt instruction"}
            value={targetPayload}
            onChange={(e) => setTargetPayload(e.target.value)}
            className="text-xs"
          />
        </div>
        <Button type="submit" size="sm" disabled={!targetTopicId}>
          <Plus className="h-3.5 w-3.5" /> Add Subscription
        </Button>
      </form>

      {/* Active Subscriptions */}
      <div className="space-y-2">
        <div className="text-xs font-semibold uppercase text-slate-500">
          Subscriptions ({subs.length})
        </div>
        {subs.length === 0 ? (
          <div className="text-xs text-slate-400">No cross-topic subscriptions yet.</div>
        ) : (
          subs.map((s) => (
            <div
              key={s.id}
              className="flex items-center justify-between rounded-xl border border-slate-200 px-3.5 py-2.5 text-xs"
            >
              <div className="space-y-0.5">
                <div className="flex flex-wrap items-center gap-1.5 font-mono">
                  <span className="font-semibold text-slate-800">@{s.source_topic_slug}</span>
                  <Badge variant="blue">{s.event_type}</Badge>
                  <span>→</span>
                  <span className="font-semibold text-slate-800">@{s.target_topic_slug}</span>
                  <Badge variant="success">{s.delivery_count} delivered</Badge>
                </div>
                <div className="text-[11px] text-slate-500">
                  {s.target_action}: <code className="font-mono">{s.target_payload}</code>
                </div>
              </div>
              <Button
                variant="ghost"
                size="icon"
                onClick={async () => {
                  await api.deleteSubscription(topic.id, s.id);
                  load();
                }}
              >
                <Trash2 className="h-3.5 w-3.5 text-red-500" />
              </Button>
            </div>
          ))
        )}
      </div>

      {/* Manual Test Event Emitter */}
      <div className="rounded-xl border border-slate-200 p-3.5 space-y-2">
        <div className="text-xs font-semibold text-slate-700">Emit Test Event</div>
        <div className="flex gap-2">
          <Input
            value={testPayload}
            onChange={(e) => setTestPayload(e.target.value)}
            className="font-mono text-xs flex-1"
          />
          <Button variant="outline" size="sm" onClick={handleTestPublish}>
            <Send className="h-3.5 w-3.5" /> Emit
          </Button>
        </div>
        {pubMsg && <div className="text-xs text-emerald-600">{pubMsg}</div>}
      </div>

      {/* Recent Events Log */}
      {events.length > 0 && (
        <div className="space-y-1.5">
          <div className="text-xs font-semibold uppercase text-slate-500">Recent Events</div>
          {events.map((ev) => (
            <div
              key={ev.id}
              className="rounded-lg border border-slate-200 bg-slate-50/70 px-3 py-2 text-xs font-mono"
            >
              <div className="flex items-center justify-between">
                <Badge variant="blue">{ev.event_type}</Badge>
                <span className="text-[10px] text-slate-400">
                  {ev.delivered_count} delivered · {new Date(ev.created_at).toLocaleTimeString()}
                </span>
              </div>
              <div className="mt-1 text-[11px] text-slate-600 truncate">
                {JSON.stringify(ev.payload)}
              </div>
            </div>
          ))}
        </div>
      )}
    </div>
  );
}
