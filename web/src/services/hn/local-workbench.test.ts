import { test } from "node:test";
import assert from "node:assert/strict";
import { fetchHNWorkbenchSnapshot } from "./local-workbench";

test("fetchHNWorkbenchSnapshot loads project overview with strict local header and validates schema", async () => {
    const projectId = "canvas-wb-1";
    const calls: string[] = [];
    const request: typeof fetch = async (input, init) => {
        const url = String(input);
        calls.push(url);
        if (url === "/api/hn/local-endpoint") {
            return new Response(JSON.stringify({ code: 0, data: { url: "http://127.0.0.1:8080" } }), { status: 200 });
        }
        assert.equal((init?.headers as Record<string, string>)["X-HN-Local-Request"], "1");
        assert.equal(init?.credentials, "omit");
        assert.equal(init?.cache, "no-store");
        return new Response(
            JSON.stringify({
                code: 0,
                data: {
                    projectId,
                    exists: true,
                    shots: [{ id: "shot-1", label: "Shot 1", sourceNodeId: "vid-1", selectedCandidateId: "cand-1", createdAt: "2026-12-19T14:00:00Z", updatedAt: "2026-12-19T14:00:00Z" }],
                    generations: [{ id: "gen-1", nodeId: "vid-1", shotId: "shot-1", promptPreview: "Sunrise", model: "gemini-omni-1.2-flash", status: "PREPARED", submissionState: "PREPARED", frozen: true, frozenHash: "a".repeat(64), referenceCount: 1, createdAt: "2026-12-19T14:00:00Z", updatedAt: "2026-12-19T14:00:00Z" }],
                    taskBindings: [],
                    results: [{ id: "res-1", generationId: "gen-1", resultKind: "video", status: "ARCHIVED", sha256: "b".repeat(64), byteLength: 2048, mimeType: "video/mp4", createdAt: "2026-12-19T14:01:00Z" }],
                    candidates: [{ id: "cand-1", shotId: "shot-1", generationId: "gen-1", resultId: "res-1", label: "Take 1", availabilityStatus: "ARCHIVED", selected: true, createdAt: "2026-12-19T14:02:00Z" }],
                    mainSequence: [{ id: "seq-1", sequenceId: "main", orderIndex: 0, shotId: "shot-1", candidateId: "cand-1", resultId: "res-1", createdAt: "2026-12-19T14:03:00Z", updatedAt: "2026-12-19T14:03:00Z" }],
                },
            }),
            { status: 200 }
        );
    };

    const snap = await fetchHNWorkbenchSnapshot({ projectId }, { request });
    assert.equal(snap.exists, true);
    assert.equal(snap.shots.length, 1);
    assert.equal(snap.mainSequence.length, 1);
    assert.equal(calls.length, 2);
});

test("fetchHNWorkbenchSnapshot rejects invalid projectId, non-loopback endpoint, and malformed responses", async () => {
    await assert.rejects(() => fetchHNWorkbenchSnapshot({ projectId: "../bad" }), /标识无效/);

    const badHost: typeof fetch = async () =>
        new Response(JSON.stringify({ code: 0, data: { url: "https://remote.example.com" } }), { status: 200 });
    await assert.rejects(() => fetchHNWorkbenchSnapshot({ projectId: "p1" }, { request: badHost }));

    const badShape: typeof fetch = async (input) => {
        if (String(input) === "/api/hn/local-endpoint") {
            return new Response(JSON.stringify({ code: 0, data: { url: "http://127.0.0.1:8080" } }), { status: 200 });
        }
        return new Response(JSON.stringify({ code: 0, data: { projectId: "p1", exists: true } }), { status: 200 });
    };
    await assert.rejects(() => fetchHNWorkbenchSnapshot({ projectId: "p1" }, { request: badShape }), /结构无效/);

    const nonJSON: typeof fetch = async (input) => {
        if (String(input) === "/api/hn/local-endpoint") {
            return new Response(JSON.stringify({ code: 0, data: { url: "http://127.0.0.1:8080" } }), { status: 200 });
        }
        return new Response("<html>502</html>", { status: 502 });
    };
    await assert.rejects(() => fetchHNWorkbenchSnapshot({ projectId: "p1" }, { request: nonJSON }), /格式无效/);

    // Malformed nested elements (null entry, missing required field, negative integer, wrong optional type) must fail validation.
    const invalidNestedCases: Array<Record<string, unknown>> = [
        { shots: [null], generations: [], taskBindings: [], results: [], candidates: [], mainSequence: [] },
        {
            shots: [],
            generations: [{ id: "g1", promptPreview: "p", status: "PREPARED", submissionState: "PREPARED", frozen: true, referenceCount: -1, createdAt: "t", updatedAt: "t" }],
            taskBindings: [],
            results: [],
            candidates: [],
            mainSequence: [],
        },
        {
            shots: [],
            generations: [{ id: "g1", promptPreview: "p", status: "PREPARED", submissionState: "PREPARED", frozen: true, frozenHash: 123, referenceCount: 0, createdAt: "t", updatedAt: "t" }],
            taskBindings: [],
            results: [],
            candidates: [],
            mainSequence: [],
        },
        {
            shots: [],
            generations: [],
            taskBindings: [],
            results: [{ id: "r1", generationId: "g1", resultKind: "video", status: "ARCHIVED", byteLength: 1.5, createdAt: "t" }],
            candidates: [],
            mainSequence: [],
        },
        {
            shots: [],
            generations: [],
            taskBindings: [],
            results: [],
            candidates: [],
            mainSequence: [{ id: "s1", sequenceId: "main", orderIndex: -1, shotId: "sh1", candidateId: "c1", resultId: "r1", createdAt: "t", updatedAt: "t" }],
        },
    ];
    for (const payload of invalidNestedCases) {
        const badNested: typeof fetch = async (input) => {
            if (String(input) === "/api/hn/local-endpoint") {
                return new Response(JSON.stringify({ code: 0, data: { url: "http://127.0.0.1:8080" } }), { status: 200 });
            }
            return new Response(JSON.stringify({ code: 0, data: { projectId: "p1", exists: true, ...payload } }), { status: 200 });
        };
        await assert.rejects(() => fetchHNWorkbenchSnapshot({ projectId: "p1" }, { request: badNested }), /结构无效/);
    }
});
