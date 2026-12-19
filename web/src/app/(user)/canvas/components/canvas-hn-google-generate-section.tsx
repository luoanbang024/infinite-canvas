"use client";

import { useCallback, useEffect, useRef, useState } from "react";
import { App, Button, Divider } from "antd";
import {
    fetchHNGenerationExecution,
    fetchHNProviderStatus,
    HN_GOOGLE_PROVIDER_IDENTITY,
    pollAndArchiveHNTask,
    submitHNGeneration,
    type HNGenerationExecutionState,
    type HNProviderPollArchiveOutcome,
    type HNVideoProviderStatus,
} from "@/services/hn/local-provider";

type Props = {
    hnProjectId: string;
    generationId: string;
    request?: typeof fetch;
    onStateChanged?: () => void;
};

export type HNGoogleActiveAction = "submit" | "poll" | null;

export function HNGoogleGeneratePanel({
    provider,
    execution,
    pollOutcome,
    activeAction,
    error,
    onSubmit,
    onPoll,
}: {
    provider: HNVideoProviderStatus | null;
    execution: HNGenerationExecutionState | null;
    pollOutcome: HNProviderPollArchiveOutcome | null;
    activeAction: HNGoogleActiveAction;
    error: string | null;
    onSubmit: () => void;
    onPoll: () => void;
}) {
    const busy = activeAction !== null;
    const archived = pollOutcome?.archive ?? execution?.archive;
    const bindingId = pollOutcome?.taskBindingId ?? execution?.taskBindingId;
    const submissionState = execution?.submissionState ?? "PREPARED";
    const terminalFailure = Boolean(execution?.errorClass) || Boolean(pollOutcome?.terminal && !archived);
    const canSubmit = Boolean(provider?.configured) && submissionState === "PREPARED" && !bindingId && !busy;
    const canPoll = Boolean(provider?.configured) && Boolean(bindingId) && !archived && !terminalFailure && !busy;

    return (
        <div className="space-y-2 text-sm" data-hn-provider-panel="google">
            <div className="font-medium">云端视频生成与自动归档（后端 ADC）</div>
            <p className="text-xs opacity-80">
                {provider?.configured
                    ? `后端已就绪：${provider.defaultModel} · 交付模式 ${provider.deliveryMode}（凭据仅留存后端，浏览器零接触）`
                    : "后端 Google Provider 尚未配置（需在后端环境变量设置 HN_GOOGLE_PROJECT_ID 与本机 ADC）。"}
            </p>
            {execution ? (
                <p className="text-xs">
                    当前状态：{execution.submissionState}
                    {execution.providerTaskId ? ` · 任务 ID：${execution.providerTaskId}` : ""}
                    {execution.errorClass ? ` · 终止原因：${execution.errorClass}` : ""}
                </p>
            ) : null}
            {pollOutcome && !archived ? (
                <p className="text-xs">
                    最新轮询：{pollOutcome.state}
                    {pollOutcome.safeFailureClass ? `（${pollOutcome.safeFailureClass}）` : ""}
                </p>
            ) : null}
            {archived ? (
                <p className="text-xs text-emerald-500">
                    已自动原子归档：ResultID {archived.resultId} · SHA-256 {archived.sha256.slice(0, 12)} · {archived.byteLength} 字节
                </p>
            ) : null}
            {error ? (
                <p role="alert" className="text-xs text-red-500">
                    {error}
                </p>
            ) : null}
            <div className="flex flex-wrap gap-2">
                <Button size="small" type="primary" disabled={!canSubmit} loading={activeAction === "submit"} onClick={onSubmit}>
                    单次提交生成
                </Button>
                <Button size="small" disabled={!canPoll} loading={activeAction === "poll"} onClick={onPoll}>
                    刷新状态并自动归档
                </Button>
            </div>
        </div>
    );
}

export function CanvasHNGoogleGenerateSection({ hnProjectId, generationId, request, onStateChanged }: Props) {
    const { modal } = App.useApp();
    const [provider, setProvider] = useState<HNVideoProviderStatus | null>(null);
    const [execution, setExecution] = useState<HNGenerationExecutionState | null>(null);
    const [pollOutcome, setPollOutcome] = useState<HNProviderPollArchiveOutcome | null>(null);
    const [activeAction, setActiveAction] = useState<HNGoogleActiveAction>(null);
    const [error, setError] = useState<string | null>(null);

    const mountedRef = useRef(true);
    const targetSeqRef = useRef(0);
    const inFlightRef = useRef(false);
    const confirmingRef = useRef(false);

    useEffect(() => {
        mountedRef.current = true;
        return () => {
            mountedRef.current = false;
        };
    }, []);

    const refresh = useCallback(
        async (seq: number, options: { preserveError?: boolean } = {}) => {
            try {
                const [statusRes, execRes] = await Promise.all([
                    fetchHNProviderStatus({ request }),
                    fetchHNGenerationExecution({ projectId: hnProjectId, generationId }, { request }),
                ]);
                if (!mountedRef.current || targetSeqRef.current !== seq) return;
                const google = statusRes.providers.find((p) => p.providerIdentity === HN_GOOGLE_PROVIDER_IDENTITY) ?? null;
                setProvider(google);
                setExecution(execRes);
                if (!options.preserveError) {
                    setError(null);
                }
            } catch (err) {
                if (!mountedRef.current || targetSeqRef.current !== seq) return;
                if (!options.preserveError) {
                    setError(err instanceof Error ? err.message : "无法读取后端生成状态");
                }
            }
        },
        [hnProjectId, generationId, request]
    );

    useEffect(() => {
        const seq = ++targetSeqRef.current;
        inFlightRef.current = false;
        confirmingRef.current = false;
        setActiveAction(null);
        setExecution(null);
        setPollOutcome(null);
        setError(null);
        void refresh(seq);
    }, [refresh]);

    const handleSubmit = () => {
        if (inFlightRef.current || confirmingRef.current) return;
        confirmingRef.current = true;
        const seq = targetSeqRef.current;
        modal.confirm({
            title: "确认单次提交至云端生成",
            content: "将使用当前冻结的 Generation 向后端 Google Provider 发起严格单次提交（零自动重试）。是否继续？",
            okText: "确认提交",
            cancelText: "取消",
            onCancel: () => {
                if (targetSeqRef.current === seq) {
                    confirmingRef.current = false;
                }
            },
            onOk: async () => {
                if (targetSeqRef.current === seq) {
                    confirmingRef.current = false;
                }
                if (inFlightRef.current || !mountedRef.current || targetSeqRef.current !== seq) return;
                inFlightRef.current = true;
                setActiveAction("submit");
                setError(null);
                let submitFailed = false;
                try {
                    await submitHNGeneration(
                        { projectId: hnProjectId, generationId, providerIdentity: HN_GOOGLE_PROVIDER_IDENTITY },
                        { request }
                    );
                } catch (err) {
                    submitFailed = true;
                    if (mountedRef.current && targetSeqRef.current === seq) {
                        setError(err instanceof Error ? err.message : "提交失败");
                    }
                } finally {
                    await refresh(seq, { preserveError: submitFailed });
                    if (mountedRef.current && targetSeqRef.current === seq) {
                        setActiveAction(null);
                        onStateChanged?.();
                    }
                    if (targetSeqRef.current === seq) {
                        inFlightRef.current = false;
                    }
                }
            },
        });
    };

    const handlePoll = async () => {
        if (inFlightRef.current || confirmingRef.current) return;
        const bindingId = pollOutcome?.taskBindingId ?? execution?.taskBindingId;
        if (!bindingId) return;
        const seq = targetSeqRef.current;
        inFlightRef.current = true;
        setActiveAction("poll");
        setError(null);
        let pollFailed = false;
        try {
            const res = await pollAndArchiveHNTask({ projectId: hnProjectId, taskBindingId: bindingId }, { request });
            if (mountedRef.current && targetSeqRef.current === seq) {
                setPollOutcome(res);
            }
        } catch (err) {
            pollFailed = true;
            if (mountedRef.current && targetSeqRef.current === seq) {
                setError(err instanceof Error ? err.message : "状态刷新失败");
            }
        } finally {
            await refresh(seq, { preserveError: pollFailed });
            if (mountedRef.current && targetSeqRef.current === seq) {
                setActiveAction(null);
                onStateChanged?.();
            }
            if (targetSeqRef.current === seq) {
                inFlightRef.current = false;
            }
        }
    };

    return (
        <>
            <Divider className="my-3" />
            <HNGoogleGeneratePanel
                provider={provider}
                execution={execution}
                pollOutcome={pollOutcome}
                activeAction={activeAction}
                error={error}
                onSubmit={handleSubmit}
                onPoll={() => void handlePoll()}
            />
        </>
    );
}
