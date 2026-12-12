import { useCallback, useEffect, useState } from "react";
import { api, type FleetResponse } from "@/lib/api";
import { Badge, Button } from "@/components/ui/primitives";
import {
  Activity,
  Clock,
  Cpu,
  Database,
  DollarSign,
  ExternalLink,
  HardDrive,
  Loader2,
  Moon,
  RefreshCw,
} from "lucide-react";

function fmtMB(bytes: number) {
  return (bytes / (1024 * 1024)).toFixed(2) + " MB";
}

export function FleetDashboard({
  onSelectTopic,
}: {
  onSelectTopic: (topicId: string) => void;
}) {
  const [fleet, setFleet] = useState<FleetResponse | null>(null);
  const [loading, setLoading] = useState(true);
  const [busyId, setBusyId] = useState<string | null>(null);

  const loadFleet = useCallback(async () => {
    setLoading(true);
    try {
      const res = await api.getFleet();
      setFleet(res);
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    loadFleet();
  }, [loadFleet]);

  const handleSleepAll = async () => {
    setBusyId("all");
    try {
      await api.sleepAllFleet();
      await loadFleet();
    } finally {
      setBusyId(null);
    }
  };

  const handleAction = async (topicId: string, act: "restart" | "sleep") => {
    setBusyId(topicId);
    try {
      if (act === "restart") {
        await api.runtimeRestart(topicId);
      } else {
        await api.runtimeSleep(topicId);
      }
      await loadFleet();
    } finally {
      setBusyId(null);
    }
  };

  return (
    <div className="flex-1 overflow-y-auto px-6 py-8">
      <div className="mx-auto max-w-6xl space-y-6">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <div>
            <h1 className="text-2xl font-bold tracking-tight text-slate-900 flex items-center gap-2">
              <Activity className="h-6 w-6 text-blue-600" /> Personal AI PaaS Fleet
            </h1>
            <p className="text-sm text-slate-500 mt-0.5">
              Live control plane for all Topic Micro-Apps, PostgreSQL 18 databases, schedules, and resource usage.
            </p>
          </div>
          <div className="flex items-center gap-2">
            <Button variant="outline" size="sm" disabled={loading} onClick={loadFleet}>
              <RefreshCw className={`h-3.5 w-3.5 ${loading ? "animate-spin" : ""}`} /> Refresh
            </Button>
            <Button
              variant="secondary"
              size="sm"
              disabled={busyId === "all"}
              onClick={handleSleepAll}
            >
              <Moon className="h-3.5 w-3.5" /> Sleep All Running Apps
            </Button>
          </div>
        </div>

        {!fleet ? (
          <div className="flex items-center justify-center py-20 text-slate-400">
            <Loader2 className="h-5 w-5 animate-spin mr-2" /> Loading fleet telemetry...
          </div>
        ) : (
          <>
            {/* KPI Summary Cards */}
            <div className="grid grid-cols-2 lg:grid-cols-5 gap-3.5">
              <div className="rounded-2xl border border-slate-200 bg-white p-4 shadow-2xs">
                <div className="flex items-center gap-1.5 text-xs font-medium text-slate-500">
                  <Cpu className="h-3.5 w-3.5 text-emerald-600" /> Running Apps
                </div>
                <div className="text-2xl font-bold text-slate-900 mt-1">
                  {fleet.summary.running_apps}
                  <span className="text-sm font-normal text-slate-400">
                    {" "}
                    / {fleet.summary.total_topics}
                  </span>
                </div>
              </div>
              <div className="rounded-2xl border border-slate-200 bg-white p-4 shadow-2xs">
                <div className="flex items-center gap-1.5 text-xs font-medium text-slate-500">
                  <HardDrive className="h-3.5 w-3.5 text-blue-600" /> Active RAM
                </div>
                <div className="text-2xl font-bold text-slate-900 mt-1">
                  {(fleet.summary.total_ram_kb / 1024).toFixed(1)} MB
                </div>
              </div>
              <div className="rounded-2xl border border-slate-200 bg-white p-4 shadow-2xs">
                <div className="flex items-center gap-1.5 text-xs font-medium text-slate-500">
                  <Database className="h-3.5 w-3.5 text-indigo-600" /> Postgres Storage
                </div>
                <div className="text-2xl font-bold text-slate-900 mt-1">
                  {fmtMB(fleet.summary.total_db_bytes)}
                </div>
              </div>
              <div className="rounded-2xl border border-slate-200 bg-white p-4 shadow-2xs">
                <div className="flex items-center gap-1.5 text-xs font-medium text-slate-500">
                  <Clock className="h-3.5 w-3.5 text-amber-600" /> Cron / Hooks
                </div>
                <div className="text-2xl font-bold text-slate-900 mt-1">
                  {fleet.summary.total_enabled_jobs}
                  <span className="text-sm font-normal text-slate-400">
                    {" "}
                    jobs · {fleet.summary.total_webhooks} hits
                  </span>
                </div>
              </div>
              <div className="rounded-2xl border border-slate-200 bg-white p-4 shadow-2xs col-span-2 lg:col-span-1">
                <div className="flex items-center gap-1.5 text-xs font-medium text-slate-500">
                  <DollarSign className="h-3.5 w-3.5 text-emerald-600" /> 30d LLM Cost
                </div>
                <div className="text-2xl font-bold text-slate-900 mt-1">
                  ${fleet.summary.est_cost_30d_usd.toFixed(3)}
                </div>
              </div>
            </div>

            {/* Fleet Table */}
            <div className="rounded-2xl border border-slate-200 bg-white shadow-2xs overflow-x-auto">
              <table className="w-full text-left text-xs">
                <thead className="border-b border-slate-200 bg-slate-50/70 text-[11px] uppercase tracking-wider text-slate-500">
                  <tr>
                    <th className="px-4 py-3">Topic / App</th>
                    <th className="px-4 py-3">State</th>
                    <th className="px-4 py-3">RAM</th>
                    <th className="px-4 py-3">Postgres DB</th>
                    <th className="px-4 py-3">Blobs</th>
                    <th className="px-4 py-3">Automations</th>
                    <th className="px-4 py-3 text-right">Actions</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-slate-100">
                  {fleet.apps.map((item) => {
                    const t = item.topic;
                    const hasApp = t.app_status === "ready";
                    return (
                      <tr key={t.id} className="hover:bg-slate-50/60">
                        <td className="px-4 py-3">
                          <div className="flex items-center gap-2.5">
                            <span className="text-lg">{t.icon || "💬"}</span>
                            <div>
                              <button
                                onClick={() => onSelectTopic(t.id)}
                                className="font-semibold text-slate-900 hover:text-blue-600 cursor-pointer text-left"
                              >
                                {t.title}
                              </button>
                              <div className="flex items-center gap-1.5 mt-0.5">
                                {hasApp ? (
                                  <a
                                    href={`/apps/${t.slug}/`}
                                    target="_blank"
                                    rel="noreferrer"
                                    className="font-mono text-[11px] text-blue-600 hover:underline inline-flex items-center gap-0.5"
                                  >
                                    /apps/{t.slug}/ (v{t.app_version})
                                    <ExternalLink className="h-2.5 w-2.5" />
                                  </a>
                                ) : (
                                  <span className="text-[11px] text-slate-400">Chat only</span>
                                )}
                                {item.has_preview && <Badge variant="blue">Preview</Badge>}
                              </div>
                            </div>
                          </div>
                        </td>
                        <td className="px-4 py-3">
                          {!hasApp ? (
                            <Badge>No App</Badge>
                          ) : item.runtime.circuit_open ? (
                            <Badge variant="warn">Circuit Open</Badge>
                          ) : item.runtime.running ? (
                            <Badge variant="success">Running</Badge>
                          ) : (
                            <Badge>Sleeping (0 MB)</Badge>
                          )}
                        </td>
                        <td className="px-4 py-3 font-mono text-slate-700">
                          {item.runtime.running
                            ? `${(item.runtime.rss_kb / 1024).toFixed(1)} MB`
                            : "0 MB"}
                        </td>
                        <td className="px-4 py-3 font-mono text-slate-700">
                          {item.db_size_bytes > 0 ? fmtMB(item.db_size_bytes) : "—"}
                        </td>
                        <td className="px-4 py-3 font-mono text-slate-700">{item.blob_count}</td>
                        <td className="px-4 py-3 text-slate-600">
                          {item.enabled_jobs} cron · {item.webhook_triggers} hooks
                        </td>
                        <td className="px-4 py-3 text-right">
                          <div className="inline-flex items-center gap-1.5">
                            <Button
                              variant="outline"
                              size="sm"
                              onClick={() => onSelectTopic(t.id)}
                            >
                              Open
                            </Button>
                            {hasApp && (
                              <>
                                <Button
                                  variant="ghost"
                                  size="sm"
                                  disabled={busyId === t.id}
                                  onClick={() => handleAction(t.id, "restart")}
                                >
                                  Restart
                                </Button>
                                {item.runtime.running && (
                                  <Button
                                    variant="ghost"
                                    size="sm"
                                    disabled={busyId === t.id}
                                    onClick={() => handleAction(t.id, "sleep")}
                                  >
                                    Sleep
                                  </Button>
                                )}
                              </>
                            )}
                          </div>
                        </td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </div>
          </>
        )}
      </div>
    </div>
  );
}
