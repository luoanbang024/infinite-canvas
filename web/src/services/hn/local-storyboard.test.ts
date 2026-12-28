import { test } from "node:test";
import assert from "node:assert/strict";
import {
    applyHNStoryboard,
    breakdownHNStoryboard,
    fetchHNStoryboardStatus,
    importHNStoryboard,
    validateStoryboardDraft,
} from "./local-storyboard";

const LOOPBACK = "http://127.0.0.1:8080";

function endpointResponse(): Response {
    return new Response(JSON.stringify({ code: 0, data: { url: LOOPBACK } }), { status: 200 });
}

function sampleDraft() {
    return {
        projectId: "proj-sb-1",
        title: "晨光海浪",
        aspectRatio: "16:9",
        styleHint: "柯达 2383 电影感",
        source: "gemini-cli",
        model: "gemini-2.5-pro",
        profile: "pro-1",
        shots: [
            {
                shotIndex: 1,
                title: "开场日出",
                visualPrompt: "金色晨光照亮海面与黑色礁石",
                cameraMotion: "缓慢推进",
                durationSeconds: 5,
                subtitleText: "晨光初现",
                referenceHints: ["礁石"],
            },
        ],
        updatedAt: "2026-12-28T12:00:00Z",
    };
}

test("validateStoryboardDraft accepts valid drafts and rejects malformed shapes", () => {
    const ok = validateStoryboardDraft(sampleDraft());
    assert.ok(ok);
    assert.equal(ok.shots[0].title, "开场日出");

    assert.equal(validateStoryboardDraft(null), null);
    assert.equal(validateStoryboardDraft({ ...sampleDraft(), shots: [] }), null);
    assert.equal(validateStoryboardDraft({ ...sampleDraft(), aspectRatio: "4:3" }), null);
    assert.equal(
        validateStoryboardDraft({
            ...sampleDraft(),
            shots: [{ shotIndex: 0, title: "x", visualPrompt: "y", durationSeconds: 5 }],
        }),
        null
    );
});

test("storyboard client executes status, breakdown, import, and apply with strict loopback headers", async () => {
    const calls: Array<{ url: string; method?: string }> = [];
    const request: typeof fetch = async (input, init) => {
        const url = String(input);
        if (url === "/api/hn/local-endpoint") return endpointResponse();
        calls.push({ url, method: init?.method });
        assert.equal((init?.headers as Record<string, string>)["X-HN-Local-Request"], "1");
        assert.equal(init?.credentials, "omit");
        assert.equal(init?.cache, "no-store");

        if (url.endsWith("/storyboard/status")) {
            return new Response(
                JSON.stringify({
                    code: 0,
                    data: {
                        projectId: "proj-sb-1",
                        aiStudio: {
                            configured: true,
                            defaultModel: "gemini-3.5-flash-lite",
                            models: ["gemini-3.5-flash-lite", "gemini-3.8-flash", "gemini-3.6-flash"],
                        },
                        cli: {
                            available: true,
                            models: ["gemini-2.5-pro", "auto"],
                            profiles: [
                                { id: "default", label: "默认账号", authenticated: false },
                                { id: "pro-1", label: "Pro 账号 1", authenticated: true },
                            ],
                        },
                        draft: sampleDraft(),
                    },
                }),
                { status: 200 }
            );
        }
        if (url.endsWith("/storyboard/breakdown") || url.endsWith("/storyboard/import")) {
            return new Response(JSON.stringify({ code: 0, data: sampleDraft() }), { status: 200 });
        }
        if (url.endsWith("/storyboard/apply")) {
            return new Response(
                JSON.stringify({
                    code: 0,
                    data: { draft: sampleDraft(), appliedCount: 1, preparedCount: 1 },
                }),
                { status: 200 }
            );
        }
        throw new Error(`unexpected url ${url}`);
    };

    const st = await fetchHNStoryboardStatus({ projectId: "proj-sb-1" }, { request });
    assert.equal(st.aiStudio.configured, true);
    assert.equal(st.cli.available, true);
    assert.equal(st.draft?.shots.length, 1);

    const bd = await breakdownHNStoryboard(
        {
            projectId: "proj-sb-1",
            provider: "ai-studio",
            scriptText: "清晨海浪拍打着古老的礁石，远方的灯塔缓缓亮起。",
            targetShotCount: 3,
            model: "gemini-3.5-flash-lite",
        },
        { request }
    );
    assert.equal(bd.title, "晨光海浪");

    const imp = await importHNStoryboard({ projectId: "proj-sb-1", rawJson: '{"shots":[]}' }, { request });
    assert.equal(imp.shots.length, 1);

    const app = await applyHNStoryboard(
        {
            projectId: "proj-sb-1",
            title: "晨光海浪",
            aspectRatio: "16:9",
            shots: bd.shots,
        },
        { request }
    );
    assert.equal(app.appliedCount, 1);
    assert.equal(app.preparedCount, 1);
    assert.equal(calls.length, 4);

    await assert.rejects(
        () => breakdownHNStoryboard({ projectId: "proj-sb-1", scriptText: "太短" }, { request }),
        /10/
    );
});
