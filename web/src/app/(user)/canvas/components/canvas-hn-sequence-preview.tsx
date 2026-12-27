"use client";

import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { Alert, Button, Checkbox, Empty, Input, Select, Tag } from "antd";
import { Copy, Download, Film, FolderOutput, Play, SkipBack, SkipForward, Square } from "lucide-react";
import {
    createHNJianyingDraft,
    fetchHNHandoffs,
    fetchHNRoughCutBlob,
    type HNHandoffAspectRatio,
    type HNHandoffSummary,
} from "@/services/hn/local-handoff";
import {
    fetchHNResultMediaBlob,
    type HNWorkbenchResult,
    type HNWorkbenchSnapshot,
} from "@/services/hn/local-workbench";
import { computeMainSequenceDuration, formatHNDuration } from "./canvas-hn-workbench-media";

export type HNPlaylistClip = {
    sequenceItemId: string;
    orderIndex: number;
    shotId: string;
    shotLabel: string;
    resultId: string;
    durationSeconds: number | null;
};

export function buildMainSequencePlaylist(snapshot: HNWorkbenchSnapshot | null): HNPlaylistClip[] {
    if (!snapshot || snapshot.mainSequence.length === 0) {
        return [];
    }
    const resultById = new Map<string, HNWorkbenchResult>();
    for (const result of snapshot.results) {
        resultById.set(result.id, result);
    }
    const shotLabelById = new Map<string, string>();
    for (const shot of snapshot.shots) {
        shotLabelById.set(shot.id, shot.label);
    }

    const ordered = [...snapshot.mainSequence].sort((a, b) => a.orderIndex - b.orderIndex);
    const clips: HNPlaylistClip[] = [];
    for (const item of ordered) {
        const result = resultById.get(item.resultId);
        if (!result || result.status !== "ARCHIVED") {
            continue;
        }
        const durationSeconds =
            result.duration !== undefined && Number.isFinite(result.duration) && result.duration > 0
                ? result.duration
                : null;
        clips.push({
            sequenceItemId: item.id,
            orderIndex: item.orderIndex,
            shotId: item.shotId,
            shotLabel: shotLabelById.get(item.shotId) || item.shotId,
            resultId: item.resultId,
            durationSeconds,
        });
    }
    return clips;
}

function sanitizeDownloadFilename(name: string, fallback: string): string {
    const cleaned = name.replace(/[<>:"/\\|?*\u0000-\u001f\u007f]+/g, "_").trim();
    const base = cleaned || fallback;
    return base.toLowerCase().endsWith(".mp4") ? base : `${base}.mp4`;
}

export function HNMainSequencePlaylistPlayer({
    hnProjectId,
    snapshot,
    panelActive = true,
    request,
}: {
    hnProjectId: string | null;
    snapshot: HNWorkbenchSnapshot | null;
    panelActive?: boolean;
    request?: typeof fetch;
}) {
    const playlist = useMemo(() => buildMainSequencePlaylist(snapshot), [snapshot]);
    const totalDuration = useMemo(() => computeMainSequenceDuration(snapshot), [snapshot]);
    const [activeIndex, setActiveIndex] = useState<number | null>(null);
    const [activeClipIdentity, setActiveClipIdentity] = useState<{ sequenceItemId: string; resultId: string } | null>(null);
    const [objectUrl, setObjectUrl] = useState<string | null>(null);
    const [loading, setLoading] = useState(false);
    const [error, setError] = useState<string | null>(null);
    const [finished, setFinished] = useState(false);

    const mountedRef = useRef(true);
    const seqRef = useRef(0);
    const urlRef = useRef<string | null>(null);

    const revokeCurrentUrl = useCallback(() => {
        if (urlRef.current) {
            URL.revokeObjectURL(urlRef.current);
            urlRef.current = null;
        }
    }, []);

    const resetPlayer = useCallback(() => {
        seqRef.current++;
        revokeCurrentUrl();
        setActiveIndex(null);
        setActiveClipIdentity(null);
        setObjectUrl(null);
        setLoading(false);
        setError(null);
        setFinished(false);
    }, [revokeCurrentUrl]);

    useEffect(() => {
        mountedRef.current = true;
        return () => {
            mountedRef.current = false;
            seqRef.current++;
            revokeCurrentUrl();
        };
    }, [revokeCurrentUrl]);

    useEffect(() => {
        resetPlayer();
    }, [hnProjectId, panelActive, resetPlayer]);

    useEffect(() => {
        if (activeIndex === null) {
            return;
        }
        const current = playlist[activeIndex];
        if (
            !current ||
            (activeClipIdentity !== null &&
                (current.sequenceItemId !== activeClipIdentity.sequenceItemId ||
                    current.resultId !== activeClipIdentity.resultId))
        ) {
            resetPlayer();
        }
    }, [playlist, activeIndex, activeClipIdentity, resetPlayer]);

    const playClipAt = useCallback(
        async (index: number) => {
            if (!hnProjectId || !panelActive || index < 0 || index >= playlist.length) {
                return;
            }
            const clip = playlist[index];
            const seq = ++seqRef.current;
            revokeCurrentUrl();
            setObjectUrl(null);
            setActiveIndex(index);
            setActiveClipIdentity({ sequenceItemId: clip.sequenceItemId, resultId: clip.resultId });
            setLoading(true);
            setError(null);
            setFinished(false);
            try {
                const blob = await fetchHNResultMediaBlob(
                    { projectId: hnProjectId, resultId: clip.resultId },
                    { request }
                );
                if (!mountedRef.current || seqRef.current !== seq) {
                    return;
                }
                const nextUrl = URL.createObjectURL(blob);
                revokeCurrentUrl();
                urlRef.current = nextUrl;
                setObjectUrl(nextUrl);
            } catch (err) {
                if (!mountedRef.current || seqRef.current !== seq) {
                    return;
                }
                revokeCurrentUrl();
                setObjectUrl(null);
                setError(err instanceof Error ? err.message : "加载片段视频失败");
            } finally {
                if (mountedRef.current && seqRef.current === seq) {
                    setLoading(false);
                }
            }
        },
        [hnProjectId, panelActive, playlist, request, revokeCurrentUrl]
    );

    const handleNextClip = useCallback(() => {
        if (activeIndex === null || loading) return;
        const nextIndex = activeIndex + 1;
        if (nextIndex < playlist.length) {
            void playClipAt(nextIndex);
        } else {
            setFinished(true);
        }
    }, [activeIndex, loading, playlist.length, playClipAt]);

    const handlePrevClip = useCallback(() => {
        if (activeIndex === null) return;
        const prevIndex = activeIndex - 1;
        if (prevIndex >= 0) {
            void playClipAt(prevIndex);
        }
    }, [activeIndex, playClipAt]);

    const activeClip = activeIndex !== null ? (playlist[activeIndex] ?? null) : null;

    return (
        <div className="space-y-3 text-sm" data-hn-sequence-player="1">
            <div className="flex flex-wrap items-center justify-between gap-2">
                <div className="font-medium inline-flex items-center gap-1.5">
                    <Film className="size-4" />
                    主序列浏览器顺序连播
                </div>
                <div className="flex items-center gap-1.5 text-xs">
                    <Tag className="m-0">{playlist.length} 镜可播</Tag>
                    <Tag className="m-0">总时长 {formatHNDuration(totalDuration)}</Tag>
                </div>
            </div>

            {playlist.length === 0 ? (
                <Empty
                    image={Empty.PRESENTED_IMAGE_SIMPLE}
                    description="当前主序列尚无可播放的已归档镜头；无需 FFmpeg，入序后即可在浏览器内无缝连播。"
                />
            ) : (
                <>
                    <div className="flex flex-wrap items-center gap-2">
                        <Button
                            size="small"
                            type="primary"
                            icon={<Play className="size-3.5" />}
                            loading={loading && activeIndex === 0}
                            disabled={!hnProjectId}
                            onClick={() => void playClipAt(0)}
                        >
                            加载整片顺序连播
                        </Button>
                        {activeIndex !== null ? (
                            <>
                                <Button
                                    size="small"
                                    icon={<SkipBack className="size-3.5" />}
                                    disabled={activeIndex <= 0 || loading}
                                    onClick={handlePrevClip}
                                >
                                    上一镜
                                </Button>
                                <Button
                                    size="small"
                                    icon={<SkipForward className="size-3.5" />}
                                    disabled={activeIndex >= playlist.length - 1 || loading}
                                    onClick={handleNextClip}
                                >
                                    下一镜
                                </Button>
                                <Button size="small" icon={<Square className="size-3.5" />} onClick={resetPlayer}>
                                    停止
                                </Button>
                            </>
                        ) : null}
                    </div>

                    <div className="flex flex-wrap gap-1.5" role="group" aria-label="主序列镜头跳转">
                        {playlist.map((clip, idx) => {
                            const isCurrent = activeIndex === idx;
                            return (
                                <Button
                                    key={clip.sequenceItemId}
                                    size="small"
                                    type={isCurrent ? "primary" : "default"}
                                    title={`${clip.shotLabel} · ${formatHNDuration(clip.durationSeconds)}`}
                                    onClick={() => void playClipAt(idx)}
                                >
                                    {`镜${idx + 1}`}
                                </Button>
                            );
                        })}
                    </div>

                    {activeClip ? (
                        <div className="space-y-2 rounded border p-2.5">
                            <div className="flex flex-wrap items-center justify-between gap-2 text-xs">
                                <span className="font-medium">
                                    {`镜${(activeIndex ?? 0) + 1} / ${playlist.length} · ${activeClip.shotLabel}`}
                                </span>
                                <span className="opacity-70">
                                    {loading ? "加载中…" : `时长 ${formatHNDuration(activeClip.durationSeconds)}`}
                                </span>
                            </div>
                            {objectUrl ? (
                                <video
                                    controls
                                    playsInline
                                    autoPlay
                                    src={objectUrl}
                                    onEnded={handleNextClip}
                                    className="w-full max-h-64 rounded bg-black object-contain"
                                />
                            ) : (
                                <div className="flex h-32 items-center justify-center rounded bg-stone-100 text-xs opacity-70 dark:bg-stone-900">
                                    {loading ? "正在加载片段视频…" : error ? "片段加载失败" : "准备播放"}
                                </div>
                            )}
                            {finished ? (
                                <p className="text-xs text-emerald-600 dark:text-emerald-400">
                                    整片 {playlist.length} 镜已顺序播放完成。
                                </p>
                            ) : null}
                        </div>
                    ) : null}
                </>
            )}

            {error ? (
                <p role="alert" className="text-xs text-red-500">
                    {error}
                </p>
            ) : null}
        </div>
    );
}

const ASPECT_RATIO_OPTIONS: Array<{ label: string; value: HNHandoffAspectRatio }> = [
    { label: "16:9（横屏 1920×1080）", value: "16:9" },
    { label: "9:16（竖屏 1080×1920）", value: "9:16" },
    { label: "1:1（方屏 1080×1080）", value: "1:1" },
];

export function HNJianyingDraftPanel({
    hnProjectId,
    mainSequenceCount,
    panelActive = true,
    request,
}: {
    hnProjectId: string | null;
    mainSequenceCount: number;
    panelActive?: boolean;
    request?: typeof fetch;
}) {
    const [handoffs, setHandoffs] = useState<HNHandoffSummary[]>([]);
    const [ffmpegAvailable, setFfmpegAvailable] = useState<boolean | null>(null);
    const [loadingList, setLoadingList] = useState(false);
    const [listError, setListError] = useState<string | null>(null);

    const [draftName, setDraftName] = useState("");
    const [aspectRatio, setAspectRatio] = useState<HNHandoffAspectRatio>("16:9");
    const [includeRoughCut, setIncludeRoughCut] = useState(true);
    const [creating, setCreating] = useState(false);
    const [actionError, setActionError] = useState<string | null>(null);
    const [copiedId, setCopiedId] = useState<string | null>(null);

    const [activeRoughCutId, setActiveRoughCutId] = useState<string | null>(null);
    const [roughCutUrl, setRoughCutUrl] = useState<string | null>(null);
    const [loadingRoughCutId, setLoadingRoughCutId] = useState<string | null>(null);
    const [downloadingId, setDownloadingId] = useState<string | null>(null);

    const mountedRef = useRef(true);
    const projectSeqRef = useRef(0);
    const createInFlightRef = useRef(false);
    const roughCutSeqRef = useRef(0);
    const roughCutUrlRef = useRef<string | null>(null);
    const copyTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
    const downloadTimersRef = useRef<Map<ReturnType<typeof setTimeout>, string>>(new Map());

    const revokeRoughCutUrl = useCallback(() => {
        if (roughCutUrlRef.current) {
            URL.revokeObjectURL(roughCutUrlRef.current);
            roughCutUrlRef.current = null;
        }
    }, []);

    const clearTimers = useCallback(() => {
        if (copyTimerRef.current) {
            clearTimeout(copyTimerRef.current);
            copyTimerRef.current = null;
        }
        for (const [timer, url] of downloadTimersRef.current) {
            clearTimeout(timer);
            URL.revokeObjectURL(url);
        }
        downloadTimersRef.current.clear();
    }, []);

    useEffect(() => {
        mountedRef.current = true;
        return () => {
            mountedRef.current = false;
            projectSeqRef.current++;
            roughCutSeqRef.current++;
            revokeRoughCutUrl();
            clearTimers();
        };
    }, [revokeRoughCutUrl, clearTimers]);

    useEffect(() => {
        const seq = ++projectSeqRef.current;
        roughCutSeqRef.current++;
        createInFlightRef.current = false;
        revokeRoughCutUrl();
        clearTimers();
        setHandoffs([]);
        setFfmpegAvailable(null);
        setListError(null);
        setCreating(false);
        setActionError(null);
        setCopiedId(null);
        setActiveRoughCutId(null);
        setRoughCutUrl(null);
        setLoadingRoughCutId(null);
        setDownloadingId(null);

        if (!panelActive || !hnProjectId) {
            setLoadingList(false);
            return;
        }

        setLoadingList(true);
        void (async () => {
            try {
                const res = await fetchHNHandoffs({ projectId: hnProjectId }, { request });
                if (!mountedRef.current || projectSeqRef.current !== seq) return;
                setFfmpegAvailable(res.ffmpegAvailable);
                setHandoffs(res.handoffs);
            } catch (err) {
                if (!mountedRef.current || projectSeqRef.current !== seq) return;
                setListError(err instanceof Error ? err.message : "无法读取剪映草稿列表");
            } finally {
                if (mountedRef.current && projectSeqRef.current === seq) {
                    setLoadingList(false);
                }
            }
        })();
    }, [hnProjectId, panelActive, request, revokeRoughCutUrl, clearTimers]);

    const handleCreateDraft = async () => {
        if (!hnProjectId || mainSequenceCount === 0 || createInFlightRef.current) return;
        const seq = projectSeqRef.current;
        createInFlightRef.current = true;
        setCreating(true);
        setActionError(null);
        try {
            const summary = await createHNJianyingDraft(
                {
                    projectId: hnProjectId,
                    draftName: draftName.trim(),
                    aspectRatio,
                    includeRoughCut,
                },
                { request }
            );
            if (!mountedRef.current || projectSeqRef.current !== seq) return;
            setHandoffs((prev) => [summary, ...prev.filter((item) => item.handoffId !== summary.handoffId)]);
            setDraftName("");
        } catch (err) {
            if (!mountedRef.current || projectSeqRef.current !== seq) return;
            setActionError(err instanceof Error ? err.message : "生成剪映草稿失败");
        } finally {
            if (projectSeqRef.current === seq) {
                createInFlightRef.current = false;
                if (mountedRef.current) {
                    setCreating(false);
                }
            }
        }
    };

    const handleCopyPath = async (handoff: HNHandoffSummary) => {
        const seq = projectSeqRef.current;
        if (typeof navigator === "undefined" || !navigator.clipboard?.writeText) {
            if (mountedRef.current && projectSeqRef.current === seq) {
                setActionError("当前环境不支持自动复制，请手动选中草稿路径。");
            }
            return;
        }
        try {
            await navigator.clipboard.writeText(handoff.draftRelativePath);
            if (!mountedRef.current || projectSeqRef.current !== seq) return;
            setCopiedId(handoff.handoffId);
            if (copyTimerRef.current) {
                clearTimeout(copyTimerRef.current);
            }
            copyTimerRef.current = setTimeout(() => {
                copyTimerRef.current = null;
                if (mountedRef.current && projectSeqRef.current === seq) {
                    setCopiedId((prev) => (prev === handoff.handoffId ? null : prev));
                }
            }, 1500);
        } catch {
            if (mountedRef.current && projectSeqRef.current === seq) {
                setActionError("无法复制到剪贴板，请手动选中草稿路径。");
            }
        }
    };

    const handleToggleRoughCutPreview = async (handoff: HNHandoffSummary) => {
        if (!hnProjectId) return;
        if (activeRoughCutId === handoff.handoffId) {
            roughCutSeqRef.current++;
            revokeRoughCutUrl();
            setActiveRoughCutId(null);
            setRoughCutUrl(null);
            setLoadingRoughCutId(null);
            return;
        }
        const projectSeq = projectSeqRef.current;
        const rcSeq = ++roughCutSeqRef.current;
        revokeRoughCutUrl();
        setRoughCutUrl(null);
        setActiveRoughCutId(handoff.handoffId);
        setLoadingRoughCutId(handoff.handoffId);
        setActionError(null);
        try {
            const blob = await fetchHNRoughCutBlob(
                { projectId: hnProjectId, handoffId: handoff.handoffId },
                { request }
            );
            if (!mountedRef.current || projectSeqRef.current !== projectSeq || roughCutSeqRef.current !== rcSeq) {
                return;
            }
            const nextUrl = URL.createObjectURL(blob);
            revokeRoughCutUrl();
            roughCutUrlRef.current = nextUrl;
            setRoughCutUrl(nextUrl);
        } catch (err) {
            if (!mountedRef.current || projectSeqRef.current !== projectSeq || roughCutSeqRef.current !== rcSeq) {
                return;
            }
            setActiveRoughCutId(null);
            setActionError(err instanceof Error ? err.message : "加载粗剪预览失败");
        } finally {
            if (mountedRef.current && projectSeqRef.current === projectSeq && roughCutSeqRef.current === rcSeq) {
                setLoadingRoughCutId(null);
            }
        }
    };

    const handleDownloadRoughCut = async (handoff: HNHandoffSummary) => {
        if (!hnProjectId) return;
        const projectSeq = projectSeqRef.current;
        setDownloadingId(handoff.handoffId);
        setActionError(null);
        try {
            const blob = await fetchHNRoughCutBlob(
                { projectId: hnProjectId, handoffId: handoff.handoffId },
                { request }
            );
            if (!mountedRef.current || projectSeqRef.current !== projectSeq) return;
            const downloadUrl = URL.createObjectURL(blob);
            try {
                const anchor = document.createElement("a");
                anchor.href = downloadUrl;
                anchor.download = sanitizeDownloadFilename(handoff.draftName || handoff.handoffId, handoff.handoffId);
                anchor.rel = "noopener";
                document.body.appendChild(anchor);
                try {
                    anchor.click();
                } finally {
                    if (document.body.contains(anchor)) {
                        document.body.removeChild(anchor);
                    }
                }
            } catch (err) {
                URL.revokeObjectURL(downloadUrl);
                throw err;
            }
            const timer = setTimeout(() => {
                downloadTimersRef.current.delete(timer);
                URL.revokeObjectURL(downloadUrl);
            }, 1000);
            downloadTimersRef.current.set(timer, downloadUrl);
        } catch (err) {
            if (!mountedRef.current || projectSeqRef.current !== projectSeq) return;
            setActionError(err instanceof Error ? err.message : "下载粗剪 MP4 失败");
        } finally {
            if (mountedRef.current && projectSeqRef.current === projectSeq) {
                setDownloadingId((prev) => (prev === handoff.handoffId ? null : prev));
            }
        }
    };

    return (
        <div className="space-y-3 text-sm" data-hn-jianying-panel="1">
            <div className="flex flex-wrap items-center justify-between gap-2">
                <div className="font-medium inline-flex items-center gap-1.5">
                    <FolderOutput className="size-4" />
                    剪映专业版草稿直出与粗剪成片
                </div>
                {ffmpegAvailable === true ? (
                    <Tag color="green" className="m-0">本机 FFmpeg 已就绪</Tag>
                ) : ffmpegAvailable === false ? (
                    <Tag color="orange" className="m-0">未检测到 FFmpeg，将仅生成剪映草稿</Tag>
                ) : loadingList ? (
                    <Tag className="m-0">正在检测本机环境…</Tag>
                ) : null}
            </div>

            <div className="rounded border p-3 space-y-2.5">
                <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
                    <div className="space-y-1">
                        <label className="block text-xs opacity-75">草稿名称（可选）</label>
                        <Input
                            size="small"
                            maxLength={80}
                            value={draftName}
                            onChange={(e) => setDraftName(e.target.value)}
                            placeholder="例如：第一集_主序列粗剪"
                            disabled={creating}
                        />
                    </div>
                    <div className="space-y-1">
                        <label className="block text-xs opacity-75">画幅比例</label>
                        <Select<HNHandoffAspectRatio>
                            size="small"
                            className="w-full"
                            value={aspectRatio}
                            onChange={setAspectRatio}
                            options={ASPECT_RATIO_OPTIONS}
                            disabled={creating}
                        />
                    </div>
                </div>

                <div className="flex flex-wrap items-center justify-between gap-2 pt-0.5">
                    <Checkbox
                        checked={includeRoughCut}
                        onChange={(e) => setIncludeRoughCut(e.target.checked)}
                        disabled={creating}
                    >
                        <span className="text-xs">同时用本机 FFmpeg 拼接粗剪预览 MP4</span>
                    </Checkbox>
                    <Button
                        size="small"
                        type="primary"
                        loading={creating}
                        disabled={!hnProjectId || mainSequenceCount === 0 || creating}
                        onClick={() => void handleCreateDraft()}
                    >
                        一键生成剪映草稿
                    </Button>
                </div>

                {mainSequenceCount === 0 ? (
                    <p className="text-xs opacity-70">当前主序列为空，请先将至少一个已归档镜头加入主序列。</p>
                ) : null}
            </div>

            {listError ? (
                <p role="alert" className="text-xs text-red-500">
                    {listError}
                </p>
            ) : null}
            {actionError ? (
                <p role="alert" className="text-xs text-red-500">
                    {actionError}
                </p>
            ) : null}

            {handoffs.length === 0 ? (
                <Empty
                    image={Empty.PRESENTED_IMAGE_SIMPLE}
                    description="尚无已生成的剪映草稿；点击上方「一键生成剪映草稿」即可直出。"
                />
            ) : (
                <div className="space-y-2.5">
                    {handoffs.map((handoff) => {
                        const isPreviewOpen = activeRoughCutId === handoff.handoffId;
                        const isLoadingPreview = loadingRoughCutId === handoff.handoffId;
                        const isDownloading = downloadingId === handoff.handoffId;
                        return (
                            <div key={handoff.handoffId} className="rounded border p-3 space-y-2">
                                <div className="flex flex-wrap items-center justify-between gap-2">
                                    <span className="font-medium break-words">
                                        {handoff.draftName || handoff.handoffId}
                                    </span>
                                    <div className="flex flex-wrap items-center gap-1">
                                        <Tag className="m-0">{handoff.aspectRatio}</Tag>
                                        <Tag className="m-0">{`${handoff.itemCount} 镜`}</Tag>
                                        <Tag className="m-0">{formatHNDuration(handoff.totalDurationSeconds)}</Tag>
                                        {handoff.durationEstimated ? (
                                            <Tag color="gold" className="m-0">含估算时长</Tag>
                                        ) : null}
                                    </div>
                                </div>

                                <div className="flex flex-wrap items-center justify-between gap-2 rounded bg-stone-50 px-2 py-1.5 text-xs dark:bg-stone-900">
                                    <code className="break-all">{handoff.draftRelativePath}</code>
                                    <Button
                                        size="small"
                                        icon={<Copy className="size-3.5" />}
                                        onClick={() => void handleCopyPath(handoff)}
                                    >
                                        {copiedId === handoff.handoffId ? "已复制" : "复制路径"}
                                    </Button>
                                </div>

                                <p className="text-[11px] opacity-75">
                                    将项目目录下的该草稿文件夹复制到剪映专业版草稿根目录即可直接打开编辑。
                                </p>

                                {handoff.roughCutNote ? (
                                    <Alert
                                        type="warning"
                                        showIcon
                                        title="剪映草稿已成功生成，未生成粗剪拼接成片"
                                        description={handoff.roughCutNote}
                                    />
                                ) : null}

                                {handoff.roughCutGenerated ? (
                                    <div className="space-y-2">
                                        <div className="flex flex-wrap items-center gap-2">
                                            <Button
                                                size="small"
                                                type={isPreviewOpen ? "default" : "primary"}
                                                icon={<Play className="size-3.5" />}
                                                loading={isLoadingPreview}
                                                onClick={() => void handleToggleRoughCutPreview(handoff)}
                                            >
                                                {isPreviewOpen ? "收起粗剪播放" : "播放粗剪成片"}
                                            </Button>
                                            <Button
                                                size="small"
                                                icon={<Download className="size-3.5" />}
                                                loading={isDownloading}
                                                onClick={() => void handleDownloadRoughCut(handoff)}
                                            >
                                                下载粗剪 MP4
                                            </Button>
                                        </div>

                                        {isPreviewOpen && roughCutUrl ? (
                                            <video
                                                controls
                                                playsInline
                                                src={roughCutUrl}
                                                className="w-full max-h-64 rounded bg-black object-contain"
                                            />
                                        ) : null}
                                    </div>
                                ) : null}
                            </div>
                        );
                    })}
                </div>
            )}
        </div>
    );
}
