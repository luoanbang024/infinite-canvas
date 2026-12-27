import { test } from "node:test";
import assert from "node:assert/strict";
import { renderToStaticMarkup } from "react-dom/server";
import { HNWorkbenchOverviewPanel } from "./canvas-hn-workbench-drawer";

test("HNWorkbenchOverviewPanel renders empty state and populated multi-shot snapshot safely", () => {
    const emptyHtml = renderToStaticMarkup(
        <HNWorkbenchOverviewPanel
            hnProjectId="canvas-empty-1"
            snapshot={{
                projectId: "canvas-empty-1",
                exists: false,
                shots: [],
                generations: [],
                taskBindings: [],
                results: [],
                candidates: [],
                mainSequence: [],
                references: [],
            }}
            loading={false}
            error={null}
            selectedGenerationId={null}
            onRefresh={() => {}}
            onSelectGeneration={() => {}}
        />
    );
    assert.ok(emptyHtml.includes("刷新项目快照"));
    assert.ok(emptyHtml.includes("本地准备"));

    const populatedHtml = renderToStaticMarkup(
        <HNWorkbenchOverviewPanel
            hnProjectId="canvas-film-1"
            snapshot={{
                projectId: "canvas-film-1",
                exists: true,
                shots: [{ id: "shot-1", label: "Shot 1", sourceNodeId: "vid-1", selectedCandidateId: "cand-1", createdAt: "2026-12-19T14:00:00Z", updatedAt: "2026-12-19T14:00:00Z" }],
                generations: [
                    {
                        id: "gen-000000000001",
                        nodeId: "vid-1",
                        shotId: "shot-1",
                        promptPreview: "Dawn over pine forest",
                        model: "gemini-omni-1.2-flash",
                        status: "SUBMITTED",
                        submissionState: "SUBMITTED",
                        frozen: true,
                        frozenHash: "a".repeat(64),
                        referenceCount: 2,
                        createdAt: "2026-12-19T14:00:00Z",
                        updatedAt: "2026-12-19T14:00:00Z",
                    },
                ],
                taskBindings: [],
                results: [
                    {
                        id: "res-1",
                        generationId: "gen-000000000001",
                        resultKind: "video",
                        status: "ARCHIVED",
                        sha256: "c".repeat(64),
                        byteLength: 8192,
                        mimeType: "video/mp4",
                        duration: 5.5,
                        createdAt: "2026-12-19T14:01:00Z",
                    },
                ],
                candidates: [{ id: "cand-1", shotId: "shot-1", generationId: "gen-000000000001", resultId: "res-1", availabilityStatus: "ARCHIVED", selected: true, createdAt: "2026-12-19T14:02:00Z" }],
                mainSequence: [{ id: "seq-1", sequenceId: "main", orderIndex: 0, shotId: "shot-1", candidateId: "cand-1", resultId: "res-1", createdAt: "2026-12-19T14:03:00Z", updatedAt: "2026-12-19T14:03:00Z" }],
                references: [],
            }}
            loading={false}
            error={null}
            selectedGenerationId="gen-000000000001"
            onRefresh={() => {}}
            onSelectGeneration={() => {}}
        />
    );
    assert.ok(populatedHtml.includes("Dawn over pine forest"));
    assert.ok(populatedHtml.includes("gemini-omni-1.2-flash"));
    assert.ok(populatedHtml.includes("已归档"));
    assert.ok(populatedHtml.includes("主序列总时长"));
    assert.ok(populatedHtml.includes("5.5s"));
    assert.ok(populatedHtml.includes('data-hn-shot-compare="1"'));
    assert.ok(populatedHtml.includes("c".repeat(12)));
    assert.ok(populatedHtml.includes('data-hn-provider-panel="google"'));
    assert.equal(/apiKey|Authorization|ya29\.|sk-/.test(populatedHtml), false);

    // When panelActive is false (hidden drawer), CanvasHNGoogleGenerateSection is not mounted.
    const hiddenHtml = renderToStaticMarkup(
        <HNWorkbenchOverviewPanel
            hnProjectId="canvas-film-1"
            snapshot={{
                projectId: "canvas-film-1",
                exists: true,
                shots: [],
                generations: [
                    {
                        id: "gen-000000000001",
                        promptPreview: "Dawn over pine forest",
                        status: "PREPARED",
                        submissionState: "PREPARED",
                        frozen: true,
                        referenceCount: 0,
                        createdAt: "2026-12-19T14:00:00Z",
                        updatedAt: "2026-12-19T14:00:00Z",
                    },
                ],
                taskBindings: [],
                results: [],
                candidates: [],
                mainSequence: [],
                references: [],
            }}
            loading={false}
            error={null}
            selectedGenerationId="gen-000000000001"
            onRefresh={() => {}}
            onSelectGeneration={() => {}}
            panelActive={false}
        />
    );
    assert.equal(hiddenHtml.includes('data-hn-provider-panel="google"'), false);
});
