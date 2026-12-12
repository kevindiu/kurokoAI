import { useCallback, useEffect, useState } from "react";
import { api, type Topic, type TopicJob, type TopicJobRun } from "@/lib/api";
import { Badge, Button, Input } from "@/components/ui/primitives";
import { Clock, Loader2, Play, Plus, Trash2 } from "lucide-react";

const CRON_PRESETS = [
  { label: "Every day at 9:00 AM", expr: "0 9 * * *" },
  { label: "Every Monday at 9:00 AM", expr: "0 9 * * 1" },
  { label: "Every hour", expr: "@hourly" },
  { label: "Every 30 minutes", expr: "@every 30m" },
  { label: "Every night at 11:00 PM", expr: "0 23 * * *" },
];

export function TopicJobsPanel({ topic }: { topic: Topic }) {
  const [jobs, setJobs] = useState<TopicJob[]>([]);
  const [runsByJob, setRunsByJob] = useState<Record<string, TopicJobRun[]>>({});
  const [expandedJob, setExpandedJob] = useState<string | null>(null);
  const [runningId, setRunningId] = useState<string | null>(null);
  const [error, setError] = useState("");

  const [name, setName] = useState("");
  const [cronExpr, setCronExpr] = useState("0 9 * * *");
  const [actionType, setActionType] = useState<"agent_prompt" | "app_webhook">("agent_prompt");
  const [notifyOn, setNotifyOn] = useState<"none" | "error" | "always">("error");
  const [payload, setPayload] = useState("");
  const [creating, setCreating] = useState(false);

  const loadJobs = useCallback(async () => {
    try {
      const res = await api.listJobs(topic.id);
      setJobs(res.jobs);
    } catch (e) {
      setError((e as Error).message);
    }
  }, [topic.id]);

  useEffect(() => {
    loadJobs();
  }, [loadJobs]);

  const loadRuns = async (jobId: string) => {
    const res = await api.listJobRuns(topic.id, jobId);
    setRunsByJob((prev) => ({ ...prev, [jobId]: res.runs }));
  };

  const handleCreate = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!name.trim() || !cronExpr.trim() || !payload.trim()) return;
    setCreating(true);
    setError("");
    try {
      await api.createJob(topic.id, {
        name: name.trim(),
        cron_expr: cronExpr.trim(),
        action_type: actionType,
        payload: payload.trim(),
        notify_on: notifyOn,
      });
      setName("");
      setPayload("");
      await loadJobs();
    } catch (err) {
      setError((err as Error).message);
    } finally {
      setCreating(false);
    }
  };

  const handleToggle = async (j: TopicJob) => {
    await api.updateJob(topic.id, j.id, { enabled: !j.enabled });
    loadJobs();
  };

  const handleRunNow = async (j: TopicJob) => {
    setRunningId(j.id);
    setError("");
    try {
      await api.runJobNow(topic.id, j.id);
      setExpandedJob(j.id);
      await loadJobs();
      await loadRuns(j.id);
    } catch (err) {
      setError((err as Error).message);
    } finally {
      setRunningId(null);
    }
  };

  const handleDelete = async (jobId: string) => {
    if (!confirm("Delete this scheduled job?")) return;
    await api.deleteJob(topic.id, jobId);
    loadJobs();
  };

  return (
    <div className="h-full overflow-y-auto p-4 space-y-5">
      <div>
        <h3 className="text-sm font-semibold text-slate-900 flex items-center gap-2">
          <Clock className="h-4 w-4 text-blue-600" /> Scheduled Automations (Cron Jobs)
        </h3>
        <p className="text-xs text-slate-500 mt-0.5">
          Run recurring AI tasks or trigger routes inside <code className="font-mono">/apps/{topic.slug}/</code> automatically. You can also ask the AI in chat to schedule jobs for you.
        </p>
      </div>

      {error && (
        <div className="rounded-lg border border-red-200 bg-red-50 px-3 py-2 text-xs text-red-700">
          {error}
        </div>
      )}

      {/* Create Form */}
      <form
        onSubmit={handleCreate}
        className="rounded-xl border border-slate-200 bg-slate-50/70 p-3.5 space-y-3"
      >
        <div className="grid grid-cols-1 sm:grid-cols-3 gap-2.5">
          <Input
            placeholder="Job Name (e.g. Weekly Digest)"
            value={name}
            onChange={(e) => setName(e.target.value)}
          />
          <select
            className="h-9 rounded-lg border border-slate-200 bg-white px-3 text-sm"
            value={actionType}
            onChange={(e) =>
              setActionType(e.target.value as "agent_prompt" | "app_webhook")
            }
          >
            <option value="agent_prompt">Run AI Agent Prompt</option>
            <option value="app_webhook">Call Topic App Route (POST)</option>
          </select>
          <select
            className="h-9 rounded-lg border border-slate-200 bg-white px-3 text-sm"
            value={notifyOn}
            onChange={(e) =>
              setNotifyOn(e.target.value as "none" | "error" | "always")
            }
          >
            <option value="error">Notify: On Error</option>
            <option value="always">Notify: Always</option>
            <option value="none">Notify: Off</option>
          </select>
        </div>

        <div className="space-y-1.5">
          <div className="flex flex-wrap gap-1.5">
            {CRON_PRESETS.map((p) => (
              <button
                type="button"
                key={p.expr}
                onClick={() => setCronExpr(p.expr)}
                className={`rounded-full px-2.5 py-0.5 text-[11px] font-medium border cursor-pointer ${
                  cronExpr === p.expr
                    ? "bg-slate-900 text-white border-slate-900"
                    : "bg-white text-slate-600 border-slate-200 hover:bg-slate-100"
                }`}
              >
                {p.label}
              </button>
            ))}
          </div>
          <Input
            placeholder="Cron expression (e.g. 0 9 * * * or @every 1h)"
            value={cronExpr}
            onChange={(e) => setCronExpr(e.target.value)}
            className="font-mono text-xs"
          />
        </div>

        <Input
          placeholder={
            actionType === "agent_prompt"
              ? "Prompt to run on schedule (e.g. Summarize this week's expenses from the database)"
              : "Relative route inside your app (e.g. /_cron/sync)"
          }
          value={payload}
          onChange={(e) => setPayload(e.target.value)}
        />

        <Button type="submit" size="sm" disabled={creating}>
          {creating ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Plus className="h-3.5 w-3.5" />}
          Create Schedule
        </Button>
      </form>

      {/* Active Jobs List */}
      <div className="space-y-2.5">
        {jobs.length === 0 ? (
          <div className="rounded-xl border border-dashed border-slate-200 p-6 text-center text-xs text-slate-400">
            No scheduled jobs yet. Create one above or tell the AI in chat!
          </div>
        ) : (
          jobs.map((j) => {
            const expanded = expandedJob === j.id;
            const runs = runsByJob[j.id] || [];
            return (
              <div
                key={j.id}
                className="rounded-xl border border-slate-200 bg-white p-3.5 space-y-2"
              >
                <div className="flex flex-wrap items-start justify-between gap-2">
                  <div className="space-y-1">
                    <div className="flex items-center gap-2">
                      <input
                        type="checkbox"
                        checked={j.enabled}
                        onChange={() => handleToggle(j)}
                        className="h-4 w-4 rounded accent-slate-900"
                      />
                      <span className="font-semibold text-sm text-slate-900">{j.name}</span>
                      <Badge variant="blue">{j.cron_expr}</Badge>
                      <Badge
                        variant={
                          j.last_status === "success"
                            ? "success"
                            : j.last_status === "error"
                            ? "warn"
                            : "default"
                        }
                      >
                        {j.last_status}
                      </Badge>
                    </div>
                    <div className="text-xs text-slate-500">
                      <span className="font-mono text-[11px] bg-slate-100 px-1.5 py-0.5 rounded mr-1.5">
                        {j.action_type}
                      </span>
                      {j.payload}
                    </div>
                    {j.next_run_at && j.enabled && (
                      <div className="text-[11px] text-slate-400">
                        Next run: {new Date(j.next_run_at).toLocaleString()}
                      </div>
                    )}
                  </div>

                  <div className="flex items-center gap-1.5">
                    <Button
                      variant="outline"
                      size="sm"
                      disabled={runningId === j.id}
                      onClick={() => handleRunNow(j)}
                    >
                      {runningId === j.id ? (
                        <Loader2 className="h-3.5 w-3.5 animate-spin" />
                      ) : (
                        <Play className="h-3.5 w-3.5" />
                      )}
                      Run Now
                    </Button>
                    <Button
                      variant="ghost"
                      size="sm"
                      onClick={() => {
                        if (expanded) {
                          setExpandedJob(null);
                        } else {
                          setExpandedJob(j.id);
                          loadRuns(j.id);
                        }
                      }}
                    >
                      History
                    </Button>
                    <Button
                      variant="ghost"
                      size="icon"
                      onClick={() => handleDelete(j.id)}
                      title="Delete job"
                    >
                      <Trash2 className="h-3.5 w-3.5 text-red-500" />
                    </Button>
                  </div>
                </div>

                {expanded && (
                  <div className="border-t border-slate-100 pt-2.5 space-y-2">
                    {runs.length === 0 ? (
                      <div className="text-xs text-slate-400">No runs recorded yet.</div>
                    ) : (
                      runs.map((r) => (
                        <div
                          key={r.id}
                          className="rounded-lg bg-slate-50 border border-slate-200 p-2.5 text-xs space-y-1"
                        >
                          <div className="flex items-center justify-between">
                            <div className="flex items-center gap-2">
                              <Badge variant={r.status === "success" ? "success" : "warn"}>
                                {r.status}
                              </Badge>
                              <span className="text-slate-500">
                                {new Date(r.started_at).toLocaleString()}
                              </span>
                            </div>
                            <span className="font-mono text-slate-400">{r.duration_ms}ms</span>
                          </div>
                          {r.output && (
                            <pre className="max-h-36 overflow-auto whitespace-pre-wrap rounded bg-white p-2 text-[11px] text-slate-700 border border-slate-100">
                              {r.output}
                            </pre>
                          )}
                        </div>
                      ))
                    )}
                  </div>
                )}
              </div>
            );
          })
        )}
      </div>
    </div>
  );
}
