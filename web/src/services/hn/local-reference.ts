export type LocalReferenceVersion = {
    id: string;
    projectId: string;
    logicalReferenceId: string;
    relativePath: string;
    byteLength: number;
    sha256: string;
    mimeType: string;
    kind: "image";
    schemaVersion: number;
    createdAt: string;
    updatedAt: string;
};

type ReferenceSource = { projectId: string; storageKey: string };
type Dependencies = { readBlob: (key: string) => Promise<Blob | null>; request?: typeof fetch };

export function isHNProjectId(id: string) {
    return /^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$/.test(id) && !/^(CON|PRN|AUX|NUL|(COM|LPT)[1-9])$/i.test(id);
}

export async function logicalReferenceId(projectId: string, storageKey: string) {
    const hash = await crypto.subtle.digest("SHA-256", new TextEncoder().encode(JSON.stringify([projectId, storageKey])));
    return `ref-${Array.from(new Uint8Array(hash), (value) => value.toString(16).padStart(2, "0")).join("")}`;
}

export function localBackendURL(value: string) {
    const url = new URL(value);
    if (url.protocol !== "http:" || !["localhost", "127.0.0.1", "[::1]"].includes(url.hostname) || url.username || url.password || url.search || url.hash || url.pathname !== "/") {
        throw new Error("HN 参考冻结需要本机后端地址");
    }
    return url.origin;
}

// No import, transformation, browser cache, or node update operation here.
export async function freezeLocalReference(source: ReferenceSource, { readBlob, request = fetch }: Dependencies): Promise<LocalReferenceVersion> {
    if (!isHNProjectId(source.projectId)) throw new Error("项目标识不兼容；需审核 ID 映射");
    if (!source.storageKey.startsWith("image:")) throw new Error("只能冻结现有本地图片");
    const blob = await readBlob(source.storageKey);
    if (!blob || blob.size === 0) throw new Error("本地图片已丢失或为空");
    if (blob.size > 16 * 1024 * 1024) throw new Error("参考图片超过 16 MiB 限制");
    const logicalID = await logicalReferenceId(source.projectId, source.storageKey);
    const discovery = await request("/api/hn/local-endpoint", { credentials: "omit", cache: "no-store" });
    const endpoint = await discovery.json() as { code: number; data?: { url: string } };
    if (!discovery.ok || endpoint.code !== 0 || !endpoint.data) throw new Error("HN 参考冻结需要本机后端地址");
    const base = localBackendURL(endpoint.data.url);
    const body = new FormData();
    body.append("file", blob, "reference-image.bin");
    body.append("logicalReferenceId", logicalID);
    body.append("kind", "image");
    // Direct loopback transport preserves real RemoteAddr; omit auth/cookies.
    const response = await request(`${base}/api/hn/projects/${encodeURIComponent(source.projectId)}/references`, {
        method: "POST", credentials: "omit", headers: { "X-HN-Local-Request": "1" }, body,
    });
    const payload = await response.json() as { code: number; data?: LocalReferenceVersion; msg?: string };
    if (!response.ok || payload.code !== 0 || !payload.data) throw new Error(payload.msg || "本地参考冻结失败");
    return payload.data;
}

export const ALLOWED_REFERENCE_IMAGE_MIMES = new Set([
    "image/png",
    "image/jpeg",
    "image/webp",
    "image/gif",
    "image/bmp",
    "image/x-icon",
]);

export function normalizeReferenceMime(value?: string | null): string {
    return (value ?? "").split(";")[0]?.trim().toLowerCase() ?? "";
}

export function isAllowedReferenceImageMime(value?: string | null): boolean {
    return ALLOWED_REFERENCE_IMAGE_MIMES.has(normalizeReferenceMime(value));
}

export function sanitizeReferenceFilename(name?: string): string {
    if (!name || name === "." || name === ".." || name.includes("..")) {
        return "reference-image.bin";
    }
    if (!/^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$/.test(name)) {
        return "reference-image.bin";
    }
    return name;
}

export async function freezeLocalReferenceBlob(
    input: { projectId: string; logicalReferenceId: string; blob: Blob; filename?: string },
    { request = fetch }: { request?: typeof fetch } = {}
): Promise<LocalReferenceVersion> {
    if (!isHNProjectId(input.projectId)) throw new Error("项目标识不兼容；需审核 ID 映射");
    if (!isHNProjectId(input.logicalReferenceId)) throw new Error("参考逻辑标识无效");
    if (!input.blob || input.blob.size === 0) throw new Error("参考图片已丢失或为空");
    if (input.blob.size > 16 * 1024 * 1024) throw new Error("参考图片超过 16 MiB 限制");
    if (!isAllowedReferenceImageMime(input.blob.type)) {
        throw new Error(`不支持的参考图片格式 (${normalizeReferenceMime(input.blob.type) || "unknown"})`);
    }
    const discovery = await request("/api/hn/local-endpoint", { credentials: "omit", cache: "no-store" });
    let endpoint: { code?: number; data?: { url?: string } };
    try {
        endpoint = await discovery.json() as { code?: number; data?: { url?: string } };
    } catch {
        throw new Error("HN 参考冻结需要本机后端地址");
    }
    if (!discovery.ok || endpoint.code !== 0 || !endpoint.data?.url) throw new Error("HN 参考冻结需要本机后端地址");
    const base = localBackendURL(endpoint.data.url);
    const body = new FormData();
    body.append("file", input.blob, sanitizeReferenceFilename(input.filename));
    body.append("logicalReferenceId", input.logicalReferenceId);
    body.append("kind", "image");
    const response = await request(`${base}/api/hn/projects/${encodeURIComponent(input.projectId)}/references`, {
        method: "POST",
        credentials: "omit",
        cache: "no-store",
        headers: { "X-HN-Local-Request": "1" },
        body,
    });
    let payload: { code?: number; data?: LocalReferenceVersion; msg?: string };
    try {
        payload = await response.json() as { code?: number; data?: LocalReferenceVersion; msg?: string };
    } catch {
        throw new Error(`本地参考冻结响应格式无效 (${response.status})`);
    }
    if (!response.ok || payload.code !== 0 || !payload.data) throw new Error(payload.msg || "本地参考冻结失败");
    return payload.data;
}
