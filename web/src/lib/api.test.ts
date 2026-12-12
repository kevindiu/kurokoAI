import { afterEach, describe, it, mock } from "node:test";
import assert from "node:assert/strict";
import { api, streamAGUIChat, type AGUIEvent } from "./api.ts";

describe("api client", () => {
  afterEach(() => {
    mock.restoreAll();
  });

  it("attaches X-Kuroko-Client: shell header and parses JSON responses", async () => {
    const fetchMock = mock.method(globalThis, "fetch", async () =>
      new Response(JSON.stringify({ password_enabled: true, authenticated: false }), {
        status: 200,
        headers: { "Content-Type": "application/json" },
      })
    );

    const res = await api.authStatus();
    assert.deepEqual(res, { password_enabled: true, authenticated: false });
    assert.equal(fetchMock.mock.callCount(), 1);
    const [url, init] = fetchMock.mock.calls[0].arguments as [string, RequestInit];
    assert.equal(url, "/api/auth/status");
    assert.equal((init.headers as Record<string, string>)["X-Kuroko-Client"], "shell");
  });

  it("throws server error message on non-2xx responses", async () => {
    mock.method(globalThis, "fetch", async () =>
      new Response(JSON.stringify({ error: "incorrect password" }), {
        status: 401,
        headers: { "Content-Type": "application/json" },
      })
    );

    await assert.rejects(() => api.login("bad"), /incorrect password/);
  });

  it("builds archived query flag for listTopics", async () => {
    const fetchMock = mock.method(globalThis, "fetch", async () =>
      new Response(JSON.stringify({ topics: [] }), { status: 200 })
    );

    await api.listTopics(true);
    assert.equal(fetchMock.mock.calls[0].arguments[0], "/api/topics?archived=true");
  });
});

describe("streamAGUIChat SSE parser", () => {
  afterEach(() => {
    mock.restoreAll();
  });

  it("parses chunked multi-frame SSE events and ignores malformed frames", async () => {
    const encoder = new TextEncoder();
    const chunks = [
      'data: {"type":"topic_routed","payload":{"slug":"tokyo"}}\n\n',
      'data: {"type":"text_delta","pay',
      'load":{"delta":"Hello "}}\n\ndata: {broken json}\n\ndata: {"type":"done","payload":{}}\n\n',
    ];
    let idx = 0;
    const stream = new ReadableStream<Uint8Array>({
      pull(controller) {
        if (idx < chunks.length) {
          controller.enqueue(encoder.encode(chunks[idx++]));
        } else {
          controller.close();
        }
      },
    });

    mock.method(globalThis, "fetch", async () =>
      new Response(stream, {
        status: 200,
        headers: { "Content-Type": "text/event-stream" },
      })
    );

    const events: AGUIEvent[] = [];
    await streamAGUIChat({ message: "Plan Tokyo trip" }, (ev) => events.push(ev));

    assert.deepEqual(events, [
      { type: "topic_routed", payload: { slug: "tokyo" } },
      { type: "text_delta", payload: { delta: "Hello " } },
      { type: "done", payload: {} },
    ]);
  });

  it("throws error when SSE endpoint returns non-OK HTTP status", async () => {
    mock.method(globalThis, "fetch", async () =>
      new Response(JSON.stringify({ error: "authentication required" }), { status: 401 })
    );

    await assert.rejects(
      () => streamAGUIChat({ message: "hi" }, () => {}),
      /authentication required/
    );
  });

  it("parses reasoning_delta, subagent_start, subagent_end and forwards regenerate/edit flags", async () => {
    const encoder = new TextEncoder();
    const sse = [
      'data: {"type":"reasoning_delta","payload":{"delta":"thinking..."}}\n\n',
      'data: {"type":"subagent_start","payload":{"id":"a1","role":"Researcher"}}\n\n',
      'data: {"type":"subagent_end","payload":{"id":"a1","role":"Researcher","status":"done"}}\n\n',
      'data: {"type":"done","payload":{}}\n\n',
    ].join("");

    const fetchMock = mock.method(globalThis, "fetch", async () =>
      new Response(
        new ReadableStream<Uint8Array>({
          start(controller) {
            controller.enqueue(encoder.encode(sse));
            controller.close();
          },
        }),
        { status: 200, headers: { "Content-Type": "text/event-stream" } }
      )
    );

    const events: AGUIEvent[] = [];
    const ac = new AbortController();
    await streamAGUIChat(
      { topic_id: "t1", message: "", regenerate: true },
      (ev) => events.push(ev),
      ac.signal
    );

    assert.equal(events.length, 4);
    assert.equal(events[0].type, "reasoning_delta");
    assert.equal(events[1].type, "subagent_start");
    assert.equal(events[2].type, "subagent_end");
    const [, init] = fetchMock.mock.calls[0].arguments as [string, RequestInit];
    assert.equal(init.signal, ac.signal);
    assert.match(String(init.body), /"regenerate":true/);
  });
});
