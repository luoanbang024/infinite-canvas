"use client";

import { useCallback, useEffect, useRef, useState } from "react";
import { App, Button, Divider, Drawer, Empty, Tabs, Tag } from "antd";
import { fetchHNWorkbenchSnapshot, type HNWorkbenchSnapshot } from "@/services/hn/local-workbench";
import { mapHNCanvasProjectId } from "./hn-local-canvas-prepare";
import { CanvasHNGoogleGenerateSection } from "./canvas-hn-google-generate-section";
import { CanvasHNLocalExportSection, CanvasHNLocalReorderSection, type ExportSectionProps, type ReorderSectionProps } from "./canvas-hn-local-sequence-section";
import { HNLocalSequenceReorderController, HN_REORDER_CONFIRMATION, HN_REORDER_CONTINUATION } from "./hn-local-canvas-sequence-reorder";
import { HNLocalSequenceExportController, HN_EXPORT_CONFIRMATION, HN_EXPORT_CONTINUATION } from "./hn-local-canvas-sequence-export";
import { computeMainSequenceDuration, formatHNDuration, HNShotTakeComparePanel } from "./canvas-hn-workbench-media";
import { HNProjectReferenceLibrary } from "./canvas-hn-reference-library";
import { HNJianyingDraftPanel, HNMainSequencePlaylistPlayer } from "./canvas-hn-sequence-preview";
import { HNStoryboardBreakdownPanel } from "./canvas-hn-storyboard-panel";
import type { HNStoryboardDraft } from "@/services/hn/local-storyboard";

export function HNWorkbenchOverviewPanel({
    hnProjectId,
    snapshot,
    loading,
    error,
    selectedGenerationId,
    onRefresh,
    onSelectGeneration,
    onOpenNodePrepare,
    onOpenNodeArchive,
    request,
    panelActive = true,
}: {
    hnProjectId: string | null;
    snapshot: HNWorkbenchSnapshot | null;
    loading: boolean;
    error: string | null;
    selectedGenerationId: string | null;
    onRefresh: () => void;
    onSelectGeneration: (generationId: string) => void;
    onOpenNodePrepare?: (nodeId: string) => void;
    onOpenNodeArchive?: (nodeId: string) => void;
    request?: typeof fetch;
    panelActive?: boolean;
}) {
    const archivedCount = snapshot?.results.filter((r) => r.status === "ARCHIVED").length ?? 0;
    const totalSequenceDuration = formatHNDuration(computeMainSequenceDuration(snapshot));
    const selectedGen = snapshot?.generations.find((g) => g.id === selectedGenerationId) ?? snapshot?.generations[0] ?? null;

    return (
        <div className="space-y-4 text-sm" data-hn-workbench-overview="1">
            <div className="flex items-center justify-between gap-2">
                <div className="text-xs opacity-75">
                    {hnProjectId ? `HN 项目：${hnProjectId.slice(0, 20)}…` : "正在映射 HN 项目标识…"}
                </div>
                <Button size="small" loading={loading} onClick={onRefresh}>
                    刷新项目快照
                </Button>
            </div>

            {error ? (
                <p role="alert" className="text-xs text-red-500">
                    {error}
                </p>
            ) : null}

            <div className="grid grid-cols-5 gap-2 text-center text-xs">
                <div className="rounded border p-2">
                    <div className="font-semibold">{snapshot?.shots.length ?? 0}</div>
                    <div className="opacity-70">镜头</div>
                </div>
                <div className="rounded border p-2">
                    <div className="font-semibold">{snapshot?.generations.length ?? 0}</div>
                    <div className="opacity-70">冻结请求</div>
                </div>
                <div className="rounded border p-2">
                    <div className="font-semibold">{archivedCount}</div>
                    <div className="opacity-70">已归档</div>
                </div>
                <div className="rounded border p-2">
                    <div className="font-semibold">{snapshot?.mainSequence.length ?? 0}</div>
                    <div className="opacity-70">主序列</div>
                </div>
                <div className="rounded border p-2">
                    <div className="font-semibold">{totalSequenceDuration}</div>
                    <div className="opacity-70">主序列总时长</div>
                </div>
            </div>

            {!snapshot || !snapshot.exists || snapshot.generations.length === 0 ? (
                <Empty
                    image={Empty.PRESENTED_IMAGE_SIMPLE}
                    description="当前项目尚无已冻结的本地镜头请求；请先在画布视频节点上点击「本地准备」。"
                />
            ) : (
                <div className="space-y-3">
                    <div className="font-medium">冻结请求与云端生成（点击条目切换操作）</div>
                    <div className="space-y-2">
                        {snapshot.generations.map((gen) => {
                            const result = snapshot.results.find((r) => r.generationId === gen.id && r.status === "ARCHIVED");
                            const isSelected = selectedGen?.id === gen.id;
                            return (
                                <div
                                    key={gen.id}
                                    className={`rounded border p-3 space-y-1.5 ${isSelected ? "border-blue-500" : ""}`}
                                >
                                    <div className="flex flex-wrap items-center justify-between gap-2">
                                        <span className="font-medium break-all">{gen.id.slice(0, 12)} · {gen.model || "本地意图"}</span>
                                        <div className="flex items-center gap-1">
                                            <Tag>{gen.submissionState}</Tag>
                                            {result ? <Tag color="green">已归档</Tag> : null}
                                        </div>
                                    </div>
                                    <p className="text-xs opacity-80 break-words">{gen.promptPreview}</p>
                                    <div className="text-xs opacity-70">
                                        参考数：{gen.referenceCount}
                                        {gen.frozenHash ? ` · Hash：${gen.frozenHash.slice(0, 12)}` : ""}
                                        {result?.sha256 ? ` · 归档 SHA：${result.sha256.slice(0, 12)} (${result.byteLength} B)` : ""}
                                    </div>
                                    <div className="flex flex-wrap gap-2 pt-1">
                                        <Button size="small" type={isSelected ? "primary" : "default"} onClick={() => onSelectGeneration(gen.id)}>
                                            {isSelected ? "当前操作中" : "选择此请求"}
                                        </Button>
                                        {gen.nodeId && onOpenNodePrepare ? (
                                            <Button size="small" onClick={() => onOpenNodePrepare(gen.nodeId!)}>
                                                节点准备
                                            </Button>
                                        ) : null}
                                        {gen.nodeId && onOpenNodeArchive ? (
                                            <Button size="small" onClick={() => onOpenNodeArchive(gen.nodeId!)}>
                                                归档 / 候选 / 加入序列
                                            </Button>
                                        ) : null}
                                    </div>
                                </div>
                            );
                        })}
                    </div>

                    {hnProjectId ? (
                        <HNShotTakeComparePanel
                            hnProjectId={hnProjectId}
                            snapshot={snapshot}
                            request={request}
                            onChanged={onRefresh}
                        />
                    ) : null}

                    {panelActive && hnProjectId && selectedGen ? (
                        <CanvasHNGoogleGenerateSection
                            hnProjectId={hnProjectId}
                            generationId={selectedGen.id}
                            request={request}
                            onStateChanged={onRefresh}
                        />
                    ) : null}
                </div>
            )}
        </div>
    );
}

type DrawerProps = {
    open: boolean;
    canvasProjectId: string;
    reorder: HNLocalSequenceReorderController;
    sequenceExport: HNLocalSequenceExportController;
    onClose: () => void;
    onOpenNodePrepare?: (nodeId: string) => void;
    onOpenNodeArchive?: (nodeId: string) => void;
    request?: typeof fetch;
};

export function CanvasHNWorkbenchDrawer({
    open,
    canvasProjectId,
    reorder,
    sequenceExport,
    onClose,
    onOpenNodePrepare,
    onOpenNodeArchive,
    request,
}: DrawerProps) {
    const { modal } = App.useApp();
    const [hnProject, setHnProject] = useState<{ canvasProjectId: string; hnProjectId: string } | null>(null);
    const [snapshot, setSnapshot] = useState<HNWorkbenchSnapshot | null>(null);
    const [storyboardDraft, setStoryboardDraft] = useState<HNStoryboardDraft | null>(null);
    const [selectedGenerationId, setSelectedGenerationId] = useState<string | null>(null);
    const [loading, setLoading] = useState(false);
    const [error, setError] = useState<string | null>(null);
    const seqRef = useRef(0);

    const hnProjectId = hnProject?.canvasProjectId === canvasProjectId ? hnProject.hnProjectId : null;
    const activeSnapshot = snapshot && hnProjectId && snapshot.projectId === hnProjectId ? snapshot : null;
    const activeStoryboardDraft =
        storyboardDraft && hnProjectId && storyboardDraft.projectId === hnProjectId ? storyboardDraft : null;

    const loadOverview = useCallback(
        async (targetCanvasProjectId: string) => {
            const seq = ++seqRef.current;
            setLoading(true);
            setError(null);
            try {
                const hnId = await mapHNCanvasProjectId(targetCanvasProjectId);
                if (seqRef.current !== seq) return;
                setHnProject({ canvasProjectId: targetCanvasProjectId, hnProjectId: hnId });
                void reorder.inspect(hnId);
                void sequenceExport.inspect(hnId);
                const snap = await fetchHNWorkbenchSnapshot({ projectId: hnId }, { request });
                if (seqRef.current !== seq) return;
                setSnapshot(snap);
            } catch (err) {
                if (seqRef.current !== seq) return;
                setHnProject((prev) => (prev?.canvasProjectId === targetCanvasProjectId ? prev : null));
                setError(err instanceof Error ? err.message : "无法加载项目工作台快照");
            } finally {
                if (seqRef.current === seq) {
                    setLoading(false);
                }
            }
        },
        [reorder, sequenceExport, request]
    );

    useEffect(() => {
        if (!open) {
            seqRef.current++;
            setLoading(false);
            setError(null);
            setSnapshot(null);
            setStoryboardDraft(null);
            setSelectedGenerationId(null);
            setHnProject((prev) => (prev?.canvasProjectId === canvasProjectId ? prev : null));
            return;
        }
        setSnapshot(null);
        setStoryboardDraft(null);
        setSelectedGenerationId(null);
        setHnProject((prev) => (prev?.canvasProjectId === canvasProjectId ? prev : null));
        void loadOverview(canvasProjectId);
        return () => {
            seqRef.current++;
        };
    }, [open, canvasProjectId, loadOverview]);

    const reorderProps: ReorderSectionProps | null = hnProjectId
        ? {
              entry: reorder.entry(hnProjectId),
              canSubmit: reorder.canSubmit(hnProjectId),
              onLoad: () => { void reorder.load(hnProjectId); },
              onRefresh: () => { void reorder.refresh(hnProjectId); },
              onMove: (id, delta) => reorder.move(hnProjectId, id, delta),
              onSubmit: () => {
                  void reorder.submit(hnProjectId, (command) =>
                      new Promise<boolean>((resolve) => {
                          modal.confirm({
                              title: "确认提交主序列排序",
                              content: (
                                  <div>
                                      <p>{HN_REORDER_CONFIRMATION}</p>
                                      <p>sequenceRevision：{command.expectedRevision}</p>
                                      <p>草稿：{command.desiredSequenceItemIds.join(" → ")}</p>
                                  </div>
                              ),
                              okText: "确认排序",
                              cancelText: "取消",
                              onOk: () => resolve(true),
                              onCancel: () => resolve(false),
                          });
                      })
                  );
              },
              onLookup: (intent) => { void reorder.lookup(hnProjectId, intent); },
              onContinue: (intent) => {
                  void reorder.continueSame(hnProjectId, intent, (command) =>
                      new Promise<boolean>((resolve) => {
                          modal.confirm({
                              title: "继续同一次排序操作",
                              content: (
                                  <div>
                                      <p>{HN_REORDER_CONTINUATION}</p>
                                      <p>Intent：{command.reorderIntentId}</p>
                                      <p>sequenceRevision：{command.expectedRevision}</p>
                                  </div>
                              ),
                              okText: "确认继续同一次操作",
                              cancelText: "取消",
                              onOk: () => resolve(true),
                              onCancel: () => resolve(false),
                          });
                      })
                  );
              },
          }
        : null;

    const exportProps: ExportSectionProps | null = hnProjectId
        ? {
              entry: sequenceExport.entry(hnProjectId),
              canSubmit: sequenceExport.canSubmit(hnProjectId),
              onLoad: () => { void sequenceExport.load(hnProjectId); },
              onRefresh: () => { void sequenceExport.refresh(hnProjectId); },
              onSubmit: () => {
                  void sequenceExport.submit(hnProjectId, (command) =>
                      new Promise<boolean>((resolve) => {
                          modal.confirm({
                              title: "确认导出当前主序列",
                              content: (
                                  <div>
                                      <p>{HN_EXPORT_CONFIRMATION}</p>
                                      <p>sequenceRevision：{command.expectedRevision}</p>
                                      <p>有序项：{command.orderedSequenceItemIds.join(" → ")}</p>
                                  </div>
                              ),
                              okText: "确认新建本地导出包",
                              cancelText: "取消",
                              onOk: () => resolve(true),
                              onCancel: () => resolve(false),
                          });
                      })
                  );
              },
              onLookup: (intent) => { void sequenceExport.lookup(hnProjectId, intent); },
              onContinue: (intent) => {
                  void sequenceExport.continueSame(hnProjectId, intent, (command) =>
                      new Promise<boolean>((resolve) => {
                          modal.confirm({
                              title: "继续同一次导出",
                              content: (
                                  <div>
                                      <p>{HN_EXPORT_CONTINUATION}</p>
                                      <p>Intent：{command.exportIntentId}</p>
                                      <p>sequenceRevision：{command.expectedRevision}</p>
                                  </div>
                              ),
                              okText: "确认继续同一次导出",
                              cancelText: "取消",
                              onOk: () => resolve(true),
                              onCancel: () => resolve(false),
                          });
                      })
                  );
              },
              onVerify: (intent) => { void sequenceExport.verifyBundle(hnProjectId, intent); },
          }
        : null;

    return (
        <Drawer
            title="短片工作台（剧本 · 镜头 · 序列 · 精剪与导出）"
            open={open}
            width={680}
            onClose={onClose}
            destroyOnHidden={false}
        >
            <Tabs
                defaultActiveKey="overview"
                items={[
                    {
                        key: "storyboard",
                        label: "剧本拆镜",
                        children: (
                            <HNStoryboardBreakdownPanel
                                hnProjectId={hnProjectId}
                                panelActive={open}
                                onDraftChanged={setStoryboardDraft}
                                onApplied={() => void loadOverview(canvasProjectId)}
                                request={request}
                            />
                        ),
                    },
                    {
                        key: "overview",
                        label: "镜头与成片挑选",
                        children: (
                            <HNWorkbenchOverviewPanel
                                hnProjectId={hnProjectId}
                                snapshot={activeSnapshot}
                                loading={loading}
                                error={error}
                                selectedGenerationId={selectedGenerationId}
                                onRefresh={() => void loadOverview(canvasProjectId)}
                                onSelectGeneration={setSelectedGenerationId}
                                onOpenNodePrepare={onOpenNodePrepare}
                                onOpenNodeArchive={onOpenNodeArchive}
                                request={request}
                                panelActive={open}
                            />
                        ),
                    },
                    {
                        key: "references",
                        label: "角色与参考库",
                        children:
                            open && hnProjectId ? (
                                <HNProjectReferenceLibrary
                                    hnProjectId={hnProjectId}
                                    references={activeSnapshot?.references ?? []}
                                    onRefresh={() => void loadOverview(canvasProjectId)}
                                    request={request}
                                />
                            ) : (
                                <p className="text-xs opacity-70">正在加载项目标识…</p>
                            ),
                    },
                    {
                        key: "reorder",
                        label: "主序列编排",
                        children: reorderProps ? (
                            <>
                                <HNMainSequencePlaylistPlayer
                                    hnProjectId={hnProjectId}
                                    snapshot={activeSnapshot}
                                    panelActive={open}
                                    request={request}
                                />
                                <Divider className="my-3" />
                                <CanvasHNLocalReorderSection {...reorderProps} />
                            </>
                        ) : (
                            <p className="text-xs opacity-70">正在加载项目标识…</p>
                        ),
                    },
                    {
                        key: "export",
                        label: "精剪与达芬奇导出",
                        children: exportProps ? (
                            <>
                                <HNJianyingDraftPanel
                                    hnProjectId={hnProjectId}
                                    mainSequenceCount={activeSnapshot?.mainSequence.length ?? 0}
                                    snapshot={activeSnapshot}
                                    storyboardDraft={activeStoryboardDraft}
                                    panelActive={open}
                                    request={request}
                                />
                                <Divider className="my-3" />
                                <CanvasHNLocalExportSection {...exportProps} />
                            </>
                        ) : (
                            <p className="text-xs opacity-70">正在加载项目标识…</p>
                        ),
                    },
                ]}
            />
        </Drawer>
    );
}
