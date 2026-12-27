import { test } from "node:test";
import assert from "node:assert/strict";
import { renderToStaticMarkup } from "react-dom/server";
import type { HNWorkbenchSnapshot } from "@/services/hn/local-workbench";
import {
    computeMainSequenceDuration,
    formatHNDuration,
    groupShotTakes,
    HNArchivedVideoPreview,
    HNShotTakeComparePanel,
    promoteTakeToMainSequence,
} from "./canvas-hn-workbench-media";

function makeSnapshot(): HNWorkbenchSnapshot {
    return {
        projectId: "proj-1",
        exists: true,
        shots: [
            {
                id: "shot-1",
                label: "开场远景",
                sourceNodeId: "vid-1",
                selectedCandidateId: "cand-1",
                createdAt: "2026-12-20T01:00:00Z",
                updatedAt: "2026-12-20T01:00:00Z",
            },
        ],
        generations: [
            {
                id: "gen-1",
                shotId: "shot-1",
                promptPreview: "Sunrise",
                status: "ARCHIVED",
                submissionState: "SUBMITTED",
                frozen: true,
                referenceCount: 0,
                createdAt: "2026-12-20T01:00:00Z",
                updatedAt: "2026-12-20T01:00:00Z",
            },
            {
                id: "gen-2",
                shotId: "shot-1",
                promptPreview: "Sunrise v2",
                status: "ARCHIVED",
                submissionState: "SUBMITTED",
                frozen: true,
                referenceCount: 1,
                createdAt: "2026-12-20T01:01:00Z",
                updatedAt: "2026-12-20T01:01:00Z",
            },
        ],
        taskBindings: [],
        results: [
            {
                id: "res-1",
                generationId: "gen-1",
                resultKind: "video",
                status: "ARCHIVED",
                sha256: "a".repeat(64),
                byteLength: 1024,
                mimeType: "video/mp4",
                duration: 5,
                createdAt: "2026-12-20T01:02:00Z",
            },
            {
                id: "res-2",
                generationId: "gen-2",
                resultKind: "video",
                status: "ARCHIVED",
                sha256: "b".repeat(64),
                byteLength: 2048,
                mimeType: "video/mp4",
                duration: 7.5,
                createdAt: "2026-12-20T01:03:00Z",
            },
        ],
        candidates: [
            {
                id: "cand-1",
                shotId: "shot-1",
                generationId: "gen-1",
                resultId: "res-1",
                label: "Take 1",
                availabilityStatus: "ARCHIVED",
                selected: true,
                createdAt: "2026-12-20T01:04:00Z",
            },
        ],
        mainSequence: [
            {
                id: "seq-1",
                sequenceId: "main",
                orderIndex: 0,
                shotId: "shot-1",
                candidateId: "cand-1",
                resultId: "res-1",
                createdAt: "2026-12-20T01:05:00Z",
                updatedAt: "2026-12-20T01:05:00Z",
            },
        ],
        references: [],
    };
}

test("formatHNDuration and computeMainSequenceDuration handle edge cases", () => {
    assert.equal(formatHNDuration(undefined), "—");
    assert.equal(formatHNDuration(null), "—");
    assert.equal(formatHNDuration(Number.NaN), "—");
    assert.equal(formatHNDuration(0), "—");
    assert.equal(formatHNDuration(-2), "—");
    assert.equal(formatHNDuration(5), "5.0s");
    assert.equal(formatHNDuration(12.34), "12.3s");
    assert.equal(formatHNDuration(59.94), "59.9s");
    assert.equal(formatHNDuration(59.96), "1m 0s");
    assert.equal(formatHNDuration(72), "1m 12s");

    const snap = makeSnapshot();
    assert.equal(computeMainSequenceDuration(snap), 5);
    assert.equal(computeMainSequenceDuration(null), null);
    assert.equal(
        computeMainSequenceDuration({
            ...snap,
            results: snap.results.map((r) => (r.id === "res-1" ? { ...r, duration: undefined } : r)),
        }),
        null
    );
});

test("groupShotTakes groups multi-take archived results accurately", () => {
    const groups = groupShotTakes(makeSnapshot());
    assert.equal(groups.length, 1);
    assert.equal(groups[0].shotLabel, "开场远景");
    assert.equal(groups[0].takes.length, 2);
    assert.equal(groups[0].takes[0].isSelected, true);
    assert.equal(groups[0].takes[0].inMainSequence, true);
    assert.equal(groups[0].takes[1].isSelected, false);
    assert.equal(groups[0].takes[1].inMainSequence, false);
});

test("promoteTakeToMainSequence skips steps already satisfied in snapshot", async () => {
    const snap = makeSnapshot();
    const calls: string[] = [];

    // Already candidate + selected + in mainSequence -> 0 calls
    const resNoop = await promoteTakeToMainSequence(
        { hnProjectId: "proj-1", shotId: "shot-1", resultId: "res-1", snapshot: snap, mode: "select-and-add" },
        {
            ensureCandidate: async () => {
                calls.push("ensure");
                throw new Error("should not run");
            },
            selectCandidate: async () => {
                calls.push("select");
                throw new Error("should not run");
            },
            addSequenceItem: async () => {
                calls.push("add");
                throw new Error("should not run");
            },
        }
    );
    assert.deepEqual(calls, []);
    assert.equal(resNoop.ensured, false);
    assert.equal(resNoop.selected, false);
    assert.equal(resNoop.added, false);

    // New Take res-2 -> ensure + select + add
    const promoteCalls: string[] = [];
    const resAll = await promoteTakeToMainSequence(
        { hnProjectId: "proj-1", shotId: "shot-1", resultId: "res-2", snapshot: snap, mode: "select-and-add", candidateLabel: "Take 2" },
        {
            ensureCandidate: async (i) => {
                promoteCalls.push(`ensure:${i.resultId}`);
                return {
                    candidateId: "cand-2",
                    projectId: i.projectId,
                    shotId: i.shotId,
                    generationId: "gen-2",
                    resultId: i.resultId,
                    label: i.label ?? "",
                    availabilityStatus: "ARCHIVED",
                    createdAt: "2026-12-20T01:06:00Z",
                    updatedAt: "2026-12-20T01:06:00Z",
                };
            },
            selectCandidate: async (i) => {
                promoteCalls.push(`select:${i.candidateId}`);
                return { shotId: i.shotId, selectedCandidateId: i.candidateId };
            },
            addSequenceItem: async (i) => {
                promoteCalls.push(`add:${i.candidate.candidateId}`);
                return {
                    sequenceItemId: "seq-2",
                    projectId: i.projectId,
                    sequenceId: i.sequenceId,
                    orderIndex: 1,
                    shotId: i.candidate.shotId,
                    candidateId: i.candidate.candidateId,
                    resultId: i.candidate.resultId,
                    createdAt: "2026-12-20T01:07:00Z",
                    updatedAt: "2026-12-20T01:07:00Z",
                };
            },
        }
    );
    assert.deepEqual(promoteCalls, ["ensure:res-2", "select:cand-2", "add:cand-2"]);
    assert.equal(resAll.ensured, true);
    assert.equal(resAll.selected, true);
    assert.equal(resAll.added, true);

    // Upfront validation rejects missing shotId, missing resultId, and non-ARCHIVED results without calling mutations.
    await assert.rejects(
        () =>
            promoteTakeToMainSequence(
                { hnProjectId: "proj-1", shotId: "missing-shot", resultId: "res-2", snapshot: snap, mode: "select-and-add" },
                { ensureCandidate: async () => { throw new Error("unexpected"); } }
            ),
        /镜头不存在/
    );
    await assert.rejects(
        () =>
            promoteTakeToMainSequence(
                { hnProjectId: "proj-1", shotId: "shot-1", resultId: "missing-res", snapshot: snap, mode: "select-and-add" },
                { ensureCandidate: async () => { throw new Error("unexpected"); } }
            ),
        /尚未归档/
    );
    const pendingSnap = {
        ...snap,
        results: snap.results.map((r) => (r.id === "res-2" ? { ...r, status: "PENDING" } : r)),
    };
    await assert.rejects(
        () =>
            promoteTakeToMainSequence(
                { hnProjectId: "proj-1", shotId: "shot-1", resultId: "res-2", snapshot: pendingSnap, mode: "select-and-add" },
                { ensureCandidate: async () => { throw new Error("unexpected"); } }
            ),
        /尚未归档/
    );

    // Partial failure invokes onMutated before throwing so caller refreshes UI.
    let mutatedCount = 0;
    await assert.rejects(
        () =>
            promoteTakeToMainSequence(
                { hnProjectId: "proj-1", shotId: "shot-1", resultId: "res-2", snapshot: snap, mode: "select-and-add" },
                {
                    onMutated: () => { mutatedCount++; },
                    ensureCandidate: async (i) => ({
                        candidateId: "cand-2",
                        projectId: i.projectId,
                        shotId: i.shotId,
                        generationId: "gen-2",
                        resultId: i.resultId,
                        label: "",
                        availabilityStatus: "ARCHIVED",
                        createdAt: "2026-12-20T01:06:00Z",
                        updatedAt: "2026-12-20T01:06:00Z",
                    }),
                    selectCandidate: async (i) => ({ shotId: i.shotId, selectedCandidateId: i.candidateId }),
                    addSequenceItem: async () => { throw new Error("sequence busy"); },
                }
            ),
        /sequence busy/
    );
    assert.equal(mutatedCount, 2);
});

test("SSR renders HNArchivedVideoPreview and HNShotTakeComparePanel safely", () => {
    const previewHtml = renderToStaticMarkup(
        <HNArchivedVideoPreview hnProjectId="proj-1" resultId="res-1" duration={5} autoLoad={false} />
    );
    assert.ok(previewHtml.includes("5.0s"));
    assert.ok(previewHtml.includes("加载预览"));

    const compareHtml = renderToStaticMarkup(
        <HNShotTakeComparePanel hnProjectId="proj-1" snapshot={makeSnapshot()} onChanged={() => {}} />
    );
    assert.ok(compareHtml.includes("开场远景"));
    assert.ok(compareHtml.includes("Take 1"));
    assert.ok(compareHtml.includes("Take 2"));
    assert.ok(compareHtml.includes("选用并加入主序列"));
    assert.ok(compareHtml.includes("设为当前镜头选用"));
    assert.ok(compareHtml.includes("已选用并加入"));
});
