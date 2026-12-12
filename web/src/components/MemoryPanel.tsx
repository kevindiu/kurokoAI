import { useCallback, useEffect, useState } from "react";
import {
  api,
  type GlobalMemory,
  type Topic,
  type TopicMemory,
} from "@/lib/api";
import { Badge, Button, Input } from "@/components/ui/primitives";
import { Brain, Globe, Pencil, Pin, Plus, Trash2, Check, X } from "lucide-react";

export function MemoryPanel({ topic }: { topic: Topic }) {
  const [scope, setScope] = useState<"topic" | "global">("topic");
  const [topicMems, setTopicMems] = useState<TopicMemory[]>([]);
  const [globalMems, setGlobalMems] = useState<GlobalMemory[]>([]);
  const [newContent, setNewContent] = useState("");
  const [newCategory, setNewCategory] = useState("preference");
  const [newKind, setNewKind] = useState("fact");
  const [editingId, setEditingId] = useState<string | null>(null);
  const [editDraft, setEditDraft] = useState("");

  const load = useCallback(async () => {
    const [tm, gm] = await Promise.all([
      api.listTopicMemories(topic.id).catch(() => ({ memories: [] })),
      api.listGlobalMemories().catch(() => ({ memories: [] })),
    ]);
    setTopicMems(tm.memories || []);
    setGlobalMems(gm.memories || []);
  }, [topic.id]);

  useEffect(() => {
    load();
  }, [load]);

  const handleAdd = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!newContent.trim()) return;
    if (scope === "topic") {
      await api.createTopicMemory(topic.id, {
        kind: newKind,
        content: newContent.trim(),
      });
    } else {
      await api.saveGlobalMemory({
        category: newCategory,
        content: newContent.trim(),
        pinned: false,
      });
    }
    setNewContent("");
    load();
  };

  return (
    <div className="h-full overflow-y-auto p-4 space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div>
          <h3 className="text-sm font-semibold text-slate-900 flex items-center gap-1.5">
            <Brain className="h-4 w-4 text-indigo-600" /> Memory Inspector
          </h3>
          <p className="text-xs text-slate-500">
            Inspect, pin, edit, or forget what the AI remembers in this topic or globally across all topics.
          </p>
        </div>
        <div className="flex rounded-lg border border-slate-200 bg-slate-50 p-0.5 text-xs">
          <button
            onClick={() => setScope("topic")}
            className={`px-2.5 py-1 rounded-md font-medium cursor-pointer ${
              scope === "topic" ? "bg-slate-900 text-white" : "text-slate-600"
            }`}
          >
            This Topic ({topicMems.length})
          </button>
          <button
            onClick={() => setScope("global")}
            className={`px-2.5 py-1 rounded-md font-medium cursor-pointer flex items-center gap-1 ${
              scope === "global" ? "bg-slate-900 text-white" : "text-slate-600"
            }`}
          >
            <Globe className="h-3 w-3" /> Global Profile ({globalMems.length})
          </button>
        </div>
      </div>

      {/* Add Memory Form */}
      <form
        onSubmit={handleAdd}
        className="flex flex-wrap items-center gap-2 rounded-xl border border-slate-200 bg-slate-50/70 p-3"
      >
        {scope === "topic" ? (
          <select
            className="h-9 rounded-lg border border-slate-200 bg-white px-2 text-xs"
            value={newKind}
            onChange={(e) => setNewKind(e.target.value)}
          >
            <option value="fact">fact</option>
            <option value="summary">summary</option>
          </select>
        ) : (
          <select
            className="h-9 rounded-lg border border-slate-200 bg-white px-2 text-xs"
            value={newCategory}
            onChange={(e) => setNewCategory(e.target.value)}
          >
            <option value="preference">preference</option>
            <option value="profile">profile</option>
            <option value="workflow">workflow</option>
            <option value="constraint">constraint</option>
          </select>
        )}
        <Input
          className="flex-1 min-w-[180px]"
          placeholder={
            scope === "topic"
              ? "Add a topic-specific fact or rule..."
              : "Add a global preference (e.g. 'Prefer HKD & Cantonese', 'Vegetarian')..."
          }
          value={newContent}
          onChange={(e) => setNewContent(e.target.value)}
        />
        <Button type="submit" size="sm" disabled={!newContent.trim()}>
          <Plus className="h-3.5 w-3.5" /> Add
        </Button>
      </form>

      {/* Memory List */}
      {scope === "topic" ? (
        <div className="space-y-2">
          {topicMems.length === 0 ? (
            <div className="rounded-xl border border-dashed border-slate-200 p-6 text-center text-xs text-slate-400">
              No topic memories yet. The AI saves important facts automatically as you chat.
            </div>
          ) : (
            topicMems.map((m) => (
              <div
                key={m.id}
                className="rounded-xl border border-slate-200 bg-white p-3 space-y-2"
              >
                <div className="flex items-start justify-between gap-2">
                  <div className="flex items-center gap-1.5 flex-wrap">
                    <Badge>{m.kind}</Badge>
                    {m.pinned && <Badge variant="success">Pinned</Badge>}
                  </div>
                  <div className="flex items-center gap-1">
                    <button
                      onClick={async () => {
                        await api.updateTopicMemory(topic.id, m.id, { pinned: !m.pinned });
                        load();
                      }}
                      title={m.pinned ? "Unpin" : "Pin"}
                      className={`p-1 rounded hover:bg-slate-100 cursor-pointer ${
                        m.pinned ? "text-amber-500" : "text-slate-400"
                      }`}
                    >
                      <Pin className="h-3.5 w-3.5" />
                    </button>
                    <button
                      onClick={() => {
                        setEditingId(m.id);
                        setEditDraft(m.content);
                      }}
                      title="Edit"
                      className="p-1 rounded text-slate-400 hover:bg-slate-100 hover:text-slate-700 cursor-pointer"
                    >
                      <Pencil className="h-3.5 w-3.5" />
                    </button>
                    <button
                      onClick={async () => {
                        await api.deleteTopicMemory(topic.id, m.id);
                        load();
                      }}
                      title="Forget"
                      className="p-1 rounded text-slate-400 hover:bg-red-50 hover:text-red-600 cursor-pointer"
                    >
                      <Trash2 className="h-3.5 w-3.5" />
                    </button>
                  </div>
                </div>
                {editingId === m.id ? (
                  <div className="flex items-center gap-1.5">
                    <Input
                      value={editDraft}
                      onChange={(e) => setEditDraft(e.target.value)}
                      className="flex-1 h-8 text-xs"
                    />
                    <Button
                      size="sm"
                      onClick={async () => {
                        await api.updateTopicMemory(topic.id, m.id, { content: editDraft });
                        setEditingId(null);
                        load();
                      }}
                    >
                      <Check className="h-3.5 w-3.5" />
                    </Button>
                    <Button variant="ghost" size="sm" onClick={() => setEditingId(null)}>
                      <X className="h-3.5 w-3.5" />
                    </Button>
                  </div>
                ) : (
                  <p className="text-xs text-slate-700 whitespace-pre-wrap">{m.content}</p>
                )}
              </div>
            ))
          )}
        </div>
      ) : (
        <div className="space-y-2">
          {globalMems.length === 0 ? (
            <div className="rounded-xl border border-dashed border-slate-200 p-6 text-center text-xs text-slate-400">
              No global profile memories yet. Add standing preferences here so every Topic Space knows them automatically.
            </div>
          ) : (
            globalMems.map((m) => (
              <div
                key={m.id}
                className="rounded-xl border border-slate-200 bg-white p-3 space-y-2"
              >
                <div className="flex items-start justify-between gap-2">
                  <div className="flex items-center gap-1.5">
                    <Badge>{m.category}</Badge>
                    {m.pinned && <Badge variant="success">Pinned</Badge>}
                  </div>
                  <div className="flex items-center gap-1">
                    <button
                      onClick={async () => {
                        await api.saveGlobalMemory({ ...m, pinned: !m.pinned });
                        load();
                      }}
                      title={m.pinned ? "Unpin" : "Pin"}
                      className={`p-1 rounded hover:bg-slate-100 cursor-pointer ${
                        m.pinned ? "text-amber-500" : "text-slate-400"
                      }`}
                    >
                      <Pin className="h-3.5 w-3.5" />
                    </button>
                    <button
                      onClick={() => {
                        setEditingId(m.id || null);
                        setEditDraft(m.content);
                      }}
                      title="Edit"
                      className="p-1 rounded text-slate-400 hover:bg-slate-100 hover:text-slate-700 cursor-pointer"
                    >
                      <Pencil className="h-3.5 w-3.5" />
                    </button>
                    <button
                      onClick={async () => {
                        if (m.id) {
                          await api.deleteGlobalMemory(m.id);
                          load();
                        }
                      }}
                      title="Forget"
                      className="p-1 rounded text-slate-400 hover:bg-red-50 hover:text-red-600 cursor-pointer"
                    >
                      <Trash2 className="h-3.5 w-3.5" />
                    </button>
                  </div>
                </div>
                {editingId === m.id ? (
                  <div className="flex items-center gap-1.5">
                    <Input
                      value={editDraft}
                      onChange={(e) => setEditDraft(e.target.value)}
                      className="flex-1 h-8 text-xs"
                    />
                    <Button
                      size="sm"
                      onClick={async () => {
                        await api.saveGlobalMemory({ ...m, content: editDraft });
                        setEditingId(null);
                        load();
                      }}
                    >
                      <Check className="h-3.5 w-3.5" />
                    </Button>
                    <Button variant="ghost" size="sm" onClick={() => setEditingId(null)}>
                      <X className="h-3.5 w-3.5" />
                    </Button>
                  </div>
                ) : (
                  <p className="text-xs text-slate-700 whitespace-pre-wrap">{m.content}</p>
                )}
              </div>
            ))
          )}
        </div>
      )}
    </div>
  );
}
