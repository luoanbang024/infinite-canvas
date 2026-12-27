import { test } from "node:test";
import assert from "node:assert/strict";
import {
    createHNJianyingDraft,
    deleteHNAudioAsset,
    fetchHNAudioAssetBlob,
    fetchHNAudioAssets,
    fetchHNFCPXMLBlob,
    fetchHNHandoffs,
    fetchHNRoughCutBlob,
    fetchHNSubtitlesBlob,
    isHNHandoffAspectRatio,
    isSafeHandoffId,
    uploadHNAudioAsset,
    validateAudioAssetSummary,
    validateHandoffSummary,
} from "./local-handoff";

const LOOPBACK = "http://127.0.0.1:8080";

function makeSummary(overrides: Record<string, unknown> = {}): Record<string, unknown> {
    return {
        handoffId: "ho-001",
        projectId: "proj-1",
        draftName: "Episode 1 Rough Cut",
        aspectRatio: "16:9",
        itemCount: 3,
        totalDurationSeconds: 15.5,
        durationEstimated: false,
        draftRelativePath: "handoffs/ho-001/draft",
        draftContentRelativePath: "handoffs/ho-001/draft/draft_content.json",
        draftMetaRelativePath: "handoffs/ho-001/draft/draft_meta_info.json",
        roughCutGenerated: true,
        roughCutRelativePath: "handoffs/ho-001/rough_cut.mp4",
        roughCutByteLength: 4096,
        roughCutSha256: "a".repeat(64),
        createdAt: "2026-12-27T14:00:00Z",
        ...overrides,
    };
}

function endpointResponse(url = LOOPBACK): Response {
    return new Response(JSON.stringify({ code: 0, data: { url } }), { status: 200 });
}

test("validateHandoffSummary accepts valid summaries and rejects malformed shapes", () => {
    const valid = validateHandoffSummary(makeSummary());
    assert.ok(valid);
    assert.equal(valid.handoffId, "ho-001");
    assert.equal(valid.aspectRatio, "16:9");
    assert.equal(valid.roughCutByteLength, 4096);

    const minimal = validateHandoffSummary({
        handoffId: "ho-002",
        projectId: "proj-1",
        draftName: "",
        aspectRatio: "9:16",
        itemCount: 0,
        totalDurationSeconds: 0,
        durationEstimated: true,
        draftRelativePath: "handoffs/ho-002/draft",
        draftContentRelativePath: "handoffs/ho-002/draft/draft_content.json",
        draftMetaRelativePath: "handoffs/ho-002/draft/draft_meta_info.json",
        roughCutGenerated: false,
        roughCutNote: "FFMPEG_UNAVAILABLE",
        createdAt: "2026-12-27T14:01:00Z",
    });
    assert.ok(minimal);
    assert.equal(minimal.roughCutRelativePath, undefined);
    assert.equal(minimal.roughCutByteLength, undefined);
    assert.equal(minimal.roughCutNote, "FFMPEG_UNAVAILABLE");

    assert.equal(validateHandoffSummary(null), null);
    assert.equal(validateHandoffSummary([]), null);
    assert.equal(validateHandoffSummary(makeSummary({ aspectRatio: "4:3" })), null);
    assert.equal(validateHandoffSummary(makeSummary({ itemCount: -1 })), null);
    assert.equal(validateHandoffSummary(makeSummary({ itemCount: 1.5 })), null);
    assert.equal(validateHandoffSummary(makeSummary({ totalDurationSeconds: -0.1 })), null);
    assert.equal(validateHandoffSummary(makeSummary({ totalDurationSeconds: Number.NaN })), null);
    assert.equal(validateHandoffSummary(makeSummary({ totalDurationSeconds: Number.POSITIVE_INFINITY })), null);
    assert.equal(validateHandoffSummary(makeSummary({ durationEstimated: "yes" })), null);
    assert.equal(validateHandoffSummary(makeSummary({ roughCutGenerated: 1 })), null);
    assert.equal(validateHandoffSummary(makeSummary({ roughCutByteLength: -10 })), null);
    assert.equal(validateHandoffSummary(makeSummary({ roughCutByteLength: 10.5 })), null);
    assert.equal(validateHandoffSummary(makeSummary({ roughCutSha256: 123 })), null);
    assert.equal(validateHandoffSummary(makeSummary({ roughCutNote: false })), null);
    assert.equal(validateHandoffSummary(makeSummary({ handoffId: "" })), null);
    assert.equal(validateHandoffSummary(makeSummary({ handoffId: "../bad" })), null);
    assert.equal(validateHandoffSummary(makeSummary({ handoffId: "CON" })), null);
    assert.equal(validateHandoffSummary(makeSummary({ handoffId: "bad/id" })), null);
    assert.equal(validateHandoffSummary(makeSummary({ draftRelativePath: "" })), null);

    assert.equal(isHNHandoffAspectRatio("16:9"), true);
    assert.equal(isHNHandoffAspectRatio("9:16"), true);
    assert.equal(isHNHandoffAspectRatio("1:1"), true);
    assert.equal(isHNHandoffAspectRatio("21:9"), false);

    assert.equal(isSafeHandoffId("ho-123_abc"), true);
    assert.equal(isSafeHandoffId("../bad"), false);
    assert.equal(isSafeHandoffId("CON"), false);
    assert.equal(isSafeHandoffId(""), false);
});

test("fetchHNHandoffs requests loopback endpoint with strict headers and validates response", async () => {
    const calls: string[] = [];
    const request: typeof fetch = async (input, init) => {
        const url = String(input);
        calls.push(url);
        if (url === "/api/hn/local-endpoint") {
            assert.equal(init?.credentials, "omit");
            assert.equal(init?.cache, "no-store");
            return endpointResponse();
        }
        assert.equal(url, `${LOOPBACK}/api/hn/projects/proj-1/handoffs`);
        assert.equal(init?.method, "GET");
        assert.equal(init?.credentials, "omit");
        assert.equal(init?.cache, "no-store");
        assert.equal((init?.headers as Record<string, string>)["X-HN-Local-Request"], "1");
        return new Response(
            JSON.stringify({
                code: 0,
                data: {
                    projectId: "proj-1",
                    ffmpegAvailable: true,
                    handoffs: [makeSummary()],
                },
            }),
            { status: 200 }
        );
    };

    const result = await fetchHNHandoffs({ projectId: "proj-1" }, { request });
    assert.equal(result.projectId, "proj-1");
    assert.equal(result.ffmpegAvailable, true);
    assert.equal(result.handoffs.length, 1);
    assert.equal(calls.length, 2);

    await assert.rejects(() => fetchHNHandoffs({ projectId: "../bad" }, { request }), /标识无效/);

    const badHost: typeof fetch = async () => endpointResponse("https://evil.example.com");
    await assert.rejects(() => fetchHNHandoffs({ projectId: "proj-1" }, { request: badHost }));

    const nonJSON: typeof fetch = async (input) =>
        String(input) === "/api/hn/local-endpoint" ? endpointResponse() : new Response("<html>502</html>", { status: 502 });
    await assert.rejects(() => fetchHNHandoffs({ projectId: "proj-1" }, { request: nonJSON }), /格式无效/);

    const wrongProject: typeof fetch = async (input) =>
        String(input) === "/api/hn/local-endpoint"
            ? endpointResponse()
            : new Response(
                  JSON.stringify({ code: 0, data: { projectId: "proj-1", ffmpegAvailable: false, handoffs: [makeSummary({ projectId: "other" })] } }),
                  { status: 200 }
              );
    await assert.rejects(() => fetchHNHandoffs({ projectId: "proj-1" }, { request: wrongProject }), /结构无效/);

    const badFlag: typeof fetch = async (input) =>
        String(input) === "/api/hn/local-endpoint"
            ? endpointResponse()
            : new Response(JSON.stringify({ code: 0, data: { projectId: "proj-1", ffmpegAvailable: "true", handoffs: [] } }), { status: 200 });
    await assert.rejects(() => fetchHNHandoffs({ projectId: "proj-1" }, { request: badFlag }), /结构无效/);
});

test("createHNJianyingDraft validates inputs and sends strict JSON POST", async () => {
    let capturedBody = "";
    const request: typeof fetch = async (input, init) => {
        const url = String(input);
        if (url === "/api/hn/local-endpoint") {
            return endpointResponse();
        }
        assert.equal(url, `${LOOPBACK}/api/hn/projects/proj-1/handoffs/jianying-draft`);
        assert.equal(init?.method, "POST");
        assert.equal(init?.credentials, "omit");
        assert.equal(init?.cache, "no-store");
        const headers = init?.headers as Record<string, string>;
        assert.equal(headers["X-HN-Local-Request"], "1");
        assert.equal(headers["Content-Type"], "application/json");
        capturedBody = String(init?.body ?? "");
        return new Response(JSON.stringify({ code: 0, data: makeSummary({ aspectRatio: "9:16", draftName: "My Draft" }) }), {
            status: 200,
        });
    };

    const created = await createHNJianyingDraft(
        { projectId: "proj-1", draftName: "  My Draft  ", aspectRatio: "9:16", includeRoughCut: false },
        { request }
    );
    assert.equal(created.aspectRatio, "9:16");
    assert.equal(created.draftName, "My Draft");
    assert.deepEqual(JSON.parse(capturedBody), {
        draftName: "My Draft",
        aspectRatio: "9:16",
        includeRoughCut: false,
    });

    // Defaults work when optional fields are omitted.
    await createHNJianyingDraft({ projectId: "proj-1" }, { request });
    assert.deepEqual(JSON.parse(capturedBody), {
        draftName: "",
        aspectRatio: "16:9",
        includeRoughCut: true,
    });

    // Benign ellipsis and 80 Unicode code points (including surrogate pairs) are allowed.
    const ellipsis = await createHNJianyingDraft({ projectId: "proj-1", draftName: "Episode 1..." }, { request });
    assert.ok(ellipsis);
    assert.deepEqual(JSON.parse(capturedBody), {
        draftName: "Episode 1...",
        aspectRatio: "16:9",
        includeRoughCut: true,
    });
    const maxRunes = "🎬".repeat(80);
    await createHNJianyingDraft({ projectId: "proj-1", draftName: maxRunes }, { request });
    assert.deepEqual(JSON.parse(capturedBody), {
        draftName: maxRunes,
        aspectRatio: "16:9",
        includeRoughCut: true,
    });

    await assert.rejects(() => createHNJianyingDraft({ projectId: "bad/id" }, { request }), /标识无效/);
    await assert.rejects(
        () => createHNJianyingDraft({ projectId: "proj-1", aspectRatio: "4:3" as "16:9" }, { request }),
        /画幅比例/
    );
    await assert.rejects(
        () => createHNJianyingDraft({ projectId: "proj-1", draftName: "🎬".repeat(81) }, { request }),
        /80/
    );
    for (const ch of ["<", ">", ":", '"', "/", "\\", "|", "?", "*", "\n", "\u0000"]) {
        await assert.rejects(
            () => createHNJianyingDraft({ projectId: "proj-1", draftName: `bad${ch}name` }, { request }),
            /字符/
        );
    }

    const apiErr: typeof fetch = async (input) =>
        String(input) === "/api/hn/local-endpoint"
            ? endpointResponse()
            : new Response(JSON.stringify({ code: 4001, msg: "主序列为空" }), { status: 400 });
    await assert.rejects(() => createHNJianyingDraft({ projectId: "proj-1" }, { request: apiErr }), /主序列为空/);
});

test("fetchHNRoughCutBlob validates IDs, headers, status, and video/mp4 MIME", async () => {
    const mp4Bytes = new Uint8Array([0, 0, 0, 24, 102, 116, 121, 112]);
    const request: typeof fetch = async (input, init) => {
        const url = String(input);
        if (url === "/api/hn/local-endpoint") {
            return endpointResponse();
        }
        assert.equal(url, `${LOOPBACK}/api/hn/projects/proj-1/handoffs/ho-001/rough-cut`);
        assert.equal(init?.method, "GET");
        assert.equal(init?.credentials, "omit");
        assert.equal(init?.cache, "no-store");
        assert.equal((init?.headers as Record<string, string>)["X-HN-Local-Request"], "1");
        return new Response(mp4Bytes, {
            status: 200,
            headers: { "Content-Type": "video/mp4; charset=binary" },
        });
    };

    const blob = await fetchHNRoughCutBlob({ projectId: "proj-1", handoffId: "ho-001" }, { request });
    assert.equal(blob.size, mp4Bytes.byteLength);

    await assert.rejects(() => fetchHNRoughCutBlob({ projectId: "../p", handoffId: "ho-001" }, { request }), /标识无效/);
    await assert.rejects(() => fetchHNRoughCutBlob({ projectId: "proj-1", handoffId: "../h" }, { request }), /标识无效/);
    await assert.rejects(() => fetchHNRoughCutBlob({ projectId: "proj-1", handoffId: "AUX" }, { request }), /标识无效/);

    const wrongMime: typeof fetch = async (input) =>
        String(input) === "/api/hn/local-endpoint"
            ? endpointResponse()
            : new Response("<html>err</html>", { status: 200, headers: { "Content-Type": "text/html" } });
    await assert.rejects(
        () => fetchHNRoughCutBlob({ projectId: "proj-1", handoffId: "ho-001" }, { request: wrongMime }),
        /video\/mp4|格式/
    );

    const notFound: typeof fetch = async (input) =>
        String(input) === "/api/hn/local-endpoint" ? endpointResponse() : new Response("", { status: 404 });
    await assert.rejects(
        () => fetchHNRoughCutBlob({ projectId: "proj-1", handoffId: "ho-001" }, { request: notFound }),
        /404/
    );
});

test("validateHandoffSummary validates FCPXML and fine-cut fields and fetches FCPXML/SRT/audio endpoints", async () => {
    const fineSummary = validateHandoffSummary(
        makeSummary({
            fps: 24,
            fcpxmlRelativePath: "exports/jianying-drafts/ho-001/timeline.fcpxml",
            subtitlesRelativePath: "exports/jianying-drafts/ho-001/subtitles.srt",
            fineCutApplied: true,
            transitionType: "dissolve",
            transitionDurationSeconds: 0.5,
            subtitleCount: 2,
            burnSubtitles: true,
            hasBgm: true,
            hasVoiceover: false,
        })
    );
    assert.ok(fineSummary);
    assert.equal(fineSummary.fps, 24);
    assert.equal(fineSummary.transitionType, "dissolve");
    assert.equal(fineSummary.subtitleCount, 2);
    assert.equal(fineSummary.hasBgm, true);

    assert.equal(validateHandoffSummary(makeSummary({ fps: 60 })), null);
    assert.equal(validateHandoffSummary(makeSummary({ transitionType: "starwipe" })), null);
    assert.equal(validateHandoffSummary(makeSummary({ subtitleCount: -1 })), null);

    const validAudio = validateAudioAssetSummary({
        audioId: "aud-1",
        projectId: "proj-1",
        label: "海浪 BGM",
        originalName: "ocean.wav",
        mimeType: "audio/wav",
        byteLength: 4096,
        sha256: "b".repeat(64),
        durationSeconds: 12.5,
        relativePath: "exports/audio-assets/aud-1/audio.wav",
        createdAt: "2026-12-28T06:00:00Z",
    });
    assert.ok(validAudio);
    assert.equal(validAudio.durationSeconds, 12.5);
    assert.equal(validateAudioAssetSummary({ audioId: "../bad" }), null);

    let lastPayloadRaw = "";
    const request: typeof fetch = async (input, init) => {
        const url = String(input);
        if (url === "/api/hn/local-endpoint") return endpointResponse();
        if (url.endsWith("/fcpxml")) {
            return new Response("<fcpxml version=\"1.9\"/>", {
                status: 200,
                headers: { "Content-Type": "application/xml; charset=utf-8" },
            });
        }
        if (url.endsWith("/subtitles")) {
            return new Response("1\n00:00:00,000 --> 00:00:02,000\nHello\n", {
                status: 200,
                headers: { "Content-Type": "application/x-subrip; charset=utf-8" },
            });
        }
        if (url.endsWith("/audio-assets") && init?.method === "GET") {
            return new Response(
                JSON.stringify({ code: 0, data: { projectId: "proj-1", assets: [validAudio] } }),
                { status: 200 }
            );
        }
        if (url.endsWith("/audio-assets") && init?.method === "POST") {
            return new Response(JSON.stringify({ code: 0, data: validAudio }), { status: 200 });
        }
        if (url.endsWith("/audio-assets/aud-1/content")) {
            return new Response(new Uint8Array([82, 73, 70, 70]), {
                status: 200,
                headers: { "Content-Type": "audio/wav" },
            });
        }
        if (url.endsWith("/audio-assets/aud-1") && init?.method === "DELETE") {
            return new Response(JSON.stringify({ code: 0, data: { deleted: true } }), { status: 200 });
        }
        if (url.endsWith("/jianying-draft")) {
            lastPayloadRaw = String(init?.body ?? "{}");
            return new Response(JSON.stringify({ code: 0, data: fineSummary }), { status: 200 });
        }
        throw new Error(`unexpected url ${url}`);
    };

    const xmlBlob = await fetchHNFCPXMLBlob({ projectId: "proj-1", handoffId: "ho-001" }, { request });
    assert.ok((await xmlBlob.text()).includes("fcpxml"));
    const srtBlob = await fetchHNSubtitlesBlob({ projectId: "proj-1", handoffId: "ho-001" }, { request });
    assert.ok((await srtBlob.text()).includes("Hello"));

    const audioList = await fetchHNAudioAssets({ projectId: "proj-1" }, { request });
    assert.equal(audioList.assets.length, 1);
    const uploaded = await uploadHNAudioAsset(
        { projectId: "proj-1", file: new File([new Uint8Array([1, 2, 3])], "bgm.wav", { type: "audio/wav" }), label: "BGM" },
        { request }
    );
    assert.equal(uploaded.audioId, "aud-1");
    const audBlob = await fetchHNAudioAssetBlob({ projectId: "proj-1", audioId: "aud-1" }, { request });
    assert.equal(audBlob.size, 4);
    await deleteHNAudioAsset({ projectId: "proj-1", audioId: "aud-1" }, { request });

    await createHNJianyingDraft(
        {
            projectId: "proj-1",
            fps: 24,
            clips: [{ sequenceItemId: "seq-1", trimInSeconds: 0.5, trimOutSeconds: 4.0, subtitleText: "开场" }],
            transition: { type: "dissolve", durationSeconds: 0.5 },
            burnSubtitles: true,
            audioMix: { originalVolume: 0.8, bgmAudioId: "aud-1", bgmVolume: 0.35 },
        },
        { request }
    );
    assert.ok(lastPayloadRaw.length > 0);
    const parsedPayload = JSON.parse(lastPayloadRaw) as Record<string, unknown>;
    assert.equal(parsedPayload.fps, 24);
    assert.equal(parsedPayload.burnSubtitles, true);
    assert.deepEqual(parsedPayload.transition, { type: "dissolve", durationSeconds: 0.5 });
});
