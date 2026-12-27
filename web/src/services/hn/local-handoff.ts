import { isHNProjectId, localBackendURL } from "./local-reference";

export type HNHandoffAspectRatio = "16:9" | "9:16" | "1:1";
export type HNHandoffFPS = 24 | 30;
export type HNHandoffTransitionType = "none" | "fade" | "dissolve" | "wipeleft" | "wiperight" | "slideleft";

export type HNHandoffClipEdit = {
    sequenceItemId: string;
    trimInSeconds?: number;
    trimOutSeconds?: number;
    subtitleText?: string;
};

export type HNHandoffTransition = {
    type: HNHandoffTransitionType;
    durationSeconds?: number;
};

export type HNHandoffAudioMix = {
    originalVolume?: number;
    bgmAudioId?: string;
    bgmVolume?: number;
    bgmLoop?: boolean;
    bgmFadeOutSeconds?: number;
    voiceoverAudioId?: string;
    voiceoverVolume?: number;
    voiceoverOffsetSeconds?: number;
};

export type HNHandoffSummary = {
    handoffId: string;
    projectId: string;
    draftName: string;
    aspectRatio: HNHandoffAspectRatio;
    fps?: HNHandoffFPS;
    itemCount: number;
    totalDurationSeconds: number;
    durationEstimated: boolean;
    draftRelativePath: string;
    draftContentRelativePath: string;
    draftMetaRelativePath: string;
    fcpxmlRelativePath?: string;
    subtitlesRelativePath?: string;
    fineCutApplied?: boolean;
    transitionType?: HNHandoffTransitionType;
    transitionDurationSeconds?: number;
    subtitleCount?: number;
    burnSubtitles?: boolean;
    hasBgm?: boolean;
    hasVoiceover?: boolean;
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

export type HNAudioAssetSummary = {
    audioId: string;
    projectId: string;
    label: string;
    originalName: string;
    mimeType: string;
    byteLength: number;
    sha256: string;
    durationSeconds?: number;
    relativePath: string;
    createdAt: string;
};

export type HNAudioAssetListResponse = {
    projectId: string;
    assets: HNAudioAssetSummary[];
};

type Dependencies = { request?: typeof fetch };

const ALLOWED_ASPECT_RATIOS = new Set<string>(["16:9", "9:16", "1:1"]);
const ALLOWED_TRANSITIONS = new Set<string>(["none", "fade", "dissolve", "wipeleft", "wiperight", "slideleft"]);
const ALLOWED_AUDIO_MIMES = new Set<string>(["audio/wav", "audio/mpeg", "audio/mp4", "audio/aac"]);
const SAFE_ID_PATTERN = /^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$/;
const FORBIDDEN_DRAFT_NAME_PATTERN = /[<>:"/\\|?*\u0000-\u001f\u007f]/;
const MAX_DRAFT_NAME_LENGTH = 80;
const MAX_AUDIO_UPLOAD_BYTES = 32 * 1024 * 1024;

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

function readOptionalBoolean(obj: Record<string, unknown>, key: string): { ok: true; value?: boolean } | { ok: false } {
    const v = obj[key];
    if (v === undefined) return { ok: true };
    if (typeof v === "boolean") return { ok: true, value: v };
    return { ok: false };
}

function readOptionalNonNegSafeInt(obj: Record<string, unknown>, key: string): { ok: true; value?: number } | { ok: false } {
    const v = obj[key];
    if (v === undefined) return { ok: true };
    if (isNonNegSafeInt(v)) return { ok: true, value: v };
    return { ok: false };
}

function readOptionalNonNegFiniteNumber(obj: Record<string, unknown>, key: string): { ok: true; value?: number } | { ok: false } {
    const v = obj[key];
    if (v === undefined) return { ok: true };
    if (isNonNegFiniteNumber(v)) return { ok: true, value: v };
    return { ok: false };
}

function normalizeMimeType(header: string | null): string {
    return (header ?? "").split(";")[0]?.trim().toLowerCase() ?? "";
}

export function isHNHandoffAspectRatio(value: unknown): value is HNHandoffAspectRatio {
    return typeof value === "string" && ALLOWED_ASPECT_RATIOS.has(value);
}

export function isHNHandoffFPS(value: unknown): value is HNHandoffFPS {
    return value === 24 || value === 30;
}

export function isHNHandoffTransitionType(value: unknown): value is HNHandoffTransitionType {
    return typeof value === "string" && ALLOWED_TRANSITIONS.has(value);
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
    const fcpxmlRelativePath = readOptionalString(raw, "fcpxmlRelativePath");
    const subtitlesRelativePath = readOptionalString(raw, "subtitlesRelativePath");
    const fineCutApplied = readOptionalBoolean(raw, "fineCutApplied");
    const transitionDurationSeconds = readOptionalNonNegFiniteNumber(raw, "transitionDurationSeconds");
    const subtitleCount = readOptionalNonNegSafeInt(raw, "subtitleCount");
    const burnSubtitles = readOptionalBoolean(raw, "burnSubtitles");
    const hasBgm = readOptionalBoolean(raw, "hasBgm");
    const hasVoiceover = readOptionalBoolean(raw, "hasVoiceover");
    const roughCutRelativePath = readOptionalString(raw, "roughCutRelativePath");
    const roughCutByteLength = readOptionalNonNegSafeInt(raw, "roughCutByteLength");
    const roughCutSha256 = readOptionalString(raw, "roughCutSha256");
    const roughCutNote = readOptionalString(raw, "roughCutNote");

    let fps: HNHandoffFPS | undefined;
    if (raw.fps !== undefined) {
        if (!isHNHandoffFPS(raw.fps)) return null;
        fps = raw.fps;
    }

    let transitionType: HNHandoffTransitionType | undefined;
    if (raw.transitionType !== undefined) {
        if (!isHNHandoffTransitionType(raw.transitionType)) return null;
        transitionType = raw.transitionType;
    }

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
        !fcpxmlRelativePath.ok ||
        !subtitlesRelativePath.ok ||
        !fineCutApplied.ok ||
        !transitionDurationSeconds.ok ||
        !subtitleCount.ok ||
        !burnSubtitles.ok ||
        !hasBgm.ok ||
        !hasVoiceover.ok ||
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
        ...(fps !== undefined ? { fps } : {}),
        itemCount: raw.itemCount,
        totalDurationSeconds: raw.totalDurationSeconds,
        durationEstimated: raw.durationEstimated,
        draftRelativePath,
        draftContentRelativePath,
        draftMetaRelativePath,
        ...(fcpxmlRelativePath.value !== undefined ? { fcpxmlRelativePath: fcpxmlRelativePath.value } : {}),
        ...(subtitlesRelativePath.value !== undefined ? { subtitlesRelativePath: subtitlesRelativePath.value } : {}),
        ...(fineCutApplied.value !== undefined ? { fineCutApplied: fineCutApplied.value } : {}),
        ...(transitionType !== undefined ? { transitionType } : {}),
        ...(transitionDurationSeconds.value !== undefined ? { transitionDurationSeconds: transitionDurationSeconds.value } : {}),
        ...(subtitleCount.value !== undefined ? { subtitleCount: subtitleCount.value } : {}),
        ...(burnSubtitles.value !== undefined ? { burnSubtitles: burnSubtitles.value } : {}),
        ...(hasBgm.value !== undefined ? { hasBgm: hasBgm.value } : {}),
        ...(hasVoiceover.value !== undefined ? { hasVoiceover: hasVoiceover.value } : {}),
        roughCutGenerated: raw.roughCutGenerated,
        ...(roughCutRelativePath.value !== undefined ? { roughCutRelativePath: roughCutRelativePath.value } : {}),
        ...(roughCutByteLength.value !== undefined ? { roughCutByteLength: roughCutByteLength.value } : {}),
        ...(roughCutSha256.value !== undefined ? { roughCutSha256: roughCutSha256.value } : {}),
        ...(roughCutNote.value !== undefined ? { roughCutNote: roughCutNote.value } : {}),
        createdAt,
    };
}

export function validateAudioAssetSummary(raw: unknown): HNAudioAssetSummary | null {
    if (!isRecord(raw)) return null;
    const audioId = readRequiredNonEmptyString(raw, "audioId");
    const projectId = readRequiredNonEmptyString(raw, "projectId");
    const label = readRequiredNonEmptyString(raw, "label");
    const originalName = readRequiredNonEmptyString(raw, "originalName");
    const mimeType = readRequiredNonEmptyString(raw, "mimeType");
    const sha256 = readRequiredNonEmptyString(raw, "sha256");
    const relativePath = readRequiredNonEmptyString(raw, "relativePath");
    const createdAt = readRequiredNonEmptyString(raw, "createdAt");
    const durationSeconds = readOptionalNonNegFiniteNumber(raw, "durationSeconds");

    if (
        audioId === null ||
        !isSafeHandoffId(audioId) ||
        projectId === null ||
        label === null ||
        originalName === null ||
        mimeType === null ||
        !ALLOWED_AUDIO_MIMES.has(mimeType) ||
        sha256 === null ||
        relativePath === null ||
        createdAt === null ||
        !isNonNegSafeInt(raw.byteLength) ||
        raw.byteLength <= 0 ||
        !durationSeconds.ok
    ) {
        return null;
    }

    return {
        audioId,
        projectId,
        label,
        originalName,
        mimeType,
        byteLength: raw.byteLength,
        sha256,
        ...(durationSeconds.value !== undefined && durationSeconds.value > 0
            ? { durationSeconds: durationSeconds.value }
            : {}),
        relativePath,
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
    const parsed = await parseJSONObject(response, `交接包列表响应格式无效 (${response.status})`);
    if (!response.ok || parsed.code !== 0 || !isRecord(parsed.data)) {
        const msg = typeof parsed.msg === "string" && parsed.msg.trim() ? parsed.msg : `交接包列表读取失败 (${response.status})`;
        throw new Error(msg);
    }
    const d = parsed.data;
    if (d.projectId !== input.projectId || typeof d.ffmpegAvailable !== "boolean" || !Array.isArray(d.handoffs)) {
        throw new Error("交接包列表结构无效");
    }
    const handoffs: HNHandoffSummary[] = [];
    for (const item of d.handoffs) {
        const validated = validateHandoffSummary(item);
        if (!validated || validated.projectId !== input.projectId) {
            throw new Error("交接包列表结构无效");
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
        fps?: HNHandoffFPS;
        includeRoughCut?: boolean;
        clips?: HNHandoffClipEdit[];
        transition?: HNHandoffTransition;
        burnSubtitles?: boolean;
        audioMix?: HNHandoffAudioMix;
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
    if (input.fps !== undefined && !isHNHandoffFPS(input.fps)) {
        throw new Error("不支持的帧率，仅支持 24 或 30 fps");
    }
    const draftName = validateDraftName(input.draftName);
    const includeRoughCut = input.includeRoughCut ?? true;
    if (typeof includeRoughCut !== "boolean") {
        throw new Error("成片拼接选项无效");
    }
    if (input.transition !== undefined && !isHNHandoffTransitionType(input.transition.type)) {
        throw new Error("不支持的转场类型");
    }

    const payload: Record<string, unknown> = {
        draftName,
        aspectRatio,
        includeRoughCut,
    };
    if (input.fps !== undefined) {
        payload.fps = input.fps;
    }
    if (input.clips && input.clips.length > 0) {
        payload.clips = input.clips;
    }
    if (input.transition && input.transition.type !== "none") {
        payload.transition = input.transition;
    }
    if (input.burnSubtitles === true) {
        payload.burnSubtitles = true;
    }
    if (input.audioMix) {
        payload.audioMix = input.audioMix;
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
            body: JSON.stringify(payload),
        }
    );
    const parsed = await parseJSONObject(response, `生成交接包响应格式无效 (${response.status})`);
    if (!response.ok || parsed.code !== 0 || !isRecord(parsed.data)) {
        const msg = typeof parsed.msg === "string" && parsed.msg.trim() ? parsed.msg : `生成交接包失败 (${response.status})`;
        throw new Error(msg);
    }
    const summary = validateHandoffSummary(parsed.data);
    if (!summary || summary.projectId !== input.projectId) {
        throw new Error("交接包响应结构无效");
    }
    return summary;
}

export async function fetchHNRoughCutBlob(
    input: { projectId: string; handoffId: string },
    { request = fetch }: Dependencies = {}
): Promise<Blob> {
    if (!isHNProjectId(input.projectId) || !isSafeHandoffId(input.handoffId)) {
        throw new Error("HN 成片标识无效");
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
        throw new Error(`无法读取成片内容 (${response.status})`);
    }
    const mime = normalizeMimeType(response.headers.get("content-type"));
    if (mime !== "video/mp4") {
        throw new Error(`不支持的成片格式 (${mime || "unknown"})`);
    }
    return await response.blob();
}

export async function fetchHNFCPXMLBlob(
    input: { projectId: string; handoffId: string },
    { request = fetch }: Dependencies = {}
): Promise<Blob> {
    if (!isHNProjectId(input.projectId) || !isSafeHandoffId(input.handoffId)) {
        throw new Error("HN FCPXML 标识无效");
    }
    const base = await resolveLocalBackendBase(request);
    const response = await request(
        `${base}/api/hn/projects/${encodeURIComponent(input.projectId)}/handoffs/${encodeURIComponent(input.handoffId)}/fcpxml`,
        {
            method: "GET",
            credentials: "omit",
            cache: "no-store",
            headers: { "X-HN-Local-Request": "1" },
        }
    );
    if (!response.ok) {
        throw new Error(`无法读取 FCPXML 工程 (${response.status})`);
    }
    const mime = normalizeMimeType(response.headers.get("content-type"));
    if (mime !== "application/xml" && mime !== "text/xml") {
        throw new Error(`不支持的 FCPXML 内容格式 (${mime || "unknown"})`);
    }
    return await response.blob();
}

export async function fetchHNSubtitlesBlob(
    input: { projectId: string; handoffId: string },
    { request = fetch }: Dependencies = {}
): Promise<Blob> {
    if (!isHNProjectId(input.projectId) || !isSafeHandoffId(input.handoffId)) {
        throw new Error("HN 字幕标识无效");
    }
    const base = await resolveLocalBackendBase(request);
    const response = await request(
        `${base}/api/hn/projects/${encodeURIComponent(input.projectId)}/handoffs/${encodeURIComponent(input.handoffId)}/subtitles`,
        {
            method: "GET",
            credentials: "omit",
            cache: "no-store",
            headers: { "X-HN-Local-Request": "1" },
        }
    );
    if (!response.ok) {
        throw new Error(`无法读取 SRT 字幕文件 (${response.status})`);
    }
    const mime = normalizeMimeType(response.headers.get("content-type"));
    if (mime !== "application/x-subrip" && mime !== "text/plain") {
        throw new Error(`不支持的字幕内容格式 (${mime || "unknown"})`);
    }
    return await response.blob();
}

export async function fetchHNAudioAssets(
    input: { projectId: string },
    { request = fetch }: Dependencies = {}
): Promise<HNAudioAssetListResponse> {
    if (!isHNProjectId(input.projectId)) {
        throw new Error("HN 项目标识无效");
    }
    const base = await resolveLocalBackendBase(request);
    const response = await request(
        `${base}/api/hn/projects/${encodeURIComponent(input.projectId)}/handoffs/audio-assets`,
        {
            method: "GET",
            credentials: "omit",
            cache: "no-store",
            headers: { "X-HN-Local-Request": "1" },
        }
    );
    const parsed = await parseJSONObject(response, `音频素材列表响应格式无效 (${response.status})`);
    if (!response.ok || parsed.code !== 0 || !isRecord(parsed.data)) {
        const msg = typeof parsed.msg === "string" && parsed.msg.trim() ? parsed.msg : `音频素材列表读取失败 (${response.status})`;
        throw new Error(msg);
    }
    const d = parsed.data;
    if (d.projectId !== input.projectId || !Array.isArray(d.assets)) {
        throw new Error("音频素材列表结构无效");
    }
    const assets: HNAudioAssetSummary[] = [];
    for (const item of d.assets) {
        const validated = validateAudioAssetSummary(item);
        if (!validated || validated.projectId !== input.projectId) {
            throw new Error("音频素材列表结构无效");
        }
        assets.push(validated);
    }
    return { projectId: d.projectId, assets };
}

export async function uploadHNAudioAsset(
    input: { projectId: string; file: File; label?: string },
    { request = fetch }: Dependencies = {}
): Promise<HNAudioAssetSummary> {
    if (!isHNProjectId(input.projectId)) {
        throw new Error("HN 项目标识无效");
    }
    if (!input.file || input.file.size <= 0 || input.file.size > MAX_AUDIO_UPLOAD_BYTES) {
        throw new Error("音频文件为空或超过 32 MiB 限制");
    }
    const form = new FormData();
    form.append("file", input.file, input.file.name);
    if (input.label && input.label.trim()) {
        form.append("label", input.label.trim());
    }

    const base = await resolveLocalBackendBase(request);
    const response = await request(
        `${base}/api/hn/projects/${encodeURIComponent(input.projectId)}/handoffs/audio-assets`,
        {
            method: "POST",
            credentials: "omit",
            cache: "no-store",
            headers: { "X-HN-Local-Request": "1" },
            body: form,
        }
    );
    const parsed = await parseJSONObject(response, `上传音频响应格式无效 (${response.status})`);
    if (!response.ok || parsed.code !== 0 || !isRecord(parsed.data)) {
        const msg = typeof parsed.msg === "string" && parsed.msg.trim() ? parsed.msg : `上传音频失败 (${response.status})`;
        throw new Error(msg);
    }
    const summary = validateAudioAssetSummary(parsed.data);
    if (!summary || summary.projectId !== input.projectId) {
        throw new Error("上传音频响应结构无效");
    }
    return summary;
}

export async function deleteHNAudioAsset(
    input: { projectId: string; audioId: string },
    { request = fetch }: Dependencies = {}
): Promise<void> {
    if (!isHNProjectId(input.projectId) || !isSafeHandoffId(input.audioId)) {
        throw new Error("HN 音频素材标识无效");
    }
    const base = await resolveLocalBackendBase(request);
    const response = await request(
        `${base}/api/hn/projects/${encodeURIComponent(input.projectId)}/handoffs/audio-assets/${encodeURIComponent(input.audioId)}`,
        {
            method: "DELETE",
            credentials: "omit",
            cache: "no-store",
            headers: { "X-HN-Local-Request": "1" },
        }
    );
    const parsed = await parseJSONObject(response, `删除音频响应格式无效 (${response.status})`);
    if (!response.ok || parsed.code !== 0) {
        const msg = typeof parsed.msg === "string" && parsed.msg.trim() ? parsed.msg : `删除音频失败 (${response.status})`;
        throw new Error(msg);
    }
}

export async function fetchHNAudioAssetBlob(
    input: { projectId: string; audioId: string },
    { request = fetch }: Dependencies = {}
): Promise<Blob> {
    if (!isHNProjectId(input.projectId) || !isSafeHandoffId(input.audioId)) {
        throw new Error("HN 音频素材标识无效");
    }
    const base = await resolveLocalBackendBase(request);
    const response = await request(
        `${base}/api/hn/projects/${encodeURIComponent(input.projectId)}/handoffs/audio-assets/${encodeURIComponent(input.audioId)}/content`,
        {
            method: "GET",
            credentials: "omit",
            cache: "no-store",
            headers: { "X-HN-Local-Request": "1" },
        }
    );
    if (!response.ok) {
        throw new Error(`无法读取音频素材内容 (${response.status})`);
    }
    const mime = normalizeMimeType(response.headers.get("content-type"));
    if (!ALLOWED_AUDIO_MIMES.has(mime)) {
        throw new Error(`不支持的音频格式 (${mime || "unknown"})`);
    }
    return await response.blob();
}
