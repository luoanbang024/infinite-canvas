"use client";

import { useCallback, useEffect, useMemo, useRef, useState, type ChangeEvent } from "react";
import { Button, Empty, Tag } from "antd";
import { Copy, Pin, Upload } from "lucide-react";
import {
    freezeLocalReferenceBlob,
    isAllowedReferenceImageMime,
    logicalReferenceId,
} from "@/services/hn/local-reference";
import { fetchHNReferenceMediaBlob, type HNWorkbenchReference } from "@/services/hn/local-workbench";

export function getPinnedReferenceStorageKey(hnProjectId: string): string {
    return `hn-pinned-refs:${hnProjectId}`;
}

export function readPinnedReferenceIds(
    hnProjectId: string,
    storage?: Pick<Storage, "getItem"> | null
): string[] {
    try {
        const target = storage ?? (typeof window !== "undefined" ? window.localStorage : null);
        if (!target) return [];
        const raw = target.getItem(getPinnedReferenceStorageKey(hnProjectId));
        if (!raw) return [];
        const parsed: unknown = JSON.parse(raw);
        if (!Array.isArray(parsed)) return [];
        return parsed.filter((item): item is string => typeof item === "string" && item.length > 0);
    } catch {
        return [];
    }
}

export function writePinnedReferenceIds(
    hnProjectId: string,
    ids: string[],
    storage?: Pick<Storage, "setItem"> | null
): void {
    try {
        const target = storage ?? (typeof window !== "undefined" ? window.localStorage : null);
        if (!target) return;
        target.setItem(getPinnedReferenceStorageKey(hnProjectId), JSON.stringify(Array.from(new Set(ids))));
    } catch {
        // Ignore storage quota or private-mode failures.
    }
}

export function sortReferencesPinnedFirst(
    refs: HNWorkbenchReference[],
    pinnedIds: string[]
): HNWorkbenchReference[] {
    const pinnedSet = new Set(pinnedIds);
    const pinned: HNWorkbenchReference[] = [];
    const others: HNWorkbenchReference[] = [];
    for (const ref of refs) {
        if (pinnedSet.has(ref.logicalReferenceId)) {
            pinned.push(ref);
        } else {
            others.push(ref);
        }
    }
    return [...pinned, ...others];
}

function HNReferenceThumbnail({
    hnProjectId,
    referenceId,
    alt,
    request,
}: {
    hnProjectId: string;
    referenceId: string;
    alt: string;
    request?: typeof fetch;
}) {
    const [objectUrl, setObjectUrl] = useState<string | null>(null);
    const [error, setError] = useState(false);
    const seqRef = useRef(0);
    const urlRef = useRef<string | null>(null);
    const mountedRef = useRef(true);

    const revoke = useCallback(() => {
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
            revoke();
        };
    }, [revoke]);

    useEffect(() => {
        const seq = ++seqRef.current;
        setError(false);
        revoke();
        setObjectUrl(null);
        void (async () => {
            try {
                const blob = await fetchHNReferenceMediaBlob({ projectId: hnProjectId, referenceId }, { request });
                if (!mountedRef.current || seqRef.current !== seq) return;
                const nextUrl = URL.createObjectURL(blob);
                revoke();
                urlRef.current = nextUrl;
                setObjectUrl(nextUrl);
            } catch {
                if (!mountedRef.current || seqRef.current !== seq) return;
                setError(true);
            }
        })();
    }, [hnProjectId, referenceId, request, revoke]);

    if (objectUrl) {
        return <img src={objectUrl} alt={alt} className="h-28 w-full rounded bg-stone-100 object-cover dark:bg-stone-900" />;
    }
    return (
        <div className="flex h-28 w-full items-center justify-center rounded bg-stone-100 text-xs opacity-60 dark:bg-stone-900">
            {error ? "无法预览" : "加载缩略图…"}
        </div>
    );
}

export function HNProjectReferenceLibrary({
    hnProjectId,
    references,
    onRefresh,
    request,
}: {
    hnProjectId: string;
    references: HNWorkbenchReference[];
    onRefresh: () => void;
    request?: typeof fetch;
}) {
    const [pinnedIds, setPinnedIds] = useState<string[]>([]);
    const [uploading, setUploading] = useState(false);
    const [error, setError] = useState<string | null>(null);
    const [copiedId, setCopiedId] = useState<string | null>(null);
    const fileInputRef = useRef<HTMLInputElement | null>(null);
    const mountedRef = useRef(true);
    const projectSeqRef = useRef(0);
    const uploadInFlightRef = useRef(false);
    const copyTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);

    useEffect(() => {
        mountedRef.current = true;
        return () => {
            mountedRef.current = false;
            projectSeqRef.current++;
            if (copyTimerRef.current) {
                clearTimeout(copyTimerRef.current);
                copyTimerRef.current = null;
            }
        };
    }, []);

    useEffect(() => {
        projectSeqRef.current++;
        uploadInFlightRef.current = false;
        if (copyTimerRef.current) {
            clearTimeout(copyTimerRef.current);
            copyTimerRef.current = null;
        }
        setUploading(false);
        setError(null);
        setCopiedId(null);
        setPinnedIds(readPinnedReferenceIds(hnProjectId));
    }, [hnProjectId]);

    const sortedRefs = useMemo(() => sortReferencesPinnedFirst(references, pinnedIds), [references, pinnedIds]);
    const pinnedSet = useMemo(() => new Set(pinnedIds), [pinnedIds]);

    const handleTogglePin = (logicalId: string) => {
        setPinnedIds((prev) => {
            const next = prev.includes(logicalId) ? prev.filter((id) => id !== logicalId) : [logicalId, ...prev];
            writePinnedReferenceIds(hnProjectId, next);
            return next;
        });
    };

    const handleCopy = async (logicalId: string) => {
        const seq = projectSeqRef.current;
        try {
            if (typeof navigator !== "undefined" && navigator.clipboard?.writeText) {
                await navigator.clipboard.writeText(logicalId);
            }
            if (!mountedRef.current || projectSeqRef.current !== seq) return;
            setCopiedId(logicalId);
            if (copyTimerRef.current) {
                clearTimeout(copyTimerRef.current);
            }
            copyTimerRef.current = setTimeout(() => {
                copyTimerRef.current = null;
                if (mountedRef.current && projectSeqRef.current === seq) {
                    setCopiedId((prev) => (prev === logicalId ? null : prev));
                }
            }, 1500);
        } catch {
            if (mountedRef.current && projectSeqRef.current === seq) {
                setError("无法复制到剪贴板，请手动选中参考 ID。");
            }
        }
    };

    const handleFileChange = async (event: ChangeEvent<HTMLInputElement>) => {
        const file = event.target.files?.[0];
        event.target.value = "";
        if (!file || uploadInFlightRef.current) return;
        if (file.size <= 0) {
            setError("参考图片为空，请重新选择。");
            return;
        }
        if (file.size > 16 * 1024 * 1024) {
            setError("参考图片超过 16 MiB 限制。");
            return;
        }
        if (!isAllowedReferenceImageMime(file.type)) {
            setError("仅支持 PNG、JPEG、WebP、GIF、BMP 或 ICO 图片格式。");
            return;
        }
        const seq = projectSeqRef.current;
        uploadInFlightRef.current = true;
        setUploading(true);
        setError(null);
        try {
            const logicalId = await logicalReferenceId(
                hnProjectId,
                `image:upload:${file.name}:${file.size}:${file.lastModified}`
            );
            if (!mountedRef.current || projectSeqRef.current !== seq) return;
            await freezeLocalReferenceBlob(
                { projectId: hnProjectId, logicalReferenceId: logicalId, blob: file, filename: file.name },
                { request }
            );
            if (!mountedRef.current || projectSeqRef.current !== seq) return;
            onRefresh();
        } catch (err) {
            if (mountedRef.current && projectSeqRef.current === seq) {
                setError(err instanceof Error ? err.message : "上传并冻结参考图失败");
            }
        } finally {
            if (projectSeqRef.current === seq) {
                uploadInFlightRef.current = false;
                if (mountedRef.current) {
                    setUploading(false);
                }
            }
        }
    };

    return (
        <div className="space-y-3 text-sm" data-hn-reference-library="1">
            <div className="flex flex-wrap items-center justify-between gap-2">
                <div className="text-xs opacity-75">
                    项目角色 / 场景参考锚点：{references.length} 项（置顶项优先显示）
                </div>
                <div className="flex items-center gap-2">
                    <input
                        ref={fileInputRef}
                        type="file"
                        accept="image/png,image/jpeg,image/webp,image/gif"
                        className="hidden"
                        onChange={(e) => void handleFileChange(e)}
                    />
                    <Button
                        size="small"
                        type="primary"
                        icon={<Upload className="size-3.5" />}
                        loading={uploading}
                        onClick={() => fileInputRef.current?.click()}
                    >
                        上传并冻结新参考图
                    </Button>
                </div>
            </div>

            {error ? (
                <p role="alert" className="text-xs text-red-500">
                    {error}
                </p>
            ) : null}

            {sortedRefs.length === 0 ? (
                <Empty
                    image={Empty.PRESENTED_IMAGE_SIMPLE}
                    description="当前项目尚无已冻结参考图；可点击上方「上传并冻结新参考图」或从归档视频截末帧冻结。"
                />
            ) : (
                <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                    {sortedRefs.map((ref) => {
                        const pinned = pinnedSet.has(ref.logicalReferenceId);
                        return (
                            <div
                                key={ref.id}
                                className={`rounded border p-2.5 space-y-2 ${pinned ? "border-amber-500" : ""}`}
                            >
                                <HNReferenceThumbnail
                                    hnProjectId={hnProjectId}
                                    referenceId={ref.id}
                                    alt={ref.logicalReferenceId}
                                    request={request}
                                />
                                <div className="space-y-1 text-xs">
                                    <div className="flex items-center justify-between gap-1">
                                        <span className="font-medium truncate" title={ref.logicalReferenceId}>
                                            {ref.logicalReferenceId}
                                        </span>
                                        {pinned ? <Tag color="gold" className="m-0">已置顶</Tag> : null}
                                    </div>
                                    <div className="opacity-70">
                                        {ref.mimeType} · {ref.byteLength} B · SHA {ref.sha256.slice(0, 8)}
                                    </div>
                                </div>
                                <div className="flex flex-wrap items-center gap-1.5">
                                    <Button
                                        size="small"
                                        type={pinned ? "primary" : "default"}
                                        icon={<Pin className="size-3.5" />}
                                        onClick={() => handleTogglePin(ref.logicalReferenceId)}
                                    >
                                        {pinned ? "取消置顶" : "置顶"}
                                    </Button>
                                    <Button
                                        size="small"
                                        icon={<Copy className="size-3.5" />}
                                        onClick={() => void handleCopy(ref.logicalReferenceId)}
                                    >
                                        {copiedId === ref.logicalReferenceId ? "已复制" : "复制参考 ID"}
                                    </Button>
                                </div>
                            </div>
                        );
                    })}
                </div>
            )}
        </div>
    );
}
