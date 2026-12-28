"use client";

import { useCallback, useEffect, useMemo, useRef, useState, type Dispatch, type SetStateAction } from "react";
import { Button, Checkbox, Input, InputNumber, Select, Tag } from "antd";
import { Music, Play, SlidersHorizontal, Square, Trash2, Upload } from "lucide-react";
import {
    deleteHNAudioAsset,
    fetchHNAudioAssetBlob,
    uploadHNAudioAsset,
    type HNAudioAssetSummary,
    type HNHandoffAudioMix,
    type HNHandoffClipEdit,
    type HNHandoffFPS,
    type HNHandoffTransition,
    type HNHandoffTransitionType,
} from "@/services/hn/local-handoff";
import { formatHNDuration } from "./canvas-hn-workbench-media";
import type { HNPlaylistClip } from "./canvas-hn-sequence-preview";
import type { HNStoryboardDraft } from "@/services/hn/local-storyboard";

export type HNFineCutClipDraft = {
    trimIn?: number | null;
    trimOut?: number | null;
    subtitleText?: string;
};

export type HNFineCutConfigState = {
    fps: HNHandoffFPS;
    transitionType: HNHandoffTransitionType;
    transitionDuration: number;
    burnSubtitles: boolean;
    clipDrafts: Record<string, HNFineCutClipDraft>;
    originalVolume: number;
    bgmAudioId?: string;
    bgmVolume: number;
    bgmLoop: boolean;
    bgmFadeOutSeconds: number;
    voiceoverAudioId?: string;
    voiceoverVolume: number;
    voiceoverOffsetSeconds: number;
};

export const DEFAULT_FINE_CUT_STATE: HNFineCutConfigState = {
    fps: 24,
    transitionType: "none",
    transitionDuration: 0.5,
    burnSubtitles: false,
    clipDrafts: {},
    originalVolume: 1.0,
    bgmVolume: 0.35,
    bgmLoop: true,
    bgmFadeOutSeconds: 1.0,
    voiceoverVolume: 1.0,
    voiceoverOffsetSeconds: 0,
};

export type HNFineCutEstimate = {
    totalDurationSeconds: number;
    activeEditsCount: number;
    subtitleCount: number;
    validationError: string | null;
    clipEditsPayload: HNHandoffClipEdit[];
    transitionPayload?: HNHandoffTransition;
    audioMixPayload?: HNHandoffAudioMix;
};

const FALLBACK_CLIP_DURATION = 5.0;

export function estimateFineCutTimeline(
    playlist: HNPlaylistClip[],
    state: HNFineCutConfigState
): HNFineCutEstimate {
    let validationError: string | null = null;
    const effectiveDurs: number[] = [];
    const clipEditsPayload: HNHandoffClipEdit[] = [];
    let trimCount = 0;
    let subtitleCount = 0;

    for (let i = 0; i < playlist.length; i++) {
        const clip = playlist[i];
        const sourceDur = clip.durationSeconds !== null && clip.durationSeconds > 0 ? clip.durationSeconds : FALLBACK_CLIP_DURATION;
        const draft = state.clipDrafts[clip.sequenceItemId];
        const trimIn = draft?.trimIn !== undefined && draft.trimIn !== null ? draft.trimIn : 0;
        const trimOut = draft?.trimOut !== undefined && draft.trimOut !== null ? draft.trimOut : sourceDur;
        const sub = (draft?.subtitleText ?? "").trim();

        if (!Number.isFinite(trimIn) || trimIn < 0 || trimIn >= sourceDur) {
            validationError ??= `镜${i + 1} 入点必须在 0 ~ ${sourceDur.toFixed(2)}s 之间`;
        }
        if (!Number.isFinite(trimOut) || trimOut <= trimIn || trimOut > sourceDur + 0.05) {
            validationError ??= `镜${i + 1} 出点必须大于入点且不超过 ${sourceDur.toFixed(2)}s`;
        }
        const eff = Math.max(0, Math.min(trimOut, sourceDur) - Math.max(0, trimIn));
        if (eff < 0.2 - 0.001) {
            validationError ??= `镜${i + 1} 裁剪后时长不能短于 0.2s`;
        }
        effectiveDurs.push(eff);

        const hasTrim = trimIn > 0.001 || sourceDur - trimOut > 0.001;
        if (hasTrim) trimCount++;
        if (sub.length > 0) subtitleCount++;
        if (sub.length > 200) {
            validationError ??= `镜${i + 1} 字幕不能超过 200 字`;
        }

        if (hasTrim || sub.length > 0) {
            clipEditsPayload.push({
                sequenceItemId: clip.sequenceItemId,
                ...(draft?.trimIn !== undefined && draft.trimIn !== null ? { trimInSeconds: trimIn } : {}),
                ...(draft?.trimOut !== undefined && draft.trimOut !== null ? { trimOutSeconds: Math.min(trimOut, sourceDur) } : {}),
                ...(sub.length > 0 ? { subtitleText: sub } : {}),
            });
        }
    }

    const useTransition = state.transitionType !== "none" && playlist.length > 1;
    const transDur = useTransition ? state.transitionDuration : 0;
    if (useTransition) {
        if (!Number.isFinite(transDur) || transDur < 0.2 || transDur > 1.5) {
            validationError ??= "转场时长必须在 0.2s ~ 1.5s 之间";
        } else {
            for (let i = 0; i < effectiveDurs.length - 1; i++) {
                const limit = Math.min(effectiveDurs[i], effectiveDurs[i + 1]) * 0.4;
                if (transDur > limit + 0.001) {
                    validationError ??= `镜${i + 1} 与镜${i + 2} 之间的转场时长不能超过相邻较短镜头的 40%（${limit.toFixed(2)}s）`;
                    break;
                }
            }
        }
    }

    let totalDuration = 0;
    for (let i = 0; i < effectiveDurs.length; i++) {
        totalDuration += effectiveDurs[i];
        if (i > 0 && useTransition) {
            totalDuration -= transDur;
        }
    }
    totalDuration = Math.max(0, Math.round(totalDuration * 1000) / 1000);

    if (
        state.voiceoverAudioId &&
        playlist.length > 0 &&
        (!Number.isFinite(state.voiceoverOffsetSeconds) ||
            state.voiceoverOffsetSeconds < 0 ||
            state.voiceoverOffsetSeconds >= totalDuration - 0.05)
    ) {
        validationError ??= `旁白起始偏移必须小于成片总时长（${totalDuration.toFixed(2)}s）`;
    }

    const hasAudioMix =
        Boolean(state.bgmAudioId) ||
        Boolean(state.voiceoverAudioId) ||
        Math.abs(state.originalVolume - 1.0) > 0.001;

    const audioMixPayload: HNHandoffAudioMix | undefined = hasAudioMix
        ? {
              originalVolume: state.originalVolume,
              ...(state.bgmAudioId
                  ? {
                        bgmAudioId: state.bgmAudioId,
                        bgmVolume: state.bgmVolume,
                        bgmLoop: state.bgmLoop,
                        bgmFadeOutSeconds: state.bgmFadeOutSeconds,
                    }
                  : {}),
              ...(state.voiceoverAudioId
                  ? {
                        voiceoverAudioId: state.voiceoverAudioId,
                        voiceoverVolume: state.voiceoverVolume,
                        voiceoverOffsetSeconds: state.voiceoverOffsetSeconds,
                    }
                  : {}),
          }
        : undefined;

    const activeEditsCount =
        trimCount +
        subtitleCount +
        (useTransition ? 1 : 0) +
        (state.bgmAudioId ? 1 : 0) +
        (state.voiceoverAudioId ? 1 : 0) +
        (Math.abs(state.originalVolume - 1.0) > 0.001 ? 1 : 0);

    return {
        totalDurationSeconds: totalDuration,
        activeEditsCount,
        subtitleCount,
        validationError,
        clipEditsPayload,
        ...(useTransition ? { transitionPayload: { type: state.transitionType, durationSeconds: transDur } } : {}),
        ...(audioMixPayload ? { audioMixPayload } : {}),
    };
}

const FPS_OPTIONS: Array<{ label: string; value: HNHandoffFPS }> = [
    { label: "24 fps（电影感 / 匹配 AI 原片）", value: 24 },
    { label: "30 fps（通用短片）", value: 30 },
];

const TRANSITION_OPTIONS: Array<{ label: string; value: HNHandoffTransitionType }> = [
    { label: "无转场（硬切）", value: "none" },
    { label: "叠化（Dissolve）", value: "dissolve" },
    { label: "淡入淡出（Fade）", value: "fade" },
    { label: "左擦除（Wipe Left）", value: "wipeleft" },
    { label: "右擦除（Wipe Right）", value: "wiperight" },
    { label: "左推（Slide Left）", value: "slideleft" },
];

export function HNFineCutEditor({
    hnProjectId,
    playlist,
    state,
    onChange,
    audioAssets,
    onAudioAssetsChanged,
    storyboardDraft = null,
    panelActive = true,
    disabled = false,
    request,
}: {
    hnProjectId: string | null;
    playlist: HNPlaylistClip[];
    state: HNFineCutConfigState;
    onChange: Dispatch<SetStateAction<HNFineCutConfigState>>;
    audioAssets: HNAudioAssetSummary[];
    onAudioAssetsChanged: Dispatch<SetStateAction<HNAudioAssetSummary[]>>;
    storyboardDraft?: HNStoryboardDraft | null;
    panelActive?: boolean;
    disabled?: boolean;
    request?: typeof fetch;
}) {
    const fileInputRef = useRef<HTMLInputElement | null>(null);
    const [uploading, setUploading] = useState(false);
    const [deletingId, setDeletingId] = useState<string | null>(null);
    const [audioError, setAudioError] = useState<string | null>(null);
    const [playingAudioId, setPlayingAudioId] = useState<string | null>(null);
    const [audioPreviewUrl, setAudioPreviewUrl] = useState<string | null>(null);
    const audioUrlRef = useRef<string | null>(null);
    const audioSeqRef = useRef(0);
    const projectSeqRef = useRef(0);
    const uploadInFlightRef = useRef(false);
    const deletingIdsRef = useRef<Set<string>>(new Set());
    const mountedRef = useRef(true);

    const revokeAudioUrl = useCallback(() => {
        if (audioUrlRef.current) {
            URL.revokeObjectURL(audioUrlRef.current);
            audioUrlRef.current = null;
        }
    }, []);

    useEffect(() => {
        mountedRef.current = true;
        return () => {
            mountedRef.current = false;
            projectSeqRef.current++;
            audioSeqRef.current++;
            uploadInFlightRef.current = false;
            deletingIdsRef.current.clear();
            revokeAudioUrl();
        };
    }, [revokeAudioUrl]);

    useEffect(() => {
        projectSeqRef.current++;
        audioSeqRef.current++;
        uploadInFlightRef.current = false;
        deletingIdsRef.current.clear();
        revokeAudioUrl();
        setUploading(false);
        setDeletingId(null);
        setPlayingAudioId(null);
        setAudioPreviewUrl(null);
        setAudioError(null);
    }, [hnProjectId, panelActive, revokeAudioUrl]);

    const estimate = useMemo(() => estimateFineCutTimeline(playlist, state), [playlist, state]);

    const updateClipDraft = (sequenceItemId: string, patch: Partial<HNFineCutClipDraft>) => {
        onChange((prev) => ({
            ...prev,
            clipDrafts: {
                ...prev.clipDrafts,
                [sequenceItemId]: { ...(prev.clipDrafts[sequenceItemId] ?? {}), ...patch },
            },
        }));
    };

    const handleUploadAudio = async (file: File | undefined) => {
        if (!file || !hnProjectId || !panelActive || uploadInFlightRef.current) return;
        const projSeq = projectSeqRef.current;
        uploadInFlightRef.current = true;
        setUploading(true);
        setAudioError(null);
        try {
            const created = await uploadHNAudioAsset({ projectId: hnProjectId, file }, { request });
            if (!mountedRef.current || projectSeqRef.current !== projSeq) return;
            onAudioAssetsChanged((prev) => [created, ...prev.filter((a) => a.audioId !== created.audioId)]);
        } catch (err) {
            if (!mountedRef.current || projectSeqRef.current !== projSeq) return;
            setAudioError(err instanceof Error ? err.message : "上传音频失败");
        } finally {
            if (projectSeqRef.current === projSeq) {
                uploadInFlightRef.current = false;
                if (mountedRef.current) {
                    setUploading(false);
                    if (fileInputRef.current) {
                        fileInputRef.current.value = "";
                    }
                }
            }
        }
    };

    const handleDeleteAudio = async (audioId: string) => {
        if (!hnProjectId || !panelActive || deletingIdsRef.current.has(audioId)) return;
        const projSeq = projectSeqRef.current;
        deletingIdsRef.current.add(audioId);
        setDeletingId(audioId);
        setAudioError(null);
        try {
            await deleteHNAudioAsset({ projectId: hnProjectId, audioId }, { request });
            if (!mountedRef.current || projectSeqRef.current !== projSeq) return;
            if (playingAudioId === audioId) {
                audioSeqRef.current++;
                revokeAudioUrl();
                setPlayingAudioId(null);
                setAudioPreviewUrl(null);
            }
            onAudioAssetsChanged((prev) => prev.filter((a) => a.audioId !== audioId));
            onChange((prev) =>
                prev.bgmAudioId === audioId || prev.voiceoverAudioId === audioId
                    ? {
                          ...prev,
                          bgmAudioId: prev.bgmAudioId === audioId ? undefined : prev.bgmAudioId,
                          voiceoverAudioId: prev.voiceoverAudioId === audioId ? undefined : prev.voiceoverAudioId,
                      }
                    : prev
            );
        } catch (err) {
            if (!mountedRef.current || projectSeqRef.current !== projSeq) return;
            setAudioError(err instanceof Error ? err.message : "删除音频失败");
        } finally {
            if (projectSeqRef.current === projSeq) {
                deletingIdsRef.current.delete(audioId);
                if (mountedRef.current) {
                    setDeletingId((prev) => (prev === audioId ? null : prev));
                }
            }
        }
    };

    const handleTogglePlayAudio = async (audioId: string) => {
        if (!hnProjectId || !panelActive) return;
        if (playingAudioId === audioId) {
            audioSeqRef.current++;
            revokeAudioUrl();
            setPlayingAudioId(null);
            setAudioPreviewUrl(null);
            return;
        }
        const projSeq = projectSeqRef.current;
        const seq = ++audioSeqRef.current;
        revokeAudioUrl();
        setPlayingAudioId(audioId);
        setAudioPreviewUrl(null);
        setAudioError(null);
        try {
            const blob = await fetchHNAudioAssetBlob({ projectId: hnProjectId, audioId }, { request });
            if (!mountedRef.current || projectSeqRef.current !== projSeq || audioSeqRef.current !== seq) return;
            const nextUrl = URL.createObjectURL(blob);
            revokeAudioUrl();
            audioUrlRef.current = nextUrl;
            setAudioPreviewUrl(nextUrl);
        } catch (err) {
            if (!mountedRef.current || projectSeqRef.current !== projSeq || audioSeqRef.current !== seq) return;
            setPlayingAudioId(null);
            setAudioError(err instanceof Error ? err.message : "音频试听加载失败");
        }
    };

    const validStoryboard =
        storyboardDraft && hnProjectId && storyboardDraft.projectId === hnProjectId ? storyboardDraft : null;

    const hasStoryboardSubtitles = Boolean(
        validStoryboard?.shots.some((s) => Boolean(s.subtitleText && s.subtitleText.trim()))
    );

    const handlePrefillSubtitlesFromStoryboard = () => {
        if (!validStoryboard || playlist.length === 0) return;
        const byShotId = new Map<string, string>();
        let hasAppliedShots = false;
        for (const s of validStoryboard.shots) {
            if (s.appliedShotId) {
                hasAppliedShots = true;
                byShotId.set(s.appliedShotId, (s.subtitleText ?? "").trim());
            }
        }
        onChange((prev) => {
            const nextDrafts = { ...prev.clipDrafts };
            playlist.forEach((clip, idx) => {
                let sub = "";
                if (byShotId.has(clip.shotId)) {
                    sub = byShotId.get(clip.shotId) ?? "";
                } else if (!hasAppliedShots) {
                    sub = (validStoryboard.shots[idx]?.subtitleText ?? "").trim();
                }
                if (sub) {
                    nextDrafts[clip.sequenceItemId] = {
                        ...(nextDrafts[clip.sequenceItemId] ?? {}),
                        subtitleText: sub,
                    };
                }
            });
            return { ...prev, clipDrafts: nextDrafts };
        });
    };

    const audioSelectOptions = useMemo(
        () => [
            { label: "不使用", value: "" },
            ...audioAssets.map((a) => ({
                label: `${a.label}${a.durationSeconds ? ` (${formatHNDuration(a.durationSeconds)})` : ""}`,
                value: a.audioId,
            })),
        ],
        [audioAssets]
    );

    return (
        <div className="space-y-3 rounded border p-3 bg-stone-50/50 dark:bg-stone-900/40" data-hn-fine-cut-editor="1">
            <div className="flex flex-wrap items-center justify-between gap-2">
                <div className="text-xs font-medium inline-flex items-center gap-1.5">
                    <SlidersHorizontal className="size-3.5" />
                    FFmpeg 自动化精剪配置（裁剪 · 转场 · 字幕 · 混音）
                </div>
                <div className="flex items-center gap-1.5 text-xs">
                    <Tag className="m-0">预计成片 {formatHNDuration(estimate.totalDurationSeconds)}</Tag>
                    {estimate.activeEditsCount > 0 ? (
                        <Tag color="blue" className="m-0">{`已启用 ${estimate.activeEditsCount} 项精剪`}</Tag>
                    ) : (
                        <Tag className="m-0">默认无损直拼</Tag>
                    )}
                </div>
            </div>

            <div className="grid grid-cols-1 gap-2 sm:grid-cols-3">
                <div className="space-y-1">
                    <label className="block text-[11px] opacity-75">时间轴帧率（FCPXML / 精剪）</label>
                    <Select<HNHandoffFPS>
                        size="small"
                        className="w-full"
                        value={state.fps}
                        onChange={(fps) => onChange({ ...state, fps })}
                        options={FPS_OPTIONS}
                        disabled={disabled}
                    />
                </div>
                <div className="space-y-1">
                    <label className="block text-[11px] opacity-75">镜间转场（xfade）</label>
                    <Select<HNHandoffTransitionType>
                        size="small"
                        className="w-full"
                        value={state.transitionType}
                        onChange={(transitionType) => onChange({ ...state, transitionType })}
                        options={TRANSITION_OPTIONS}
                        disabled={disabled || playlist.length < 2}
                    />
                </div>
                <div className="space-y-1">
                    <label className="block text-[11px] opacity-75">转场时长（秒）</label>
                    <InputNumber
                        size="small"
                        className="w-full"
                        min={0.2}
                        max={1.5}
                        step={0.1}
                        value={state.transitionDuration}
                        onChange={(v) => onChange({ ...state, transitionDuration: typeof v === "number" ? v : 0.5 })}
                        disabled={disabled || state.transitionType === "none" || playlist.length < 2}
                    />
                </div>
            </div>

            {playlist.length > 0 ? (
                <div className="space-y-1.5">
                    <div className="flex flex-wrap items-center justify-between gap-2 text-[11px] opacity-75">
                        <span>逐镜入出点裁剪与字幕（自动产出标准 subtitles.srt）</span>
                        <div className="flex items-center gap-2">
                            {hasStoryboardSubtitles ? (
                                <Button size="small" onClick={handlePrefillSubtitlesFromStoryboard} disabled={disabled}>
                                    从剧本一键填入字幕
                                </Button>
                            ) : null}
                            <Checkbox
                                checked={state.burnSubtitles}
                                onChange={(e) => onChange({ ...state, burnSubtitles: e.target.checked })}
                                disabled={disabled || estimate.subtitleCount === 0}
                            >
                                <span className="text-[11px]">精剪成片烧录硬字幕</span>
                            </Checkbox>
                        </div>
                    </div>
                    <div className="space-y-1.5 max-h-56 overflow-y-auto pr-1">
                        {playlist.map((clip, idx) => {
                            const draft = state.clipDrafts[clip.sequenceItemId] ?? {};
                            const maxDur = clip.durationSeconds ?? FALLBACK_CLIP_DURATION;
                            return (
                                <div key={clip.sequenceItemId} className="rounded border bg-white/80 dark:bg-stone-950/50 p-2 space-y-1.5">
                                    <div className="flex flex-wrap items-center justify-between gap-1 text-xs">
                                        <span className="font-medium">{`镜${idx + 1} · ${clip.shotLabel}`}</span>
                                        <span className="text-[11px] opacity-70">{`原片 ${formatHNDuration(clip.durationSeconds)}`}</span>
                                    </div>
                                    <div className="grid grid-cols-1 gap-1.5 sm:grid-cols-12 items-center">
                                        <div className="sm:col-span-3 flex items-center gap-1">
                                            <span className="text-[11px] opacity-70 shrink-0">入点</span>
                                            <InputNumber
                                                size="small"
                                                className="w-full"
                                                min={0}
                                                max={Math.max(0, maxDur - 0.2)}
                                                step={0.1}
                                                placeholder="0.0"
                                                value={draft.trimIn ?? null}
                                                onChange={(v) => updateClipDraft(clip.sequenceItemId, { trimIn: v })}
                                                disabled={disabled}
                                            />
                                        </div>
                                        <div className="sm:col-span-3 flex items-center gap-1">
                                            <span className="text-[11px] opacity-70 shrink-0">出点</span>
                                            <InputNumber
                                                size="small"
                                                className="w-full"
                                                min={0.2}
                                                max={maxDur}
                                                step={0.1}
                                                placeholder={maxDur.toFixed(1)}
                                                value={draft.trimOut ?? null}
                                                onChange={(v) => updateClipDraft(clip.sequenceItemId, { trimOut: v })}
                                                disabled={disabled}
                                            />
                                        </div>
                                        <div className="sm:col-span-6">
                                            <Input
                                                size="small"
                                                maxLength={200}
                                                placeholder="可选：该镜头字幕文本"
                                                value={draft.subtitleText ?? ""}
                                                onChange={(e) => updateClipDraft(clip.sequenceItemId, { subtitleText: e.target.value })}
                                                disabled={disabled}
                                            />
                                        </div>
                                    </div>
                                </div>
                            );
                        })}
                    </div>
                </div>
            ) : null}

            <div className="space-y-2 border-t pt-2">
                <div className="flex flex-wrap items-center justify-between gap-2">
                    <span className="text-xs font-medium inline-flex items-center gap-1.5">
                        <Music className="size-3.5" />
                        旁白 / BGM 音频轨混音（WAV / MP3 / M4A / AAC）
                    </span>
                    <div>
                        <input
                            ref={fileInputRef}
                            type="file"
                            accept=".wav,.mp3,.m4a,.aac,audio/*"
                            className="hidden"
                            onChange={(e) => void handleUploadAudio(e.target.files?.[0])}
                        />
                        <Button
                            size="small"
                            icon={<Upload className="size-3.5" />}
                            loading={uploading}
                            disabled={disabled || !hnProjectId || uploading}
                            onClick={() => fileInputRef.current?.click()}
                        >
                            上传本地音频
                        </Button>
                    </div>
                </div>

                {audioAssets.length > 0 ? (
                    <div className="flex flex-wrap gap-1.5">
                        {audioAssets.map((asset) => {
                            const isPlaying = playingAudioId === asset.audioId;
                            return (
                                <div key={asset.audioId} className="inline-flex items-center gap-1 rounded border px-2 py-0.5 text-[11px] bg-white dark:bg-stone-950">
                                    <span>{asset.label}</span>
                                    {asset.durationSeconds ? <span className="opacity-60">{formatHNDuration(asset.durationSeconds)}</span> : null}
                                    <Button
                                        size="small"
                                        type="text"
                                        className="px-1"
                                        icon={isPlaying ? <Square className="size-3" /> : <Play className="size-3" />}
                                        onClick={() => void handleTogglePlayAudio(asset.audioId)}
                                    />
                                    <Button
                                        size="small"
                                        type="text"
                                        danger
                                        className="px-1"
                                        loading={deletingId === asset.audioId}
                                        icon={<Trash2 className="size-3" />}
                                        onClick={() => void handleDeleteAudio(asset.audioId)}
                                    />
                                </div>
                            );
                        })}
                    </div>
                ) : (
                    <p className="text-[11px] opacity-65">尚无项目音频素材；上传后可分别绑定为 BGM 铺底音乐或旁白轨道，并自动写入 FCPXML 与 FFmpeg 混音。</p>
                )}

                {playingAudioId && audioPreviewUrl ? (
                    <audio controls autoPlay src={audioPreviewUrl} className="w-full h-8" />
                ) : null}

                {audioError ? (
                    <p role="alert" className="text-xs text-red-500">
                        {audioError}
                    </p>
                ) : null}

                <div className="grid grid-cols-1 gap-2 sm:grid-cols-3">
                    <div className="space-y-1">
                        <label className="block text-[11px] opacity-75">视频原声音量（0–1.5）</label>
                        <InputNumber
                            size="small"
                            className="w-full"
                            min={0}
                            max={1.5}
                            step={0.1}
                            value={state.originalVolume}
                            onChange={(v) => onChange({ ...state, originalVolume: typeof v === "number" ? v : 1.0 })}
                            disabled={disabled}
                        />
                    </div>
                    <div className="space-y-1">
                        <label className="block text-[11px] opacity-75">BGM 音乐轨</label>
                        <Select<string>
                            size="small"
                            className="w-full"
                            value={state.bgmAudioId ?? ""}
                            onChange={(v) => onChange({ ...state, bgmAudioId: v || undefined })}
                            options={audioSelectOptions}
                            disabled={disabled}
                        />
                    </div>
                    <div className="space-y-1">
                        <label className="block text-[11px] opacity-75">BGM 音量 / 循环</label>
                        <div className="flex items-center gap-1.5">
                            <InputNumber
                                size="small"
                                className="w-20"
                                min={0}
                                max={1.5}
                                step={0.05}
                                value={state.bgmVolume}
                                onChange={(v) => onChange({ ...state, bgmVolume: typeof v === "number" ? v : 0.35 })}
                                disabled={disabled || !state.bgmAudioId}
                            />
                            <Checkbox
                                checked={state.bgmLoop}
                                onChange={(e) => onChange({ ...state, bgmLoop: e.target.checked })}
                                disabled={disabled || !state.bgmAudioId}
                            >
                                <span className="text-[11px]">循环</span>
                            </Checkbox>
                        </div>
                    </div>
                </div>

                <div className="grid grid-cols-1 gap-2 sm:grid-cols-3">
                    <div className="space-y-1">
                        <label className="block text-[11px] opacity-75">旁白轨（Voiceover）</label>
                        <Select<string>
                            size="small"
                            className="w-full"
                            value={state.voiceoverAudioId ?? ""}
                            onChange={(v) => onChange({ ...state, voiceoverAudioId: v || undefined })}
                            options={audioSelectOptions}
                            disabled={disabled}
                        />
                    </div>
                    <div className="space-y-1">
                        <label className="block text-[11px] opacity-75">旁白音量（0–1.5）</label>
                        <InputNumber
                            size="small"
                            className="w-full"
                            min={0}
                            max={1.5}
                            step={0.1}
                            value={state.voiceoverVolume}
                            onChange={(v) => onChange({ ...state, voiceoverVolume: typeof v === "number" ? v : 1.0 })}
                            disabled={disabled || !state.voiceoverAudioId}
                        />
                    </div>
                    <div className="space-y-1">
                        <label className="block text-[11px] opacity-75">旁白起始偏移（秒）</label>
                        <InputNumber
                            size="small"
                            className="w-full"
                            min={0}
                            max={3600}
                            step={0.2}
                            value={state.voiceoverOffsetSeconds}
                            onChange={(v) => onChange({ ...state, voiceoverOffsetSeconds: typeof v === "number" ? v : 0 })}
                            disabled={disabled || !state.voiceoverAudioId}
                        />
                    </div>
                </div>
            </div>

            {estimate.validationError ? (
                <p role="alert" className="text-xs text-red-500">
                    {estimate.validationError}
                </p>
            ) : null}
        </div>
    );
}
