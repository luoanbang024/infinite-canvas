import { test } from "node:test";
import assert from "node:assert/strict";
import { renderToStaticMarkup } from "react-dom/server";
import type { HNWorkbenchReference } from "@/services/hn/local-workbench";
import {
    getPinnedReferenceStorageKey,
    HNProjectReferenceLibrary,
    readPinnedReferenceIds,
    sortReferencesPinnedFirst,
    writePinnedReferenceIds,
} from "./canvas-hn-reference-library";

const SAMPLE_REFS: HNWorkbenchReference[] = [
    {
        id: "refv-1",
        logicalReferenceId: "ref-scene-alley",
        kind: "image",
        mimeType: "image/png",
        byteLength: 1024,
        sha256: "1".repeat(64),
        createdAt: "2026-12-20T00:00:00Z",
    },
    {
        id: "refv-2",
        logicalReferenceId: "ref-hero-alice",
        kind: "image",
        mimeType: "image/webp",
        byteLength: 2048,
        sha256: "2".repeat(64),
        createdAt: "2026-12-20T00:01:00Z",
    },
];

test("pinned reference storage helpers persist safely and sort pinned items first", () => {
    const store = new Map<string, string>();
    const fakeStorage = {
        getItem: (key: string) => store.get(key) ?? null,
        setItem: (key: string, value: string) => {
            store.set(key, value);
        },
    };

    assert.equal(getPinnedReferenceStorageKey("proj-1"), "hn-pinned-refs:proj-1");
    assert.deepEqual(readPinnedReferenceIds("proj-1", fakeStorage), []);

    writePinnedReferenceIds("proj-1", ["ref-hero-alice", "ref-hero-alice"], fakeStorage);
    assert.deepEqual(readPinnedReferenceIds("proj-1", fakeStorage), ["ref-hero-alice"]);

    const sorted = sortReferencesPinnedFirst(SAMPLE_REFS, ["ref-hero-alice"]);
    assert.deepEqual(
        sorted.map((r) => r.logicalReferenceId),
        ["ref-hero-alice", "ref-scene-alley"]
    );

    // Corrupted JSON or throwing storage fails gracefully.
    fakeStorage.setItem(getPinnedReferenceStorageKey("proj-1"), "{bad");
    assert.deepEqual(readPinnedReferenceIds("proj-1", fakeStorage), []);
    const throwingStorage = {
        getItem: () => {
            throw new Error("denied");
        },
        setItem: () => {
            throw new Error("denied");
        },
    };
    assert.deepEqual(readPinnedReferenceIds("proj-1", throwingStorage), []);
    assert.doesNotThrow(() => writePinnedReferenceIds("proj-1", ["x"], throwingStorage));
});

test("HNProjectReferenceLibrary SSR renders empty and populated lists safely", () => {
    const emptyHtml = renderToStaticMarkup(
        <HNProjectReferenceLibrary hnProjectId="proj-1" references={[]} onRefresh={() => {}} />
    );
    assert.ok(emptyHtml.includes('data-hn-reference-library="1"'));
    assert.ok(emptyHtml.includes("上传并冻结新参考图"));

    const populatedHtml = renderToStaticMarkup(
        <HNProjectReferenceLibrary hnProjectId="proj-1" references={SAMPLE_REFS} onRefresh={() => {}} />
    );
    assert.ok(populatedHtml.includes("ref-scene-alley"));
    assert.ok(populatedHtml.includes("ref-hero-alice"));
    assert.ok(populatedHtml.includes("复制参考 ID"));
    assert.ok(populatedHtml.includes("置顶"));
});
