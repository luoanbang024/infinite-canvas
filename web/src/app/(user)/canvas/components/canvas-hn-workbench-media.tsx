"use client";

import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { Button, Tag } from "antd";
import { Film, Play, Scissors, CheckCircle2, Sparkles } from "lucide-react";
import {
    addSequenceItem,
    ensureCandidate,
    selectCandidate,
    type HNCandidate,
} from "@/services/hn/local-editorial";
import { freezeLocalReferenceBlob } from "@/services/hn/local-reference";
import {
    fetchHNResultMediaBlob,
    type HNWorkbenchCandidate,
    type HNWorkbenchResult,
    type HNWorkbenchSnapshot,
} from "@/services/hn/local-workbench";
import { captureVideoFrame } from "../utils/canvas-video-frame";

export function formatHNDuration(seconds?: number | null): string {
    if (seconds === null || seconds === undefined || typeof seconds !== "number" || !Number.isFinite(seconds) || seconds <= 0) {
        return "—";
    }
    if (Math.round(seconds * 10) < 600) {
        return `${seconds.toFixed(1)}s`;
    }
    const total = Math.round(seconds);
    const minutes = Math.floor(total / 60);
    const rem = total % 60;
    return `${minutes}m ${rem}s`;
}

export function computeMainSequenceDuration(snapshot: HNWorkbenchSnapshot | null): number | null {
    if (!snapshot || snapshot.mainSequence.length === 0) return null;
    const resultById = new Map<string, HNWorkbenchResult>();
    for (const r of snapshot.results) {
        resultById.set(r.id, r);
    }
    let total = 0;
    for (const item of snapshot.mainSequence) {
        const result = resultById.get(item.resultId);
        if (!result || result.duration === undefined || !Number.isFinite(result.duration) || result.duration <= 0) {
            return null;
        }
        total += result.duration;
    }
    return total;
}

export type HNShotTakeEntry = {
    takeIndex: number;
    result: HNWorkbenchResult;
    generationId: string;
    candidate: HNWorkbenchCandidate | null;
    isSelected: boolean;
    inMainSequence: boolean;
};

export type HNShotTakeGroup = {
    shotId: string;
    shotLabel: string;
    selectedCandidateId?: string;
    takes: HNShotTakeEntry[];
};

export function groupShotTakes(snapshot: HNWorkbenchSnapshot): HNShotTakeGroup[] {
    const genShotMap = new Map<string, string>();
    for (const g of snapshot.generations) {
        if (g.shotId) genShotMap.set(g.id, g.shotId);
    }
    const resultById = new Map<string, HNWorkbenchResult>();
    for (const r of snapshot.results) {
        resultById.set(r.id, r);
    }

    const groups: HNShotTakeGroup[] = [];
    for (const shot of snapshot.shots) {
        const takeResultMap = new Map<string, HNWorkbenchResult>();
        for (const r of snapshot.results) {
            if (r.status === "ARCHIVED" && genShotMap.get(r.generationId) === shot.id) {
                takeResultMap.set(r.id, r);
            }
        }
        const candByResultId = new Map<string, HNWorkbenchCandidate>();
        for (const c of snapshot.candidates) {
            if (c.shotId === shot.id && c.availabilityStatus === "ARCHIVED") {
                candByResultId.set(c.resultId, c);
                const r = resultById.get(c.resultId);
                if (r && r.status === "ARCHIVED") {
                    takeResultMap.set(r.id, r);
                }
            }
        }
        const sortedResults = Array.from(takeResultMap.values()).sort((a, b) => a.createdAt.localeCompare(b.createdAt));
        if (sortedResults.length === 0) continue;

        const takes: HNShotTakeEntry[] = sortedResults.map((result, idx) => {
            const candidate = candByResultId.get(result.id) ?? null;
            const isSelected = Boolean(candidate && (candidate.selected || shot.selectedCandidateId === candidate.id));
            const inMainSequence = snapshot.mainSequence.some((item) => item.shotId === shot.id && item.resultId === result.id);
            return {
                takeIndex: idx + 1,
                result,
                generationId: result.generationId,
                candidate,
                isSelected,
                inMainSequence,
            };
        });
        groups.push({
            shotId: shot.id,
            shotLabel: shot.label,
            ...(shot.selectedCandidateId !== undefined ? { selectedCandidateId: shot.selectedCandidateId } : {}),
            takes,
        });
    }
    return groups;
}

export type PromoteTakeDeps = {
    ensureCandidate?: typeof ensureCandidate;
    selectCandidate?: typeof selectCandidate;
    addSequenceItem?: typeof addSequenceItem;
    request?: typeof fetch;
    onMutated?: () => void;
};

export async function promoteTakeToMainSequence(
    input: {
        hnProjectId: string;
        shotId: string;
        resultId: string;
        snapshot: HNWorkbenchSnapshot;
        mode: "select-and-add" | "select-only";
        candidateLabel?: string;
    },
    deps: PromoteTakeDeps = {}
): Promise<{ candidate: HNCandidate; ensured: boolean; selected: boolean; added: boolean }> {
    const { hnProjectId, shotId, resultId, snapshot, mode, candidateLabel = "" } = input;
    const shot = snapshot.shots.find((s) => s.id === shotId);
    if (!shot) {
        throw new Error("目标镜头不存在或已变更，请刷新快照");
    }
    const result = snapshot.results.find((r) => r.id === resultId);
    if (!result || result.status !== "ARCHIVED") {
        throw new Error("目标成片尚未归档或不存在，无法选用");
    }

    const ensureFn = deps.ensureCandidate ?? ensureCandidate;
    const selectFn = deps.selectCandidate ?? selectCandidate;
    const addFn = deps.addSequenceItem ?? addSequenceItem;
    const reqDeps = deps.request ? { request: deps.request } : {};

    const existingCand = snapshot.candidates.find(
        (c) => c.shotId === shotId && c.resultId === resultId && c.availabilityStatus === "ARCHIVED"
    );

    let candidate: HNCandidate;
    let ensured = false;
    if (existingCand) {
        candidate = {
            candidateId: existingCand.id,
            projectId: hnProjectId,
            shotId: existingCand.shotId,
            generationId: existingCand.generationId,
            resultId: existingCand.resultId,
            label: existingCand.label ?? "",
            availabilityStatus: "ARCHIVED",
            createdAt: existingCand.createdAt,
            updatedAt: existingCand.createdAt,
        };
    } else {
        candidate = await ensureFn({ projectId: hnProjectId, shotId, resultId, label: candidateLabel }, reqDeps);
        ensured = true;
        deps.onMutated?.();
    }

    const alreadySelected = Boolean(existingCand?.selected || shot.selectedCandidateId === candidate.candidateId);
    let selected = false;
    if (!alreadySelected) {
        await selectFn({ projectId: hnProjectId, shotId, candidateId: candidate.candidateId }, reqDeps);
        selected = true;
        deps.onMutated?.();
    }

    let added = false;
    if (mode === "select-and-add") {
        const alreadyInSequence = snapshot.mainSequence.some((item) => item.shotId === shotId && item.resultId === resultId);
        if (!alreadyInSequence) {
            await addFn({ projectId: hnProjectId, sequenceId: "main", candidate }, reqDeps);
            added = true;
            deps.onMutated?.();
        }
    }

    return { candidate, ensured, selected, added };
}

export function HNArchivedVideoPreview({
    hnProjectId,
    resultId,
    duration,
    request,
    onReferenceFrozen,
    autoLoad = true,
}: {
    hnProjectId: string;
    resultId: string;
    duration?: number;
    request?: typeof fetch;
    onReferenceFrozen?: () => void;
    autoLoad?: boolean;
}) {
    const [objectUrl, setObjectUrl] = useState<string | null>(null);
    const [loading, setLoading] = useState(false);
    const [error, setError] = useState<string | null>(null);
    const [capturing, setCapturing] = useState(false);
    const [captureError, setCaptureError] = useState<string | null>(null);
    const [capturedLogicalId, setCapturedLogicalId] = useState<string | null>(null);

    const seqRef = useRef(0);
    const urlRef = useRef<string | null>(null);
    const mountedRef = useRef(true);
    const captureInFlightRef = useRef(false);

    const revokeCurrentUrl = useCallback(() => {
        if (urlRef.current) {
            URL.revokeObjectURL(urlRef.current);
            urlRef.current = null;
        }
    }, []);

    useEffect(() => {
        mountedRef.current = true;
        return () => {
            mountedRef.current = false;
            seqRef.current++;
            revokeCurrentUrl();
        };
    }, [revokeCurrentUrl]);

    const loadMedia = useCallback(async () => {
        const seq = ++seqRef.current;
        setLoading(true);
        setError(null);
        setCapturedLogicalId(null);
        setCaptureError(null);
        try {
            const blob = await fetchHNResultMediaBlob({ projectId: hnProjectId, resultId }, { request });
            if (!mountedRef.current || seqRef.current !== seq) {
                return;
            }
            const nextUrl = URL.createObjectURL(blob);
            revokeCurrentUrl();
            urlRef.current = nextUrl;
            setObjectUrl(nextUrl);
        } catch (err) {
            if (!mountedRef.current || seqRef.current !== seq) return;
            revokeCurrentUrl();
            setObjectUrl(null);
            setError(err instanceof Error ? err.message : "视频预览加载失败");
        } finally {
            if (mountedRef.current && seqRef.current === seq) {
                setLoading(false);
            }
        }
    }, [hnProjectId, resultId, request, revokeCurrentUrl]);

    useEffect(() => {
        seqRef.current++;
        captureInFlightRef.current = false;
        revokeCurrentUrl();
        setObjectUrl(null);
        setError(null);
        setCapturing(false);
        setCaptureError(null);
        setCapturedLogicalId(null);
        if (autoLoad) {
            void loadMedia();
        }
    }, [hnProjectId, resultId, autoLoad, loadMedia, revokeCurrentUrl]);

    const handleCaptureLastFrame = async () => {
        if (!objectUrl || captureInFlightRef.current) return;
        const seq = seqRef.current;
        captureInFlightRef.current = true;
        setCapturing(true);
        setCaptureError(null);
        const logicalId = `tailframe-${resultId.slice(0, 64)}`;
        try {
            const frameBlob = await captureVideoFrame(objectUrl, "last", 0);
            if (!mountedRef.current || seqRef.current !== seq) return;
            const frozen = await freezeLocalReferenceBlob(
                {
                    projectId: hnProjectId,
                    logicalReferenceId: logicalId,
                    blob: frameBlob,
                    filename: `${logicalId}.png`,
                },
                { request }
            );
            if (!mountedRef.current || seqRef.current !== seq) return;
            setCapturedLogicalId(frozen.logicalReferenceId || logicalId);
            onReferenceFrozen?.();
        } catch (err) {
            if (!mountedRef.current || seqRef.current !== seq) return;
            setCaptureError(err instanceof Error ? err.message : "末帧截取并冻结失败");
        } finally {
            if (seqRef.current === seq) {
                captureInFlightRef.current = false;
                if (mountedRef.current) {
                    setCapturing(false);
                }
            }
        }
    };

    return (
        <div className="space-y-2" data-hn-video-preview={resultId}>
            {objectUrl ? (
                <>
                    <video
                        controls
                        playsInline
                        preload="metadata"
                        src={objectUrl}
                        className="w-full max-h-56 rounded bg-black object-contain"
                    />
                    <div className="flex flex-wrap items-center justify-between gap-2 text-xs">
                        <Tag className="m-0">时长 {formatHNDuration(duration)}</Tag>
                        <Button
                            size="small"
                            icon={<Scissors className="size-3.5" />}
                            loading={capturing}
                            onClick={() => void handleCaptureLastFrame()}
                        >
                            截末帧冻为下镜参考
                        </Button>
                    </div>
                </>
            ) : (
                <div className="flex flex-wrap items-center justify-between gap-2 rounded border border-dashed p-2.5 text-xs">
                    <span className="inline-flex items-center gap-1.5 opacity-75">
                        <Film className="size-3.5" />
                        时长 {formatHNDuration(duration)}
                    </span>
                    <Button size="small" icon={<Play className="size-3.5" />} loading={loading} onClick={() => void loadMedia()}>
                        {loading ? "加载中…" : "加载预览"}
                    </Button>
                </div>
            )}

            {error ? (
                <p role="alert" className="text-xs text-red-500">
                    {error}
                </p>
            ) : null}
            {captureError ? (
                <p role="alert" className="text-xs text-red-500">
                    {captureError}
                </p>
            ) : null}
            {capturedLogicalId ? (
                <p className="text-xs text-emerald-600 dark:text-emerald-400">
                    已冻结末帧参考：{capturedLogicalId}
                </p>
            ) : null}
        </div>
    );
}

export function HNShotTakeComparePanel({
    hnProjectId,
    snapshot,
    request,
    onChanged,
}: {
    hnProjectId: string;
    snapshot: HNWorkbenchSnapshot;
    request?: typeof fetch;
    onChanged: () => void;
}) {
    const groups = useMemo(() => groupShotTakes(snapshot), [snapshot]);
    const [activeResultIds, setActiveResultIds] = useState<Record<string, boolean>>({});
    const [busyKey, setBusyKey] = useState<string | null>(null);
    const [error, setError] = useState<string | null>(null);
    const inFlightRef = useRef(false);
    const mountedRef = useRef(true);
    const projectSeqRef = useRef(0);

    useEffect(() => {
        mountedRef.current = true;
        return () => {
            mountedRef.current = false;
            projectSeqRef.current++;
        };
    }, []);

    useEffect(() => {
        projectSeqRef.current++;
        inFlightRef.current = false;
        setActiveResultIds({});
        setBusyKey(null);
        setError(null);
    }, [hnProjectId]);

    if (groups.length === 0) {
        return null;
    }

    const handlePromote = async (
        shotId: string,
        resultId: string,
        mode: "select-and-add" | "select-only",
        label: string
    ) => {
        if (inFlightRef.current) return;
        const seq = projectSeqRef.current;
        inFlightRef.current = true;
        setBusyKey(`${resultId}:${mode}`);
        setError(null);
        let mutated = false;
        try {
            await promoteTakeToMainSequence(
                { hnProjectId, shotId, resultId, snapshot, mode, candidateLabel: label },
                {
                    request,
                    onMutated: () => {
                        mutated = true;
                    },
                }
            );
            if (mountedRef.current && projectSeqRef.current === seq) {
                onChanged();
            }
        } catch (err) {
            if (mountedRef.current && projectSeqRef.current === seq) {
                setError(err instanceof Error ? err.message : "镜头选用操作失败");
                if (mutated) {
                    onChanged();
                }
            }
        } finally {
            if (projectSeqRef.current === seq) {
                inFlightRef.current = false;
                if (mountedRef.current) {
                    setBusyKey(null);
                }
            }
        }
    };

    const togglePreview = (resultId: string) => {
        setActiveResultIds((prev) => ({ ...prev, [resultId]: !prev[resultId] }));
    };

    return (
        <div className="space-y-3" data-hn-shot-compare="1">
            <div className="flex items-center justify-between gap-2">
                <div className="font-medium inline-flex items-center gap-1.5">
                    <Sparkles className="size-4" />
                    镜头成片对比与一键入序
                </div>
                <span className="text-xs opacity-70">{groups.length} 个已归档镜头</span>
            </div>

            {error ? (
                <p role="alert" className="text-xs text-red-500">
                    {error}
                </p>
            ) : null}

            {groups.map((group) => (
                <div key={group.shotId} className="rounded border p-3 space-y-2.5">
                    <div className="flex items-center justify-between gap-2 text-xs">
                        <span className="font-medium text-sm">{group.shotLabel}</span>
                        <span className="opacity-70">{group.takes.length} 个 Take</span>
                    </div>

                    <div className={`grid gap-2 ${group.takes.length >= 2 ? "grid-cols-1 sm:grid-cols-2" : "grid-cols-1"}`}>
                        {group.takes.map((take) => {
                            const expanded = Boolean(activeResultIds[take.result.id]);
                            const label = take.candidate?.label || `Take ${take.takeIndex}`;
                            const promoteBusy = busyKey === `${take.result.id}:select-and-add`;
                            const selectBusy = busyKey === `${take.result.id}:select-only`;
                            const fullyPromoted = take.isSelected && take.inMainSequence;

                            return (
                                <div
                                    key={take.result.id}
                                    className={`rounded border p-2.5 space-y-2 ${take.isSelected ? "border-blue-500" : ""}`}
                                >
                                    <div className="flex flex-wrap items-center justify-between gap-1 text-xs">
                                        <span className="font-medium">{label}</span>
                                        <div className="flex flex-wrap items-center gap-1">
                                            <Tag className="m-0">{formatHNDuration(take.result.duration)}</Tag>
                                            {take.isSelected ? <Tag color="blue" className="m-0">当前选用</Tag> : null}
                                            {take.inMainSequence ? <Tag color="green" className="m-0">已在主序列</Tag> : null}
                                        </div>
                                    </div>

                                    <div className="text-[11px] opacity-70 break-all">
                                        {take.result.id.slice(0, 12)}
                                        {take.result.sha256 ? ` · SHA ${take.result.sha256.slice(0, 8)}` : ""}
                                        {` · ${take.result.byteLength} B`}
                                    </div>

                                    {expanded ? (
                                        <HNArchivedVideoPreview
                                            hnProjectId={hnProjectId}
                                            resultId={take.result.id}
                                            duration={take.result.duration}
                                            request={request}
                                            onReferenceFrozen={onChanged}
                                            autoLoad={true}
                                        />
                                    ) : null}

                                    <div className="flex flex-wrap items-center gap-1.5 pt-0.5">
                                        <Button
                                            size="small"
                                            icon={<Play className="size-3.5" />}
                                            onClick={() => togglePreview(take.result.id)}
                                        >
                                            {expanded ? "收起预览" : "预览视频"}
                                        </Button>

                                        {group.takes.length > 1 && !take.isSelected ? (
                                            <Button
                                                size="small"
                                                loading={selectBusy}
                                                disabled={busyKey !== null}
                                                onClick={() => void handlePromote(group.shotId, take.result.id, "select-only", label)}
                                            >
                                                设为当前镜头选用
                                            </Button>
                                        ) : null}

                                        <Button
                                            size="small"
                                            type={fullyPromoted ? "default" : "primary"}
                                            icon={fullyPromoted ? <CheckCircle2 className="size-3.5" /> : undefined}
                                            loading={promoteBusy}
                                            disabled={fullyPromoted || busyKey !== null}
                                            onClick={() => void handlePromote(group.shotId, take.result.id, "select-and-add", label)}
                                        >
                                            {fullyPromoted ? "已选用并加入" : "选用并加入主序列"}
                                        </Button>
                                    </div>
                                </div>
                            );
                        })}
                    </div>
                </div>
            ))}
        </div>
    );
}
