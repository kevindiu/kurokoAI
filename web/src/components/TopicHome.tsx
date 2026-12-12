import { useState } from "react";
import type { Topic } from "@/lib/api";
import { Badge, Button } from "@/components/ui/primitives";
import { ArrowRight, ExternalLink, Sparkles, Send } from "lucide-react";

const STARTERS = [
  {
    icon: "✈️",
    label: "Plan a 5-day Tokyo trip with a live budget & itinerary web app",
    prompt: "幫我規劃一個 5 日東京自由行行程，並整一個互動網頁 App 幫我管理每日行程同計埋預算",
  },
  {
    icon: "💰",
    label: "Build a personal monthly expense tracker with categories",
    prompt: "幫我整一個個人日常記帳 Web App，支援按分類記帳、睇今個月總支出同篩選",
  },
  {
    icon: "✅",
    label: "Create a home renovation checklist & vendor comparison tool",
    prompt: "Help me organize a home renovation checklist and create a clean web app to track tasks, rooms, and quotes.",
  },
];

export function TopicHome({
  topics,
  sending,
  onSendOmni,
  onSelectTopic,
}: {
  topics: Topic[];
  sending: boolean;
  onSendOmni: (message: string) => void;
  onSelectTopic: (id: string) => void;
}) {
  const [input, setInput] = useState("");

  const handleSubmit = (e: React.FormEvent) => {
    e.preventDefault();
    if (!input.trim() || sending) return;
    const msg = input.trim();
    setInput("");
    onSendOmni(msg);
  };

  return (
    <div className="flex-1 overflow-y-auto px-6 py-10">
      <div className="mx-auto max-w-4xl space-y-10">
        {/* Hero Omni-Chat Entry */}
        <div className="text-center space-y-3 pt-4">
          <div className="inline-flex items-center gap-1.5 rounded-full border border-slate-200 bg-white px-3.5 py-1 text-xs font-medium text-slate-600 shadow-2xs">
            <Sparkles className="h-3.5 w-3.5 text-blue-600" />
            Auto-Organized Topics & On-Demand Go Web Apps
          </div>
          <h1 className="text-3xl font-bold tracking-tight text-slate-900">
            What would you like to solve today?
          </h1>
          <p className="text-sm text-slate-500 max-w-xl mx-auto">
            Just start typing — kurokoAI automatically groups conversations by topic and builds
            a dedicated web app at <code className="font-mono text-slate-700">/apps/...</code>{" "}
            whenever an interactive UI helps.
          </p>

          <form
            onSubmit={handleSubmit}
            className="mx-auto mt-6 max-w-2xl rounded-2xl border border-slate-200 bg-white p-2 shadow-sm focus-within:border-slate-400 transition-colors"
          >
            <textarea
              rows={3}
              value={input}
              onChange={(e) => setInput(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === "Enter" && !e.shiftKey) {
                  e.preventDefault();
                  handleSubmit(e);
                }
              }}
              placeholder="Ask anything, or describe a tool you want (e.g. '幫我整個記帳網頁' / 'Plan my weekend trip')..."
              className="w-full resize-none border-0 bg-transparent px-3 py-2 text-sm text-slate-900 placeholder:text-slate-400 focus:outline-none"
            />
            <div className="flex items-center justify-between px-2 pb-1">
              <span className="text-xs text-slate-400">
                Press Enter to send · Auto-routed to the right topic
              </span>
              <Button type="submit" size="sm" disabled={!input.trim() || sending}>
                <Send className="h-3.5 w-3.5" /> Start
              </Button>
            </div>
          </form>

          {/* Starter suggestions */}
          <div className="flex flex-wrap justify-center gap-2 pt-2">
            {STARTERS.map((s) => (
              <button
                key={s.label}
                disabled={sending}
                onClick={() => onSendOmni(s.prompt)}
                className="inline-flex items-center gap-2 rounded-xl border border-slate-200 bg-white px-3.5 py-2 text-xs text-slate-700 hover:border-slate-300 hover:bg-slate-50 transition-colors cursor-pointer"
              >
                <span>{s.icon}</span>
                <span>{s.label}</span>
              </button>
            ))}
          </div>
        </div>

        {/* Visual Topic Spaces & App Cards */}
        {topics.length > 0 && (
          <div className="space-y-4">
            <div className="flex items-center justify-between">
              <h2 className="text-sm font-semibold text-slate-700 uppercase tracking-wider">
                Your Topic Spaces & Live Apps
              </h2>
              <span className="text-xs text-slate-400">{topics.length} spaces</span>
            </div>

            <div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-3 gap-4">
              {topics.map((t) => (
                <div
                  key={t.id}
                  onClick={() => onSelectTopic(t.id)}
                  className="group flex flex-col justify-between rounded-2xl border border-slate-200 bg-white p-4 shadow-2xs hover:border-slate-300 hover:shadow-md transition-all cursor-pointer"
                >
                  <div>
                    <div className="flex items-start justify-between gap-2">
                      <span className="text-2xl">{t.icon || "💬"}</span>
                      {t.app_status === "ready" ? (
                        <Badge variant="success">App Live</Badge>
                      ) : t.app_status === "building" ? (
                        <Badge variant="blue">Building...</Badge>
                      ) : null}
                    </div>
                    <h3 className="mt-3 font-semibold text-slate-900 group-hover:text-blue-600 transition-colors line-clamp-1">
                      {t.title}
                    </h3>
                    <p className="mt-1 text-xs text-slate-500 line-clamp-2 min-h-[2rem]">
                      {t.summary || "Conversation space"}
                    </p>
                  </div>

                  <div className="mt-4 flex items-center justify-between border-t border-slate-100 pt-3 text-xs text-slate-400">
                    <span>{t.message_count} messages</span>
                    <div className="flex items-center gap-2">
                      {t.app_status === "ready" && (
                        <a
                          href={`/apps/${t.slug}/`}
                          target="_blank"
                          rel="noreferrer"
                          onClick={(e) => e.stopPropagation()}
                          className="inline-flex items-center gap-1 text-blue-600 hover:underline font-medium"
                        >
                          /apps/{t.slug} <ExternalLink className="h-3 w-3" />
                        </a>
                      )}
                      <ArrowRight className="h-3.5 w-3.5 text-slate-300 group-hover:text-slate-600" />
                    </div>
                  </div>
                </div>
              ))}
            </div>
          </div>
        )}
      </div>
    </div>
  );
}
