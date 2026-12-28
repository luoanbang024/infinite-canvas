"use client";

import { useEffect, useMemo, useRef, useState } from "react";
import { Alert, Button, Input, InputNumber, Select, Tag } from "antd";
import { ArrowDown, ArrowUp, CheckCircle2, Clapperboard, Copy, FileJson, Plus, Sparkles, Trash2 } from "lucide-react";
import type { HNHandoffAspectRatio } from "@/services/hn/local-handoff";
import {
    applyHNStoryboard,
    breakdownHNStoryboard,
    fetchHNStoryboardStatus,
    GEMINI_WEB_STORYBOARD_PROMPT_TEMPLATE,
    importHNStoryboard,
    type HNGeminiCLIModel,
    type HNGeminiCLIProfileId,
    type HNGeminiCLIStatus,
    type HNStoryboardDraft,
    type HNStoryboardShot,
} from "@/services/hn/local-storyboard";

const MODEL_OPTIONS: Array<{ label: string; value: HNGeminiCLIModel }> = [
    { label: "gemini-2.5-pro（推荐 · Pro 精拆）", value: "gemini-2.5-pro" },
    { label: "auto（CLI 自动路由）", value: "auto" },
    { label: "gemini-3.5-flash（快速拆镜）", value: "gemini-3.5-flash" },
    { label: "gemini-3.1-flash-lite（极速轻量）", value: "gemini-3.1-flash-lite" },
];

const ASPECT_OPTIONS: Array<{ label: string; value: HNHandoffAspectRatio }> = [
    { label: "16:9 横屏", value: "16:9" },
    { label: "9:16 竖屏", value: "9:16" },
    { label: "1:1 方屏", value: "1:1" },
];

export function HNStoryboardBreakdownPanel({
    hnProjectId,
    panelActive = true,
    onApplied,
    onDraftChanged,
    request,
}: {
    hnProjectId: string | null;
    panelActive?: boolean;
    onApplied?: () => void;
    onDraftChanged?: (draft: HNStoryboardDraft | null) => void;
    request?: typeof fetch;
}) {
    const [cliStatus, setCliStatus] = useState<HNGeminiCLIStatus | null>(null);
    const [loadingStatus, setLoadingStatus] = useState(false);
    const [statusError, setStatusError] = useState<string | null>(null);

    const [scriptText, setScriptText] = useState("");
    const [targetShotCount, setTargetShotCount] = useState(5);
    const [aspectRatio, setAspectRatio] = useState<HNHandoffAspectRatio>("16:9");
    const [styleHint, setStyleHint] = useState("电影感自然光影，写实质感");
    const [model, setModel] = useState<HNGeminiCLIModel>("gemini-2.5-pro");
    const [profile, setProfile] = useState<HNGeminiCLIProfileId>("pro-1");

    const [showImportBox, setShowImportBox] = useState(false);
    const [rawImportJson, setRawImportJson] = useState("");
    const [copiedHint, setCopiedHint] = useState<string | null>(null);

    const [draftTitle, setDraftTitle] = useState("AI 分镜脚本");
    const [draftSource, setDraftSource] = useState<string>("gemini-cli");
    const [shots, setShots] = useState<HNStoryboardShot[]>([]);

    const [runningBreakdown, setRunningBreakdown] = useState(false);
    const [runningImport, setRunningImport] = useState(false);
    const [runningApply, setRunningApply] = useState(false);
    const [actionError, setActionError] = useState<string | null>(null);
    const [applyNotice, setApplyNotice] = useState<string | null>(null);

    const mountedRef = useRef(true);
    const projectSeqRef = useRef(0);
    const opInFlightRef = useRef(false);
    const copyTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
    const onDraftChangedRef = useRef(onDraftChanged);
    onDraftChangedRef.current = onDraftChanged;
    const onAppliedRef = useRef(onApplied);
    onAppliedRef.current = onApplied;

    useEffect(() => {
        mountedRef.current = true;
        return () => {
            mountedRef.current = false;
            projectSeqRef.current++;
            opInFlightRef.current = false;
            if (copyTimerRef.current) {
                clearTimeout(copyTimerRef.current);
                copyTimerRef.current = null;
            }
        };
    }, []);

    useEffect(() => {
        const seq = ++projectSeqRef.current;
        opInFlightRef.current = false;
        if (copyTimerRef.current) {
            clearTimeout(copyTimerRef.current);
            copyTimerRef.current = null;
        }
        setCliStatus(null);
        setStatusError(null);
        setActionError(null);
        setApplyNotice(null);
        setCopiedHint(null);
        setScriptText("");
        setRawImportJson("");
        setShowImportBox(false);
        setAspectRatio("16:9");
        setStyleHint("电影感自然光影，写实质感");
        setDraftSource("gemini-cli");
        setRunningBreakdown(false);
        setRunningImport(false);
        setRunningApply(false);
        setShots([]);
        setDraftTitle("AI 分镜脚本");
        onDraftChangedRef.current?.(null);

        if (!panelActive || !hnProjectId) {
            setLoadingStatus(false);
            return;
        }

        setLoadingStatus(true);
        void (async () => {
            try {
                const res = await fetchHNStoryboardStatus({ projectId: hnProjectId }, { request });
                if (!mountedRef.current || projectSeqRef.current !== seq) return;
                setCliStatus(res.cli);
                const authed = res.cli.profiles.find((p) => p.authenticated);
                if (authed) {
                    setProfile(authed.id);
                }
                if (res.draft) {
                    setDraftTitle(res.draft.title);
                    setAspectRatio(res.draft.aspectRatio);
                    if (res.draft.styleHint) setStyleHint(res.draft.styleHint);
                    setDraftSource(res.draft.source);
                    setShots(res.draft.shots);
                    onDraftChangedRef.current?.(res.draft);
                }
            } catch (err) {
                if (!mountedRef.current || projectSeqRef.current !== seq) return;
                setStatusError(err instanceof Error ? err.message : "无法读取 Gemini CLI 状态");
            } finally {
                if (mountedRef.current && projectSeqRef.current === seq) {
                    setLoadingStatus(false);
                }
            }
        })();
    }, [hnProjectId, panelActive, request]);

    const activeProfile = useMemo(
        () => cliStatus?.profiles.find((p) => p.id === profile) ?? null,
        [cliStatus, profile]
    );

    const loginCommand = `powershell.exe -NoProfile -ExecutionPolicy Bypass -File tools\\dev\\login_gemini_cli.ps1 -Profile ${profile}`;

    const copyText = async (text: string, label: string) => {
        const seq = projectSeqRef.current;
        if (typeof navigator === "undefined" || !navigator.clipboard?.writeText) {
            setActionError("当前环境不支持自动复制，请手动选中复制。");
            return;
        }
        try {
            await navigator.clipboard.writeText(text);
            if (!mountedRef.current || projectSeqRef.current !== seq) return;
            setCopiedHint(label);
            if (copyTimerRef.current) clearTimeout(copyTimerRef.current);
            copyTimerRef.current = setTimeout(() => {
                copyTimerRef.current = null;
                if (mountedRef.current && projectSeqRef.current === seq) {
                    setCopiedHint(null);
                }
            }, 1800);
        } catch {
            if (mountedRef.current && projectSeqRef.current === seq) {
                setActionError("复制到剪贴板失败。");
            }
        }
    };

    const handleBreakdown = async () => {
        if (!hnProjectId || !panelActive || opInFlightRef.current) return;
        const seq = projectSeqRef.current;
        opInFlightRef.current = true;
        setRunningBreakdown(true);
        setActionError(null);
        setApplyNotice(null);
        try {
            const draft = await breakdownHNStoryboard(
                {
                    projectId: hnProjectId,
                    scriptText,
                    targetShotCount,
                    aspectRatio,
                    styleHint,
                    model,
                    profile,
                },
                { request }
            );
            if (!mountedRef.current || projectSeqRef.current !== seq) return;
            setDraftTitle(draft.title);
            setDraftSource(draft.source);
            setShots(draft.shots);
            onDraftChangedRef.current?.(draft);
        } catch (err) {
            if (!mountedRef.current || projectSeqRef.current !== seq) return;
            setActionError(err instanceof Error ? err.message : "Gemini CLI 拆镜失败");
        } finally {
            if (projectSeqRef.current === seq) {
                opInFlightRef.current = false;
                if (mountedRef.current) setRunningBreakdown(false);
            }
        }
    };

    const handleImport = async () => {
        if (!hnProjectId || !panelActive || opInFlightRef.current) return;
        const seq = projectSeqRef.current;
        opInFlightRef.current = true;
        setRunningImport(true);
        setActionError(null);
        setApplyNotice(null);
        try {
            const draft = await importHNStoryboard(
                {
                    projectId: hnProjectId,
                    rawJson: rawImportJson,
                    aspectRatio,
                    styleHint,
                },
                { request }
            );
            if (!mountedRef.current || projectSeqRef.current !== seq) return;
            setDraftTitle(draft.title);
            setDraftSource(draft.source);
            setShots(draft.shots);
            setShowImportBox(false);
            setRawImportJson("");
            onDraftChangedRef.current?.(draft);
        } catch (err) {
            if (!mountedRef.current || projectSeqRef.current !== seq) return;
            setActionError(err instanceof Error ? err.message : "导入分镜 JSON 失败");
        } finally {
            if (projectSeqRef.current === seq) {
                opInFlightRef.current = false;
                if (mountedRef.current) setRunningImport(false);
            }
        }
    };

    const handleApply = async () => {
        if (!hnProjectId || !panelActive || shots.length === 0 || opInFlightRef.current) return;
        const seq = projectSeqRef.current;
        opInFlightRef.current = true;
        setRunningApply(true);
        setActionError(null);
        setApplyNotice(null);
        try {
            const res = await applyHNStoryboard(
                {
                    projectId: hnProjectId,
                    title: draftTitle,
                    aspectRatio,
                    styleHint,
                    source: draftSource,
                    model: draftSource === "gemini-cli" ? model : "",
                    profile: draftSource === "gemini-cli" ? profile : "",
                    shots,
                },
                { request }
            );
            if (!mountedRef.current || projectSeqRef.current !== seq) return;
            setShots(res.draft.shots);
            setApplyNotice(
                `已批量建立 ${res.appliedCount} 个镜头并完成 ${res.preparedCount} 条本地冻结准备（零云端扣费）；可前往「镜头与成片挑选」按需生成视频，字幕已同步可供精剪一键填入。`
            );
            onDraftChangedRef.current?.(res.draft);
            onAppliedRef.current?.();
        } catch (err) {
            if (!mountedRef.current || projectSeqRef.current !== seq) return;
            setActionError(err instanceof Error ? err.message : "批量建镜失败");
        } finally {
            if (projectSeqRef.current === seq) {
                opInFlightRef.current = false;
                if (mountedRef.current) setRunningApply(false);
            }
        }
    };

    const updateShot = (idx: number, patch: Partial<HNStoryboardShot>) => {
        setShots((prev) => prev.map((s, i) => (i === idx ? { ...s, ...patch } : s)));
    };

    const moveShot = (idx: number, delta: -1 | 1) => {
        setShots((prev) => {
            const nextIdx = idx + delta;
            if (nextIdx < 0 || nextIdx >= prev.length) return prev;
            const copy = [...prev];
            const [item] = copy.splice(idx, 1);
            copy.splice(nextIdx, 0, item);
            return copy.map((s, i) => ({ ...s, shotIndex: i + 1 }));
        });
    };

    const removeShot = (idx: number) => {
        setShots((prev) => prev.filter((_, i) => i !== idx).map((s, i) => ({ ...s, shotIndex: i + 1 })));
    };

    const addEmptyShot = () => {
        setShots((prev) => [
            ...prev,
            {
                shotIndex: prev.length + 1,
                title: `镜头 ${prev.length + 1}`,
                visualPrompt: "",
                cameraMotion: "缓慢推进",
                durationSeconds: 5,
                subtitleText: "",
            },
        ]);
    };

    const profileOptions = useMemo(
        () =>
            (cliStatus?.profiles ?? [
                { id: "default" as const, label: "默认账号", authenticated: false },
                { id: "pro-1" as const, label: "Pro 账号 1", authenticated: false },
                { id: "pro-2" as const, label: "Pro 账号 2", authenticated: false },
            ]).map((p) => ({
                label: `${p.label}${p.authenticated ? "（已登录）" : "（未登录）"}`,
                value: p.id,
            })),
        [cliStatus]
    );

    const busy = runningBreakdown || runningImport || runningApply;

    return (
        <div className="space-y-3 text-sm" data-hn-storyboard-panel="1">
            <div className="flex flex-wrap items-center justify-between gap-2">
                <div className="font-medium inline-flex items-center gap-1.5">
                    <Clapperboard className="size-4" />
                    剧本自动拆镜（Gemini CLI Pro 额度 / 网页导入）
                </div>
                <div className="flex items-center gap-1.5 text-xs">
                    {cliStatus?.available ? (
                        activeProfile?.authenticated ? (
                            <Tag color="green" className="m-0">Gemini CLI 已登录就绪</Tag>
                        ) : (
                            <Tag color="gold" className="m-0">Gemini CLI 已安装 · 当前档位未登录</Tag>
                        )
                    ) : cliStatus?.available === false ? (
                        <Tag color="orange" className="m-0">未检测到 Gemini CLI（可用网页 JSON 导入）</Tag>
                    ) : loadingStatus ? (
                        <Tag className="m-0">正在检测 Gemini CLI…</Tag>
                    ) : null}
                </div>
            </div>

            {cliStatus?.available && activeProfile && !activeProfile.authenticated ? (
                <Alert
                    type="info"
                    showIcon
                    title={`账号档位「${activeProfile.label}」尚未完成 Google Pro 登录`}
                    description={
                        <div className="space-y-1.5 text-xs">
                            <p>在终端运行一次下方命令，选择「Login with Google」绑定您的 Google AI Pro 账号（不消耗 API Key / GCP 账单）：</p>
                            <div className="flex flex-wrap items-center justify-between gap-2 rounded bg-stone-100 px-2 py-1 dark:bg-stone-900">
                                <code className="break-all">{loginCommand}</code>
                                <Button
                                    size="small"
                                    icon={<Copy className="size-3" />}
                                    onClick={() => void copyText(loginCommand, "login")}
                                >
                                    {copiedHint === "login" ? "已复制" : "复制命令"}
                                </Button>
                            </div>
                        </div>
                    }
                />
            ) : null}

            <div className="rounded border p-3 space-y-2.5">
                <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
                    <div className="space-y-1">
                        <label className="block text-xs opacity-75">Gemini CLI 账号档位（多 Pro 账号隔离）</label>
                        <Select<HNGeminiCLIProfileId>
                            size="small"
                            className="w-full"
                            value={profile}
                            onChange={setProfile}
                            options={profileOptions}
                            disabled={busy}
                        />
                    </div>
                    <div className="space-y-1">
                        <label className="block text-xs opacity-75">拆镜模型</label>
                        <Select<HNGeminiCLIModel>
                            size="small"
                            className="w-full"
                            value={model}
                            onChange={setModel}
                            options={MODEL_OPTIONS}
                            disabled={busy}
                        />
                    </div>
                </div>

                <div className="grid grid-cols-1 gap-2 sm:grid-cols-3">
                    <div className="space-y-1">
                        <label className="block text-xs opacity-75">目标镜头数（2–16）</label>
                        <InputNumber
                            size="small"
                            className="w-full"
                            min={2}
                            max={16}
                            value={targetShotCount}
                            onChange={(v) => setTargetShotCount(typeof v === "number" ? v : 5)}
                            disabled={busy}
                        />
                    </div>
                    <div className="space-y-1">
                        <label className="block text-xs opacity-75">画幅比例</label>
                        <Select<HNHandoffAspectRatio>
                            size="small"
                            className="w-full"
                            value={aspectRatio}
                            onChange={setAspectRatio}
                            options={ASPECT_OPTIONS}
                            disabled={busy}
                        />
                    </div>
                    <div className="space-y-1">
                        <label className="block text-xs opacity-75">视觉风格提示</label>
                        <Input
                            size="small"
                            maxLength={300}
                            value={styleHint}
                            onChange={(e) => setStyleHint(e.target.value)}
                            placeholder="例如：柯达 2383 电影感"
                            disabled={busy}
                        />
                    </div>
                </div>

                <div className="space-y-1">
                    <label className="block text-xs opacity-75">剧本或故事梗概（将通过安全 stdin 传给只读模式 Gemini CLI）</label>
                    <Input.TextArea
                        rows={4}
                        maxLength={20000}
                        value={scriptText}
                        onChange={(e) => setScriptText(e.target.value)}
                        placeholder="输入您的短片故事梗概、分场剧本或独白文案（至少 10 字）…"
                        disabled={busy}
                    />
                </div>

                <div className="flex flex-wrap items-center justify-between gap-2">
                    <div className="flex flex-wrap items-center gap-1.5">
                        <Button
                            size="small"
                            icon={<FileJson className="size-3.5" />}
                            onClick={() => setShowImportBox((v) => !v)}
                            disabled={busy}
                        >
                            {showImportBox ? "收起网页 JSON 导入" : "从 Gemini 网页导入 JSON"}
                        </Button>
                        <Button
                            size="small"
                            icon={<Copy className="size-3.5" />}
                            onClick={() => void copyText(GEMINI_WEB_STORYBOARD_PROMPT_TEMPLATE, "template")}
                        >
                            {copiedHint === "template" ? "已复制网页提示词" : "复制网页拆镜模板"}
                        </Button>
                    </div>
                    <Button
                        size="small"
                        type="primary"
                        icon={<Sparkles className="size-3.5" />}
                        loading={runningBreakdown}
                        disabled={!hnProjectId || busy || scriptText.trim().length < 10}
                        onClick={() => void handleBreakdown()}
                    >
                        调用 Gemini CLI 自动拆镜
                    </Button>
                </div>

                {showImportBox ? (
                    <div className="space-y-2 border-t pt-2">
                        <Input.TextArea
                            rows={4}
                            value={rawImportJson}
                            onChange={(e) => setRawImportJson(e.target.value)}
                            placeholder='粘贴 Gemini 网页版输出的 JSON（支持直接带 ```json 代码块或纯数组）…'
                            disabled={busy}
                        />
                        <div className="flex justify-end">
                            <Button
                                size="small"
                                type="primary"
                                loading={runningImport}
                                disabled={!hnProjectId || busy || !rawImportJson.trim()}
                                onClick={() => void handleImport()}
                            >
                                解析并载入分镜表
                            </Button>
                        </div>
                    </div>
                ) : null}
            </div>

            {statusError ? (
                <p role="alert" className="text-xs text-red-500">
                    {statusError}
                </p>
            ) : null}
            {actionError ? (
                <p role="alert" className="text-xs text-red-500">
                    {actionError}
                </p>
            ) : null}
            {applyNotice ? <Alert type="success" showIcon title={applyNotice} /> : null}

            <div className="space-y-2">
                <div className="flex flex-wrap items-center justify-between gap-2">
                    <div className="flex items-center gap-2">
                        <span className="font-medium text-xs">{`分镜审核表（共 ${shots.length} 镜）`}</span>
                        {shots.length > 0 ? (
                            <Input
                                size="small"
                                className="w-44"
                                maxLength={80}
                                value={draftTitle}
                                onChange={(e) => setDraftTitle(e.target.value)}
                                disabled={busy}
                            />
                        ) : null}
                    </div>
                    <div className="flex items-center gap-1.5">
                        <Button size="small" icon={<Plus className="size-3.5" />} onClick={addEmptyShot} disabled={busy || shots.length >= 24}>
                            加一镜
                        </Button>
                        <Button
                            size="small"
                            type="primary"
                            icon={<CheckCircle2 className="size-3.5" />}
                            loading={runningApply}
                            disabled={!hnProjectId || busy || shots.length === 0 || shots.some((s) => !s.visualPrompt.trim())}
                            onClick={() => void handleApply()}
                        >
                            一键批量建镜并本地准备
                        </Button>
                    </div>
                </div>

                {shots.length === 0 ? (
                    <p className="rounded border border-dashed p-3 text-xs opacity-70">
                        输入剧本点击「调用 Gemini CLI 自动拆镜」，或粘贴 Gemini 网页版分镜 JSON；拆出的镜头可在此逐条修改提示词、时长与字幕，确认后再一键批量建镜（严格零云端生片扣费）。
                    </p>
                ) : (
                    <div className="space-y-2 max-h-96 overflow-y-auto pr-1">
                        {shots.map((shot, idx) => (
                            <div key={`${shot.appliedNodeId || "draft"}-${idx}`} className="rounded border p-2.5 space-y-2">
                                <div className="flex flex-wrap items-center justify-between gap-1.5">
                                    <div className="flex items-center gap-1.5">
                                        <Tag className="m-0">{`镜${idx + 1}`}</Tag>
                                        <Input
                                            size="small"
                                            className="w-36"
                                            maxLength={80}
                                            value={shot.title}
                                            onChange={(e) => updateShot(idx, { title: e.target.value })}
                                            placeholder="镜头标题"
                                            disabled={busy}
                                        />
                                        <InputNumber
                                            size="small"
                                            className="w-20"
                                            min={4}
                                            max={10}
                                            suffix="s"
                                            value={shot.durationSeconds}
                                            onChange={(v) => updateShot(idx, { durationSeconds: typeof v === "number" ? v : 5 })}
                                            disabled={busy}
                                        />
                                        {shot.appliedGenerationId ? <Tag color="green" className="m-0">已冻结</Tag> : null}
                                    </div>
                                    <div className="flex items-center gap-1">
                                        <Button size="small" type="text" icon={<ArrowUp className="size-3.5" />} disabled={busy || idx === 0} onClick={() => moveShot(idx, -1)} />
                                        <Button size="small" type="text" icon={<ArrowDown className="size-3.5" />} disabled={busy || idx === shots.length - 1} onClick={() => moveShot(idx, 1)} />
                                        <Button size="small" type="text" danger icon={<Trash2 className="size-3.5" />} disabled={busy} onClick={() => removeShot(idx)} />
                                    </div>
                                </div>
                                <Input.TextArea
                                    rows={2}
                                    maxLength={1500}
                                    value={shot.visualPrompt}
                                    onChange={(e) => updateShot(idx, { visualPrompt: e.target.value })}
                                    placeholder="画面提示词（主体、景别、光影、动作细节）"
                                    disabled={busy}
                                />
                                <div className="grid grid-cols-1 gap-1.5 sm:grid-cols-2">
                                    <Input
                                        size="small"
                                        maxLength={120}
                                        value={shot.cameraMotion ?? ""}
                                        onChange={(e) => updateShot(idx, { cameraMotion: e.target.value })}
                                        placeholder="运镜（如：缓慢推进 / 航拍俯视）"
                                        disabled={busy}
                                    />
                                    <Input
                                        size="small"
                                        maxLength={200}
                                        value={shot.subtitleText ?? ""}
                                        onChange={(e) => updateShot(idx, { subtitleText: e.target.value })}
                                        placeholder="字幕 / 旁白（自动供精剪面板填入）"
                                        disabled={busy}
                                    />
                                </div>
                            </div>
                        ))}
                    </div>
                )}
            </div>
        </div>
    );
}
