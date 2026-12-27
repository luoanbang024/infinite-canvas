import { test } from "node:test";
import assert from "node:assert/strict";
import { renderToStaticMarkup } from "react-dom/server";
import type { HNWorkbenchSnapshot } from "@/services/hn/local-workbench";
import {
    buildMainSequencePlaylist,
    HNJianyingDraftPanel,
    HNMainSequencePlaylistPlayer,
} from "./canvas-hn-sequence-preview";
import { DEFAULT_FINE_CUT_STATE, estimateFineCutTimeline } from "./canvas-hn-fine-cut-editor";

function makeSnapshot(): HNWorkbenchSnapshot {
    return {
        projectId: "proj-1",
        exists: true,
        shots: [
            { id: "shot-1", label: "开场远景", createdAt: "2026-12-27T10:00:00Z", updatedAt: "2026-12-27T10:00:00Z" },
            { id: "shot-2", label: "主角特写", createdAt: "2026-12-27T10:01:00Z", updatedAt: "2026-12-27T10:01:00Z" },
            { id: "shot-3", label: "未归档镜头", createdAt: "2026-12-27T10:02:00Z", updatedAt: "2026-12-27T10:02:00Z" },
        ],
        generations: [],
        taskBindings: [],
        results: [
            {
                id: "res-1",
                generationId: "gen-1",
                resultKind: "video",
                status: "ARCHIVED",
                byteLength: 1024,
                duration: 4.5,
                createdAt: "2026-12-27T10:00:10Z",
            },
            {
                id: "res-2",
                generationId: "gen-2",
                resultKind: "video",
                status: "ARCHIVED",
                byteLength: 2048,
                duration: 6,
                createdAt: "2026-12-27T10:01:10Z",
            },
            {
                id: "res-3",
                generationId: "gen-3",
                resultKind: "video",
                status: "PENDING",
                byteLength: 0,
                createdAt: "2026-12-27T10:02:10Z",
            },
        ],
        candidates: [],
        mainSequence: [
            {
                id: "seq-2",
                sequenceId: "main",
                orderIndex: 1,
                shotId: "shot-2",
                candidateId: "cand-2",
                resultId: "res-2",
                createdAt: "2026-12-27T10:01:20Z",
                updatedAt: "2026-12-27T10:01:20Z",
            },
            {
                id: "seq-3",
                sequenceId: "main",
                orderIndex: 2,
                shotId: "shot-3",
                candidateId: "cand-3",
                resultId: "res-3",
                createdAt: "2026-12-27T10:02:20Z",
                updatedAt: "2026-12-27T10:02:20Z",
            },
            {
                id: "seq-1",
                sequenceId: "main",
                orderIndex: 0,
                shotId: "shot-1",
                candidateId: "cand-1",
                resultId: "res-1",
                createdAt: "2026-12-27T10:00:20Z",
                updatedAt: "2026-12-27T10:00:20Z",
            },
        ],
        references: [],
    };
}

test("buildMainSequencePlaylist orders by orderIndex without mutating input and filters to ARCHIVED results", () => {
    assert.deepEqual(buildMainSequencePlaylist(null), []);

    const snap = makeSnapshot();
    const originalOrder = snap.mainSequence.map((item) => item.id);
    const playlist = buildMainSequencePlaylist(snap);

    assert.deepEqual(
        snap.mainSequence.map((item) => item.id),
        originalOrder
    );
    assert.deepEqual(playlist, [
        {
            sequenceItemId: "seq-1",
            orderIndex: 0,
            shotId: "shot-1",
            shotLabel: "开场远景",
            resultId: "res-1",
            durationSeconds: 4.5,
        },
        {
            sequenceItemId: "seq-2",
            orderIndex: 1,
            shotId: "shot-2",
            shotLabel: "主角特写",
            resultId: "res-2",
            durationSeconds: 6,
        },
    ]);

    // Missing or invalid durations become null while keeping playable item.
    snap.results[0].duration = undefined;
    snap.shots = [];
    const fallback = buildMainSequencePlaylist(snap);
    assert.equal(fallback[0].durationSeconds, null);
    assert.equal(fallback[0].shotLabel, "shot-1");
});

test("HNMainSequencePlaylistPlayer renders empty and populated SSR states without implicit media fetches", () => {
    let fetchCalls = 0;
    const trackingFetch: typeof fetch = async () => {
        fetchCalls++;
        throw new Error("should not fetch during SSR render");
    };

    const emptyHtml = renderToStaticMarkup(
        <HNMainSequencePlaylistPlayer hnProjectId="proj-1" snapshot={null} panelActive={true} request={trackingFetch} />
    );
    assert.ok(emptyHtml.includes('data-hn-sequence-player="1"'));
    assert.ok(emptyHtml.includes("0 镜可播"));
    assert.equal(emptyHtml.includes("<video"), false);

    const populatedHtml = renderToStaticMarkup(
        <HNMainSequencePlaylistPlayer
            hnProjectId="proj-1"
            snapshot={makeSnapshot()}
            panelActive={true}
            request={trackingFetch}
        />
    );
    assert.ok(populatedHtml.includes("2 镜可播"));
    assert.ok(populatedHtml.includes("加载整片顺序连播"));
    assert.ok(populatedHtml.includes("镜1"));
    assert.ok(populatedHtml.includes("镜2"));
    assert.equal(populatedHtml.includes("镜3"), false);
    assert.equal(populatedHtml.includes("<video"), false);
    assert.equal(fetchCalls, 0);
});

test("HNJianyingDraftPanel renders controls safely in SSR with zero implicit POSTs", () => {
    let fetchCalls = 0;
    const trackingFetch: typeof fetch = async () => {
        fetchCalls++;
        throw new Error("should not fetch during SSR render");
    };

    const emptySeqHtml = renderToStaticMarkup(
        <HNJianyingDraftPanel
            hnProjectId="proj-1"
            mainSequenceCount={0}
            panelActive={true}
            request={trackingFetch}
        />
    );
    assert.ok(emptySeqHtml.includes('data-hn-jianying-panel="1"'));
    assert.ok(emptySeqHtml.includes('data-hn-fine-cut-editor="1"'));
    assert.ok(emptySeqHtml.includes("达芬奇 FCPXML 1.9"));
    assert.ok(emptySeqHtml.includes("同时用本机 FFmpeg 生成粗剪/精剪成片 MP4"));
    assert.ok(emptySeqHtml.includes("一键生成精剪与达芬奇交接包"));
    assert.ok(emptySeqHtml.includes("当前主序列为空"));
    assert.ok(emptySeqHtml.includes("disabled"));

    const readyHtml = renderToStaticMarkup(
        <HNJianyingDraftPanel
            hnProjectId="proj-1"
            mainSequenceCount={2}
            snapshot={makeSnapshot()}
            panelActive={true}
            request={trackingFetch}
        />
    );
    assert.ok(readyHtml.includes("16:9"));
    assert.ok(readyHtml.includes("开场远景"));
    assert.ok(readyHtml.includes("主角特写"));
    assert.equal(readyHtml.includes("当前主序列为空"), false);
    assert.equal(fetchCalls, 0);
});

test("estimateFineCutTimeline calculates trims, transition overlaps, and validation errors", () => {
    const playlist = buildMainSequencePlaylist(makeSnapshot());
    const valid = estimateFineCutTimeline(playlist, {
        ...DEFAULT_FINE_CUT_STATE,
        transitionType: "dissolve",
        transitionDuration: 0.5,
        clipDrafts: {
            "seq-1": { trimIn: 0.5, trimOut: 4.0, subtitleText: "开场字幕" },
            "seq-2": { subtitleText: "第二镜字幕" },
        },
        bgmAudioId: "aud-1",
    });
    assert.equal(valid.validationError, null);
    // 3.5 + 6.0 - 0.5 = 9.0
    assert.equal(valid.totalDurationSeconds, 9);
    assert.equal(valid.subtitleCount, 2);
    assert.equal(valid.clipEditsPayload.length, 2);
    assert.deepEqual(valid.transitionPayload, { type: "dissolve", durationSeconds: 0.5 });
    assert.equal(valid.audioMixPayload?.bgmAudioId, "aud-1");

    const invalidTrim = estimateFineCutTimeline(playlist, {
        ...DEFAULT_FINE_CUT_STATE,
        clipDrafts: { "seq-1": { trimIn: 4.4, trimOut: 4.5 } },
    });
    assert.ok(invalidTrim.validationError?.includes("0.2s"));

    const invalidTrans = estimateFineCutTimeline(playlist, {
        ...DEFAULT_FINE_CUT_STATE,
        transitionType: "fade",
        transitionDuration: 1.5,
        clipDrafts: { "seq-1": { trimIn: 0, trimOut: 2.0 } },
    });
    assert.ok(invalidTrans.validationError?.includes("40%"));

    const invalidVoOffset = estimateFineCutTimeline(playlist, {
        ...DEFAULT_FINE_CUT_STATE,
        voiceoverAudioId: "aud-vo",
        voiceoverOffsetSeconds: 12,
    });
    assert.ok(invalidVoOffset.validationError?.includes("总时长"));
});
