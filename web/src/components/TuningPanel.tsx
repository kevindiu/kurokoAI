import { useRef } from "react";
import type {
  BuilderParams,
  HarnessParams,
  RuntimeParams,
  RuntimeSettings,
  TopicParams,
} from "@/lib/api";
import { Button, Input } from "@/components/ui/primitives";
import { Download, RotateCcw, Upload } from "lucide-react";

function NumField({
  label,
  hint,
  value,
  step = "1",
  onChange,
}: {
  label: string;
  hint?: string;
  value: number | null | undefined;
  step?: string;
  onChange: (n: number) => void;
}) {
  return (
    <div>
      <label className="text-xs font-semibold text-slate-700 block">{label}</label>
      {hint && <span className="text-[11px] text-slate-400 block mb-1">{hint}</span>}
      <Input
        type="number"
        step={step}
        value={value ?? ""}
        onChange={(e) => onChange(Number(e.target.value))}
        className="h-8 text-xs font-mono"
      />
    </div>
  );
}

function OptFloatField({
  label,
  hint,
  value,
  onChange,
}: {
  label: string;
  hint?: string;
  value: number | null | undefined;
  onChange: (n: number | null) => void;
}) {
  return (
    <div>
      <label className="text-xs font-semibold text-slate-700 block">{label}</label>
      {hint && <span className="text-[11px] text-slate-400 block mb-1">{hint}</span>}
      <Input
        type="number"
        step="0.05"
        min="0"
        max="2"
        placeholder="(provider default)"
        value={value ?? ""}
        onChange={(e) => onChange(e.target.value === "" ? null : Number(e.target.value))}
        className="h-8 text-xs font-mono"
      />
    </div>
  );
}

export function TuningPanel({
  settings,
  onChange,
  onResetDefaults,
}: {
  settings: RuntimeSettings;
  onChange: (next: RuntimeSettings) => void;
  onResetDefaults: () => void;
}) {
  const importRef = useRef<HTMLInputElement>(null);

  const setH = (patch: Partial<HarnessParams>) =>
    onChange({ ...settings, harness: { ...settings.harness, ...patch } });
  const setT = (patch: Partial<TopicParams>) =>
    onChange({ ...settings, topic: { ...settings.topic, ...patch } });
  const setB = (patch: Partial<BuilderParams>) =>
    onChange({ ...settings, builder: { ...settings.builder, ...patch } });
  const setR = (patch: Partial<RuntimeParams>) =>
    onChange({ ...settings, runtime: { ...settings.runtime, ...patch } });

  const handleExportJSON = () => {
    const exportPayload = {
      context_budget_tokens: settings.context_budget_tokens,
      auto_propose_apps: settings.auto_propose_apps,
      developer_mode: settings.developer_mode,
      require_mcp_approval: settings.require_mcp_approval,
      routing: settings.routing,
      harness: settings.harness,
      topic: settings.topic,
      builder: settings.builder,
      runtime: settings.runtime,
    };
    const blob = new Blob([JSON.stringify(exportPayload, null, 2)], {
      type: "application/json",
    });
    const url = URL.createObjectURL(blob);
    const a = document.createElement("a");
    a.href = url;
    a.download = "kuroko-harness-config.json";
    a.click();
    URL.revokeObjectURL(url);
  };

  const handleImportJSON = (e: React.ChangeEvent<HTMLInputElement>) => {
    const f = e.target.files?.[0];
    if (!f) return;
    const reader = new FileReader();
    reader.onload = () => {
      try {
        const parsed = JSON.parse(String(reader.result));
        onChange({
          ...settings,
          context_budget_tokens:
            parsed.context_budget_tokens ?? settings.context_budget_tokens,
          auto_propose_apps: parsed.auto_propose_apps ?? settings.auto_propose_apps,
          developer_mode: parsed.developer_mode ?? settings.developer_mode,
          require_mcp_approval:
            parsed.require_mcp_approval ?? settings.require_mcp_approval,
          harness: { ...settings.harness, ...(parsed.harness || {}) },
          topic: { ...settings.topic, ...(parsed.topic || {}) },
          builder: { ...settings.builder, ...(parsed.builder || {}) },
          runtime: { ...settings.runtime, ...(parsed.runtime || {}) },
        });
      } catch {
        alert("Invalid JSON config file.");
      }
    };
    reader.readAsText(f);
    e.target.value = "";
  };

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-slate-200 bg-slate-50/70 px-3.5 py-2.5">
        <span className="text-xs text-slate-600">
          Every parameter hot-reloads immediately on Save (zero server restart).
        </span>
        <div className="flex items-center gap-1.5">
          <input
            ref={importRef}
            type="file"
            accept=".json,application/json"
            className="hidden"
            onChange={handleImportJSON}
          />
          <Button variant="outline" size="sm" onClick={handleExportJSON}>
            <Download className="h-3.5 w-3.5" /> Export JSON
          </Button>
          <Button variant="outline" size="sm" onClick={() => importRef.current?.click()}>
            <Upload className="h-3.5 w-3.5" /> Import JSON
          </Button>
          <Button variant="ghost" size="sm" onClick={onResetDefaults}>
            <RotateCcw className="h-3.5 w-3.5" /> Reset Defaults
          </Button>
        </div>
      </div>

      {/* 1. Agent Loop & Context */}
      <details open className="rounded-xl border border-slate-200 p-4 space-y-3">
        <summary className="text-sm font-semibold text-slate-900 cursor-pointer">
          1. Agent Loop &amp; Context Budgeting
        </summary>
        <div className="grid grid-cols-1 sm:grid-cols-3 gap-3 pt-2">
          <NumField
            label="Max Tool Steps / Turn"
            hint="ReAct loop ceiling"
            value={settings.harness.max_tool_steps}
            onChange={(n) => setH({ max_tool_steps: n })}
          />
          <NumField
            label="Max Parallel Sub-Agents"
            hint="Concurrent spawn_subagents cap (1–8)"
            value={settings.harness.max_sub_agents ?? 4}
            onChange={(n) => setH({ max_sub_agents: n })}
          />
          <NumField
            label="Sub-Agent Max Steps"
            hint="Step ceiling per sub-agent (1–12)"
            value={settings.harness.sub_agent_max_steps ?? 5}
            onChange={(n) => setH({ sub_agent_max_steps: n })}
          />
          <NumField
            label="Context Budget (Tokens)"
            hint="Compaction ceiling"
            value={settings.context_budget_tokens}
            onChange={(n) => onChange({ ...settings, context_budget_tokens: n })}
          />
          <NumField
            label="Compaction Ratio"
            hint="0.1–0.95 (default 0.75)"
            step="0.05"
            value={settings.harness.compaction_trigger_ratio}
            onChange={(n) => setH({ compaction_trigger_ratio: n })}
          />
          <NumField
            label="Keep Recent Messages"
            hint="Preserved verbatim on compact"
            value={settings.harness.compaction_keep_recent_msgs}
            onChange={(n) => setH({ compaction_keep_recent_msgs: n })}
          />
          <NumField
            label="History Fetch Limit"
            hint="Max turns loaded per call"
            value={settings.harness.history_fetch_limit}
            onChange={(n) => setH({ history_fetch_limit: n })}
          />
          <NumField
            label="Memory Inject Limit"
            hint="Facts/summaries injected"
            value={settings.harness.memory_inject_limit}
            onChange={(n) => setH({ memory_inject_limit: n })}
          />
          <NumField
            label="Tool Offload Bytes"
            hint="Save larger outputs to scratch"
            value={settings.harness.tool_output_offload_bytes}
            onChange={(n) => setH({ tool_output_offload_bytes: n })}
          />
          <NumField
            label="Chat Max Tokens"
            hint="Per assistant response"
            value={settings.harness.chat_max_tokens}
            onChange={(n) => setH({ chat_max_tokens: n })}
          />
          <OptFloatField
            label="Chat Temperature"
            hint="Blank = model default"
            value={settings.harness.chat_temperature}
            onChange={(n) => setH({ chat_temperature: n })}
          />
          <NumField
            label="MCP Deferred Threshold"
            hint="Switch to search above N tools"
            value={settings.harness.mcp_deferred_threshold}
            onChange={(n) => setH({ mcp_deferred_threshold: n })}
          />
          <NumField
            label="HITL Timeout (sec)"
            hint="Wait for tool approval"
            value={settings.harness.hitl_approval_timeout_sec}
            onChange={(n) => setH({ hitl_approval_timeout_sec: n })}
          />
          <NumField
            label="Max Vision Attachments"
            hint="Images/PDFs per turn"
            value={settings.harness.max_inline_attachments}
            onChange={(n) => setH({ max_inline_attachments: n })}
          />
          <NumField
            label="Max Attachment Size (MB)"
            hint="Per inline image/PDF"
            value={settings.harness.max_attachment_mb}
            onChange={(n) => setH({ max_attachment_mb: n })}
          />
        </div>
        <div className="pt-1">
          <label className="text-xs font-semibold text-slate-700 block mb-1">
            Custom Global System Prompt (appended to every chat)
          </label>
          <textarea
            rows={2}
            value={settings.harness.custom_system_prompt}
            onChange={(e) => setH({ custom_system_prompt: e.target.value })}
            placeholder="e.g. Always reply concisely in Hong Kong Cantonese and prefer HKD currency..."
            className="w-full rounded-lg border border-slate-200 p-2.5 text-xs focus:border-slate-400 focus:outline-none"
          />
        </div>
      </details>

      {/* 2. Topic Router & Drift */}
      <details className="rounded-xl border border-slate-200 p-4 space-y-3">
        <summary className="text-sm font-semibold text-slate-900 cursor-pointer">
          2. Topic Auto-Classification &amp; Drift Detection
        </summary>
        <div className="grid grid-cols-1 sm:grid-cols-2 gap-3 pt-2">
          <NumField
            label="Candidate Topics (pgvector Top-K)"
            value={settings.topic.candidate_topic_limit}
            onChange={(n) => setT({ candidate_topic_limit: n })}
          />
          <NumField
            label="Classifier Temperature"
            step="0.05"
            value={settings.topic.classifier_temperature}
            onChange={(n) => setT({ classifier_temperature: n })}
          />
          <NumField
            label="Drift Min Messages"
            hint="Only check drift after N messages"
            value={settings.topic.drift_min_messages}
            onChange={(n) => setT({ drift_min_messages: n })}
          />
          <NumField
            label="Drift Confidence Threshold"
            hint="0.5–0.99 (default 0.78)"
            step="0.02"
            value={settings.topic.drift_confidence_threshold}
            onChange={(n) => setT({ drift_confidence_threshold: n })}
          />
        </div>
        <label className="flex items-center gap-2 text-xs text-slate-700 cursor-pointer">
          <input
            type="checkbox"
            checked={settings.topic.drift_detection_enabled}
            onChange={(e) => setT({ drift_detection_enabled: e.target.checked })}
            className="h-4 w-4 rounded accent-slate-900"
          />
          Enable Mid-Conversation Topic Drift Detection
        </label>
      </details>

      {/* 3. App Builder & QA Sensors */}
      <details className="rounded-xl border border-slate-200 p-4 space-y-3">
        <summary className="text-sm font-semibold text-slate-900 cursor-pointer">
          3. Go App Builder &amp; Deterministic QA Sensors
        </summary>
        <div className="grid grid-cols-1 sm:grid-cols-3 gap-3 pt-2">
          <NumField
            label="Max Self-Heal Retries"
            value={settings.builder.max_build_attempts}
            onChange={(n) => setB({ max_build_attempts: n })}
          />
          <NumField
            label="Builder Max Tokens"
            value={settings.builder.builder_max_tokens}
            onChange={(n) => setB({ builder_max_tokens: n })}
          />
          <OptFloatField
            label="Builder Temperature"
            value={settings.builder.builder_temperature}
            onChange={(n) => setB({ builder_temperature: n })}
          />
          <NumField
            label="Compile Timeout (sec)"
            value={settings.builder.compile_timeout_sec}
            onChange={(n) => setB({ compile_timeout_sec: n })}
          />
          <NumField
            label="Smoke Test Timeout (sec)"
            value={settings.builder.smoke_test_timeout_sec}
            onChange={(n) => setB({ smoke_test_timeout_sec: n })}
          />
        </div>
        <div className="flex flex-wrap gap-4 text-xs text-slate-700">
          <label className="flex items-center gap-2 cursor-pointer">
            <input
              type="checkbox"
              checked={settings.builder.offline_build}
              onChange={(e) => setB({ offline_build: e.target.checked })}
              className="h-4 w-4 rounded accent-slate-900"
            />
            Offline Build (`GOPROXY=off`)
          </label>
          <label className="flex items-center gap-2 cursor-pointer">
            <input
              type="checkbox"
              checked={settings.builder.ast_security_scan}
              onChange={(e) => setB({ ast_security_scan: e.target.checked })}
              className="h-4 w-4 rounded accent-slate-900"
            />
            Go AST Import Security Scan
          </label>
          <label className="flex items-center gap-2 cursor-pointer">
            <input
              type="checkbox"
              checked={settings.builder.pre_upgrade_db_snapshot}
              onChange={(e) => setB({ pre_upgrade_db_snapshot: e.target.checked })}
              className="h-4 w-4 rounded accent-slate-900"
            />
            Auto `pg_dump` Snapshot Before Upgrade
          </label>
        </div>
        <div>
          <label className="text-xs font-semibold text-slate-700 block mb-1">
            Forbidden Go Imports (comma-separated)
          </label>
          <Input
            value={(settings.builder.forbidden_imports || []).join(", ")}
            onChange={(e) =>
              setB({
                forbidden_imports: e.target.value
                  .split(",")
                  .map((s) => s.trim())
                  .filter(Boolean),
              })
            }
            className="h-8 text-xs font-mono"
          />
        </div>
        <div>
          <label className="text-xs font-semibold text-slate-700 block mb-1">
            Custom Builder Instructions (injected into every generated Go Web App)
          </label>
          <textarea
            rows={2}
            value={settings.builder.custom_builder_instructions}
            onChange={(e) => setB({ custom_builder_instructions: e.target.value })}
            placeholder="e.g. Always include dark-mode friendly colors and export-to-CSV button..."
            className="w-full rounded-lg border border-slate-200 p-2.5 text-xs focus:border-slate-400 focus:outline-none"
          />
        </div>
      </details>

      {/* 4. Runtime, Quotas & Guardrails */}
      <details className="rounded-xl border border-slate-200 p-4 space-y-3">
        <summary className="text-sm font-semibold text-slate-900 cursor-pointer">
          4. Subprocess Runtime, Rate Limits &amp; Guardrails
        </summary>
        <div className="grid grid-cols-1 sm:grid-cols-3 gap-3 pt-2">
          <NumField
            label="Scale-to-Zero Idle (min)"
            value={settings.runtime.app_idle_timeout_min}
            onChange={(n) => setR({ app_idle_timeout_min: n })}
          />
          <div>
            <label className="text-xs font-semibold text-slate-700 block">
              App Memory Cap (`GOMEMLIMIT`)
            </label>
            <Input
              value={settings.runtime.app_mem_limit}
              onChange={(e) => setR({ app_mem_limit: e.target.value })}
              placeholder="128MiB"
              className="h-8 text-xs font-mono mt-1"
            />
          </div>
          <NumField
            label="App PG Max Conns"
            value={settings.runtime.app_pg_max_conns}
            onChange={(n) => setR({ app_pg_max_conns: n })}
          />
          <NumField
            label="Max Blob Size (MB)"
            value={settings.runtime.max_blob_mb}
            onChange={(n) => setR({ max_blob_mb: n })}
          />
          <NumField
            label="Circuit Breaker Crashes"
            value={settings.runtime.circuit_breaker_threshold}
            onChange={(n) => setR({ circuit_breaker_threshold: n })}
          />
          <NumField
            label="Circuit Window (sec)"
            value={settings.runtime.circuit_breaker_window_sec}
            onChange={(n) => setR({ circuit_breaker_window_sec: n })}
          />
          <NumField
            label="App AI RPC Limit (/min)"
            value={settings.runtime.ai_rpc_rate_limit_per_min}
            onChange={(n) => setR({ ai_rpc_rate_limit_per_min: n })}
          />
          <NumField
            label="App Notify Limit (/min)"
            value={settings.runtime.notify_rate_limit_per_min}
            onChange={(n) => setR({ notify_rate_limit_per_min: n })}
          />
          <NumField
            label="Cron Job Timeout (sec)"
            value={settings.runtime.cron_job_timeout_sec}
            onChange={(n) => setR({ cron_job_timeout_sec: n })}
          />
          <NumField
            label="SQL Query Timeout (sec)"
            value={settings.runtime.sql_query_timeout_sec}
            onChange={(n) => setR({ sql_query_timeout_sec: n })}
          />
          <NumField
            label="SQL Max Rows"
            value={settings.runtime.sql_max_rows}
            onChange={(n) => setR({ sql_max_rows: n })}
          />
        </div>
      </details>
    </div>
  );
}
