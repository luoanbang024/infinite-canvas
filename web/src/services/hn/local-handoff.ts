import { isHNProjectId, localBackendURL } from "./local-reference";

export type HNHandoffAspectRatio = "16:9" | "9:16" | "1:1";

export type HNHandoffSummary = {
    handoffId: string;
    projectId: string;
    draftName: string;
    aspectRatio: HNHandoffAspectRatio;
    itemCount: number;
    totalDurationSeconds: number;
    durationEstimated: boolean;
    draftRelativePath: string;
    draftContentRelativePath: string;
    draftMetaRelativePath: string;
    roughCutGenerated: boolean;
    roughCutRelativePath?: string;
    roughCutByteLength?: number;
    roughCutSha256?: string;
    roughCutNote?: string;
    createdAt: string;
};

export type HNHandoffListResponse = {
    projectId: string;
    ffmpegAvailable: boolean;
    handoffs: HNHandoffSummary[];
};

type Dependencies = { request?: typeof fetch };

const ALLOWED_ASPECT_RATIOS = new Set<string>(["16:9", "9:16", "1:1"]);
const SAFE_ID_PATTERN = /^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$/;
const FORBIDDEN_DRAFT_NAME_PATTERN = /[<>:"/\\|?*\u0000-\u001f\u007f]/;
const MAX_DRAFT_NAME_LENGTH = 80;

function isRecord(value: unknown): value is Record<string, unknown> {
    return typeof value === "object" && value !== null && !Array.isArray(value);
}

function isNonNegSafeInt(value: unknown): value is number {
    return typeof value === "number" && Number.isSafeInteger(value) && value >= 0;
}

function isNonNegFiniteNumber(value: unknown): value is number {
    return typeof value === "number" && Number.isFinite(value) && value >= 0;
}

function readRequiredString(obj: Record<string, unknown>, key: string): string | null {
    const v = obj[key];
    return typeof v === "string" ? v : null;
}

function readRequiredNonEmptyString(obj: Record<string, unknown>, key: string): string | null {
    const v = obj[key];
    return typeof v === "string" && v.length > 0 ? v : null;
}

function readOptionalString(obj: Record<string, unknown>, key: string): { ok: true; value?: string } | { ok: false } {
    const v = obj[key];
    if (v === undefined) return { ok: true };
    if (typeof v === "string") return { ok: true, value: v };
    return { ok: false };
}

function readOptionalNonNegSafeInt(obj: Record<string, unknown>, key: string): { ok: true; value?: number } | { ok: false } {
    const v = obj[key];
    if (v === undefined) return { ok: true };
    if (isNonNegSafeInt(v)) return { ok: true, value: v };
    return { ok: false };
}

function normalizeMimeType(header: string | null): string {
    return (header ?? "").split(";")[0]?.trim().toLowerCase() ?? "";
}

export function isHNHandoffAspectRatio(value: unknown): value is HNHandoffAspectRatio {
    return typeof value === "string" && ALLOWED_ASPECT_RATIOS.has(value);
}

export function isSafeHandoffId(value: string): boolean {
    return SAFE_ID_PATTERN.test(value) && !/^(CON|PRN|AUX|NUL|(COM|LPT)[1-9])$/i.test(value);
}

export function validateHandoffSummary(raw: unknown): HNHandoffSummary | null {
    if (!isRecord(raw)) return null;
    const handoffId = readRequiredNonEmptyString(raw, "handoffId");
    const projectId = readRequiredNonEmptyString(raw, "projectId");
    const draftName = readRequiredString(raw, "draftName");
    const draftRelativePath = readRequiredNonEmptyString(raw, "draftRelativePath");
    const draftContentRelativePath = readRequiredNonEmptyString(raw, "draftContentRelativePath");
    const draftMetaRelativePath = readRequiredNonEmptyString(raw, "draftMetaRelativePath");
    const createdAt = readRequiredNonEmptyString(raw, "createdAt");
    const roughCutRelativePath = readOptionalString(raw, "roughCutRelativePath");
    const roughCutByteLength = readOptionalNonNegSafeInt(raw, "roughCutByteLength");
    const roughCutSha256 = readOptionalString(raw, "roughCutSha256");
    const roughCutNote = readOptionalString(raw, "roughCutNote");

    if (
        handoffId === null ||
        !isSafeHandoffId(handoffId) ||
        projectId === null ||
        draftName === null ||
        draftRelativePath === null ||
        draftContentRelativePath === null ||
        draftMetaRelativePath === null ||
        createdAt === null ||
        !isHNHandoffAspectRatio(raw.aspectRatio) ||
        !isNonNegSafeInt(raw.itemCount) ||
        !isNonNegFiniteNumber(raw.totalDurationSeconds) ||
        typeof raw.durationEstimated !== "boolean" ||
        typeof raw.roughCutGenerated !== "boolean" ||
        !roughCutRelativePath.ok ||
        !roughCutByteLength.ok ||
        !roughCutSha256.ok ||
        !roughCutNote.ok
    ) {
        return null;
    }

    return {
        handoffId,
        projectId,
        draftName,
        aspectRatio: raw.aspectRatio,
        itemCount: raw.itemCount,
        totalDurationSeconds: raw.totalDurationSeconds,
        durationEstimated: raw.durationEstimated,
        draftRelativePath,
        draftContentRelativePath,
        draftMetaRelativePath,
        roughCutGenerated: raw.roughCutGenerated,
        ...(roughCutRelativePath.value !== undefined ? { roughCutRelativePath: roughCutRelativePath.value } : {}),
        ...(roughCutByteLength.value !== undefined ? { roughCutByteLength: roughCutByteLength.value } : {}),
        ...(roughCutSha256.value !== undefined ? { roughCutSha256: roughCutSha256.value } : {}),
        ...(roughCutNote.value !== undefined ? { roughCutNote: roughCutNote.value } : {}),
        createdAt,
    };
}

async function parseJSONObject(response: Response, fallback: string): Promise<Record<string, unknown>> {
    let parsed: unknown;
    try {
        parsed = await response.json();
    } catch {
        throw new Error(fallback);
    }
    if (!isRecord(parsed)) {
        throw new Error(fallback);
    }
    return parsed;
}

async function resolveLocalBackendBase(request: typeof fetch): Promise<string> {
    const discovery = await request("/api/hn/local-endpoint", { credentials: "omit", cache: "no-store" });
    const endpoint = await parseJSONObject(discovery, "无法获取本机 HN 后端地址");
    const epData = isRecord(endpoint.data) ? endpoint.data : null;
    if (!discovery.ok || endpoint.code !== 0 || !epData || typeof epData.url !== "string") {
        throw new Error("无法获取本机 HN 后端地址");
    }
    return localBackendURL(epData.url);
}

function validateDraftName(raw?: string): string {
    if (raw === undefined) return "";
    if (typeof raw !== "string") {
        throw new Error("草稿名称格式无效");
    }
    const trimmed = raw.trim();
    if (Array.from(trimmed).length > MAX_DRAFT_NAME_LENGTH) {
        throw new Error(`草稿名称不能超过 ${MAX_DRAFT_NAME_LENGTH} 个字符`);
    }
    if (FORBIDDEN_DRAFT_NAME_PATTERN.test(trimmed)) {
        throw new Error('草稿名称包含不支持的控制字符或特殊字符 (<>:"/\\|?*)');
    }
    return trimmed;
}

export async function fetchHNHandoffs(
    input: { projectId: string },
    { request = fetch }: Dependencies = {}
): Promise<HNHandoffListResponse> {
    if (!isHNProjectId(input.projectId)) {
        throw new Error("HN 项目标识无效");
    }
    const base = await resolveLocalBackendBase(request);
    const response = await request(`${base}/api/hn/projects/${encodeURIComponent(input.projectId)}/handoffs`, {
        method: "GET",
        credentials: "omit",
        cache: "no-store",
        headers: { "X-HN-Local-Request": "1" },
    });
    const parsed = await parseJSONObject(response, `剪映草稿列表响应格式无效 (${response.status})`);
    if (!response.ok || parsed.code !== 0 || !isRecord(parsed.data)) {
        const msg = typeof parsed.msg === "string" && parsed.msg.trim() ? parsed.msg : `剪映草稿列表读取失败 (${response.status})`;
        throw new Error(msg);
    }
    const d = parsed.data;
    if (d.projectId !== input.projectId || typeof d.ffmpegAvailable !== "boolean" || !Array.isArray(d.handoffs)) {
        throw new Error("剪映草稿列表结构无效");
    }
    const handoffs: HNHandoffSummary[] = [];
    for (const item of d.handoffs) {
        const validated = validateHandoffSummary(item);
        if (!validated || validated.projectId !== input.projectId) {
            throw new Error("剪映草稿列表结构无效");
        }
        handoffs.push(validated);
    }
    return {
        projectId: d.projectId,
        ffmpegAvailable: d.ffmpegAvailable,
        handoffs,
    };
}

export async function createHNJianyingDraft(
    input: {
        projectId: string;
        draftName?: string;
        aspectRatio?: HNHandoffAspectRatio;
        includeRoughCut?: boolean;
    },
    { request = fetch }: Dependencies = {}
): Promise<HNHandoffSummary> {
    if (!isHNProjectId(input.projectId)) {
        throw new Error("HN 项目标识无效");
    }
    const aspectRatio = input.aspectRatio ?? "16:9";
    if (!isHNHandoffAspectRatio(aspectRatio)) {
        throw new Error("不支持的画幅比例，仅支持 16:9、9:16 或 1:1");
    }
    const draftName = validateDraftName(input.draftName);
    const includeRoughCut = input.includeRoughCut ?? true;
    if (typeof includeRoughCut !== "boolean") {
        throw new Error("粗剪拼接选项无效");
    }

    const base = await resolveLocalBackendBase(request);
    const response = await request(
        `${base}/api/hn/projects/${encodeURIComponent(input.projectId)}/handoffs/jianying-draft`,
        {
            method: "POST",
            credentials: "omit",
            cache: "no-store",
            headers: {
                "Content-Type": "application/json",
                "X-HN-Local-Request": "1",
            },
            body: JSON.stringify({
                draftName,
                aspectRatio,
                includeRoughCut,
            }),
        }
    );
    const parsed = await parseJSONObject(response, `生成剪映草稿响应格式无效 (${response.status})`);
    if (!response.ok || parsed.code !== 0 || !isRecord(parsed.data)) {
        const msg = typeof parsed.msg === "string" && parsed.msg.trim() ? parsed.msg : `生成剪映草稿失败 (${response.status})`;
        throw new Error(msg);
    }
    const summary = validateHandoffSummary(parsed.data);
    if (!summary || summary.projectId !== input.projectId) {
        throw new Error("剪映草稿响应结构无效");
    }
    return summary;
}

export async function fetchHNRoughCutBlob(
    input: { projectId: string; handoffId: string },
    { request = fetch }: Dependencies = {}
): Promise<Blob> {
    if (!isHNProjectId(input.projectId) || !isSafeHandoffId(input.handoffId)) {
        throw new Error("HN 粗剪成片标识无效");
    }
    const base = await resolveLocalBackendBase(request);
    const response = await request(
        `${base}/api/hn/projects/${encodeURIComponent(input.projectId)}/handoffs/${encodeURIComponent(input.handoffId)}/rough-cut`,
        {
            method: "GET",
            credentials: "omit",
            cache: "no-store",
            headers: { "X-HN-Local-Request": "1" },
        }
    );
    if (!response.ok) {
        throw new Error(`无法读取粗剪成片内容 (${response.status})`);
    }
    const mime = normalizeMimeType(response.headers.get("content-type"));
    if (mime !== "video/mp4") {
        throw new Error(`不支持的粗剪成片格式 (${mime || "unknown"})`);
    }
    return await response.blob();
}
