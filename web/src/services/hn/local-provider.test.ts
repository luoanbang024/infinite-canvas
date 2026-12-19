import { test } from "node:test";
import assert from "node:assert/strict";
import {
    fetchHNGenerationExecution,
    fetchHNProviderStatus,
    HN_GOOGLE_PROVIDER_IDENTITY,
    pollAndArchiveHNTask,
    submitHNGeneration,
} from "./local-provider";

function mockRequest(routes: Record<string, { status?: number; body: unknown; rawText?: string }>) {
    const calls: { url: string; method: string; headers: HeadersInit | undefined; body?: string }[] = [];
    const request: typeof fetch = async (input, init) => {
        const url = String(input);
        const method = init?.method || "GET";
        calls.push({ url, method, headers: init?.headers, body: typeof init?.body === "string" ? init.body : undefined });
        if (url === "/api/hn/local-endpoint") {
            return new Response(JSON.stringify({ code: 0, data: { url: "http://127.0.0.1:8080" } }), { status: 200 });
        }
        const key = `${method} ${url}`;
        const hit = routes[key];
        if (!hit) {
            return new Response(JSON.stringify({ code: 1, msg: `unexpected ${key}` }), { status: 404 });
        }
        if (hit.rawText !== undefined) {
            return new Response(hit.rawText, { status: hit.status ?? 200 });
        }
        return new Response(JSON.stringify(hit.body), { status: hit.status ?? 200 });
    };
    return { request, calls };
}

test("local-provider client executes status, submit, poll-archive, and execution read with strict local header", async () => {
    const projectId = "canvas-proj-1";
    const generationId = "gen-001";
    const bindingId = "bind-001";
    const { request, calls } = mockRequest({
        "GET http://127.0.0.1:8080/api/hn/providers/status": {
            body: {
                code: 0,
                data: {
                    projectsRootConfigured: true,
                    providers: [
                        {
                            providerIdentity: HN_GOOGLE_PROVIDER_IDENTITY,
                            configured: true,
                            authMode: "adc",
                            defaultModel: "gemini-omni-1.2-flash",
                            deliveryMode: "inline",
                            projectBound: true,
                            bucketBound: false,
                        },
                    ],
                },
            },
        },
        [`POST http://127.0.0.1:8080/api/hn/projects/${projectId}/generations/${generationId}/submit`]: {
            body: {
                code: 0,
                data: {
                    id: bindingId,
                    projectId,
                    generationId,
                    providerTaskId: "interaction_001",
                    providerIdentity: HN_GOOGLE_PROVIDER_IDENTITY,
                    bindingState: "BOUND",
                    createdAt: "2026-12-19T14:00:00Z",
                    updatedAt: "2026-12-19T14:00:00Z",
                },
            },
        },
        [`POST http://127.0.0.1:8080/api/hn/projects/${projectId}/task-bindings/${bindingId}/poll-archive`]: {
            body: {
                code: 0,
                data: {
                    taskBindingId: bindingId,
                    generationId,
                    providerIdentity: HN_GOOGLE_PROVIDER_IDENTITY,
                    providerTaskId: "interaction_001",
                    state: "succeeded",
                    terminal: true,
                    polledAt: "2026-12-19T14:00:15Z",
                    archive: {
                        resultId: "res-001",
                        generationId,
                        archiveJobId: "job-001",
                        resultStatus: "ARCHIVED",
                        archiveStatus: "ARCHIVED",
                        archivedRelativePath: "generated/gen-001/res-001/media.mp4",
                        sha256: "a".repeat(64),
                        byteLength: 1024,
                        mimeType: "video/mp4",
                    },
                },
            },
        },
        [`GET http://127.0.0.1:8080/api/hn/projects/${projectId}/generations/${generationId}/execution`]: {
            body: {
                code: 0,
                data: {
                    projectId,
                    generationId,
                    status: "SUBMITTED",
                    submissionState: "SUBMITTED",
                    frozen: true,
                    taskBindingId: bindingId,
                    providerTaskId: "interaction_001",
                    bindingState: "BOUND",
                },
            },
        },
    });

    const status = await fetchHNProviderStatus({ request });
    assert.equal(status.projectsRootConfigured, true);
    assert.equal(status.providers[0].configured, true);

    const binding = await submitHNGeneration({ projectId, generationId }, { request });
    assert.equal(binding.id, bindingId);
    assert.equal(binding.providerTaskId, "interaction_001");

    const polled = await pollAndArchiveHNTask({ projectId, taskBindingId: bindingId }, { request });
    assert.equal(polled.state, "succeeded");
    assert.equal(polled.archive?.archiveStatus, "ARCHIVED");

    const execution = await fetchHNGenerationExecution({ projectId, generationId }, { request });
    assert.equal(execution.submissionState, "SUBMITTED");

    const backendCalls = calls.filter((c) => c.url.startsWith("http://127.0.0.1:8080"));
    assert.equal(backendCalls.length, 4);
    for (const call of backendCalls) {
        assert.equal((call.headers as Record<string, string>)["X-HN-Local-Request"], "1");
    }
});

test("local-provider client rejects invalid IDs, non-loopback endpoints, non-JSON bodies, and malformed schemas", async () => {
    await assert.rejects(
        () => submitHNGeneration({ projectId: "../escape", generationId: "gen-1" }),
        /标识无效/
    );
    const badHost: typeof fetch = async () =>
        new Response(JSON.stringify({ code: 0, data: { url: "https://evil.example.com" } }), { status: 200 });
    await assert.rejects(() => fetchHNProviderStatus({ request: badHost }));

    // Non-JSON backend response is handled cleanly without uncaught SyntaxError.
    const { request: htmlReq } = mockRequest({
        "GET http://127.0.0.1:8080/api/hn/providers/status": { status: 502, body: null, rawText: "<html>502 Bad Gateway</html>" },
    });
    await assert.rejects(() => fetchHNProviderStatus({ request: htmlReq }), /响应格式无效/);

    // Missing providers array fails runtime schema validation.
    const { request: badStatusShape } = mockRequest({
        "GET http://127.0.0.1:8080/api/hn/providers/status": { body: { code: 0, data: { projectsRootConfigured: true } } },
    });
    await assert.rejects(() => fetchHNProviderStatus({ request: badStatusShape }), /状态响应结构无效/);

    // Malformed archive SHA-256 fails runtime schema validation.
    const { request: badArchiveSha } = mockRequest({
        "POST http://127.0.0.1:8080/api/hn/projects/p1/task-bindings/b1/poll-archive": {
            body: {
                code: 0,
                data: {
                    taskBindingId: "b1",
                    generationId: "g1",
                    providerIdentity: HN_GOOGLE_PROVIDER_IDENTITY,
                    providerTaskId: "interaction_1",
                    state: "succeeded",
                    terminal: true,
                    polledAt: "2026-12-19T14:00:00Z",
                    archive: {
                        resultId: "r1",
                        generationId: "g1",
                        archiveJobId: "j1",
                        resultStatus: "ARCHIVED",
                        archiveStatus: "ARCHIVED",
                        archivedRelativePath: "generated/g1/r1/media.mp4",
                        sha256: "not-a-valid-sha",
                        byteLength: 100,
                        mimeType: "video/mp4",
                    },
                },
            },
        },
    });
    await assert.rejects(() => pollAndArchiveHNTask({ projectId: "p1", taskBindingId: "b1" }, { request: badArchiveSha }), /归档回执字段校验失败/);
});
