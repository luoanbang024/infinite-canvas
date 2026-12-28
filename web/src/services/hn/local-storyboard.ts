import { isHNProjectId, localBackendURL } from "./local-reference";
import { isHNHandoffAspectRatio, type HNHandoffAspectRatio } from "./local-handoff";

export type HNStoryboardProvider = "ai-studio" | "gemini-cli";
export type HNAIStudioModel =
    | "gemini-3.5-flash-lite"
    | "gemini-3.8-flash"
    | "gemini-3.6-flash"
    | "gemini-3-flash-preview"
    | "gemini-3.1-pro-preview";
export type HNGeminiCLIModel = "gemini-2.5-pro" | "auto" | "gemini-3.5-flash" | "gemini-3.1-flash-lite";
export type HNGeminiCLIProfileId = "default" | "pro-1" | "pro-2";

export type HNAIStudioStatus = {
    configured: boolean;
    defaultModel: string;
    models: string[];
};

export type HNGeminiCLIProfileStatus = {
    id: HNGeminiCLIProfileId;
    label: string;
    authenticated: boolean;
};

export type HNGeminiCLIStatus = {
    available: boolean;
    models: string[];
    profiles: HNGeminiCLIProfileStatus[];
};

export type HNStoryboardShot = {
    shotIndex: number;
    title: string;
    visualPrompt: string;
    cameraMotion?: string;
    durationSeconds: number;
    subtitleText?: string;
    referenceHints?: string[];
    appliedShotId?: string;
    appliedGenerationId?: string;
    appliedNodeId?: string;
};

export type HNStoryboardDraft = {
    projectId: string;
    title: string;
    aspectRatio: HNHandoffAspectRatio;
    styleHint?: string;
    source: string;
    model?: string;
    profile?: string;
    shots: HNStoryboardShot[];
    updatedAt: string;
};

export type HNStoryboardStatusResponse = {
    projectId: string;
    aiStudio: HNAIStudioStatus;
    cli: HNGeminiCLIStatus;
    draft?: HNStoryboardDraft;
};

export type HNStoryboardApplyResult = {
    draft: HNStoryboardDraft;
    appliedCount: number;
    preparedCount: number;
};

export const GEMINI_WEB_STORYBOARD_PROMPT_TEMPLATE = `请作为专业影视分镜导演，将下方剧本拆解为 5 个可直接用于 AI 视频生成的结构化分镜。
严格只输出纯 JSON（不要额外解释）：
{
  "title": "短片标题",
  "shots": [
    {
      "shotIndex": 1,
      "title": "镜头标题",
      "visualPrompt": "具象画面提示词（主体、景别、光影、氛围、动作细节）",
      "cameraMotion": "缓慢推进",
      "durationSeconds": 5,
      "subtitleText": "该镜头字幕或旁白",
      "referenceHints": ["主角", "海边礁石"]
    }
  ]
}

【在这里粘贴你的剧本或故事梗概】`;

type Dependencies = { request?: typeof fetch };

const ALLOWED_PROFILES = new Set<string>(["default", "pro-1", "pro-2"]);

function isRecord(value: unknown): value is Record<string, unknown> {
    return typeof value === "object" && value !== null && !Array.isArray(value);
}

function readOptionalString(obj: Record<string, unknown>, key: string): { ok: true; value?: string } | { ok: false } {
    const v = obj[key];
    if (v === undefined) return { ok: true };
    if (typeof v === "string") return { ok: true, value: v };
    return { ok: false };
}

export function isHNGeminiCLIProfileId(value: unknown): value is HNGeminiCLIProfileId {
    return typeof value === "string" && ALLOWED_PROFILES.has(value);
}

export function validateStoryboardShot(raw: unknown): HNStoryboardShot | null {
    if (!isRecord(raw)) return null;
    const shotIndex = raw.shotIndex;
    const title = raw.title;
    const visualPrompt = raw.visualPrompt;
    const durationSeconds = raw.durationSeconds;
    const cameraMotion = readOptionalString(raw, "cameraMotion");
    const subtitleText = readOptionalString(raw, "subtitleText");
    const appliedShotId = readOptionalString(raw, "appliedShotId");
    const appliedGenerationId = readOptionalString(raw, "appliedGenerationId");
    const appliedNodeId = readOptionalString(raw, "appliedNodeId");

    if (
        typeof shotIndex !== "number" ||
        !Number.isSafeInteger(shotIndex) ||
        shotIndex < 1 ||
        typeof title !== "string" ||
        title.length === 0 ||
        typeof visualPrompt !== "string" ||
        visualPrompt.length === 0 ||
        typeof durationSeconds !== "number" ||
        !Number.isSafeInteger(durationSeconds) ||
        durationSeconds < 1 ||
        durationSeconds > 60 ||
        !cameraMotion.ok ||
        !subtitleText.ok ||
        !appliedShotId.ok ||
        !appliedGenerationId.ok ||
        !appliedNodeId.ok
    ) {
        return null;
    }

    let referenceHints: string[] | undefined;
    if (raw.referenceHints !== undefined) {
        if (!Array.isArray(raw.referenceHints) || raw.referenceHints.some((item) => typeof item !== "string")) {
            return null;
        }
        referenceHints = raw.referenceHints as string[];
    }

    return {
        shotIndex,
        title,
        visualPrompt,
        ...(cameraMotion.value !== undefined ? { cameraMotion: cameraMotion.value } : {}),
        durationSeconds,
        ...(subtitleText.value !== undefined ? { subtitleText: subtitleText.value } : {}),
        ...(referenceHints !== undefined ? { referenceHints } : {}),
        ...(appliedShotId.value !== undefined ? { appliedShotId: appliedShotId.value } : {}),
        ...(appliedGenerationId.value !== undefined ? { appliedGenerationId: appliedGenerationId.value } : {}),
        ...(appliedNodeId.value !== undefined ? { appliedNodeId: appliedNodeId.value } : {}),
    };
}

export function validateStoryboardDraft(raw: unknown): HNStoryboardDraft | null {
    if (!isRecord(raw)) return null;
    const projectId = raw.projectId;
    const title = raw.title;
    const source = raw.source;
    const updatedAt = raw.updatedAt;
    const styleHint = readOptionalString(raw, "styleHint");
    const model = readOptionalString(raw, "model");
    const profile = readOptionalString(raw, "profile");
    if (
        typeof projectId !== "string" ||
        projectId.length === 0 ||
        typeof title !== "string" ||
        title.length === 0 ||
        !isHNHandoffAspectRatio(raw.aspectRatio) ||
        typeof source !== "string" ||
        source.length === 0 ||
        typeof updatedAt !== "string" ||
        updatedAt.length === 0 ||
        !Array.isArray(raw.shots) ||
        raw.shots.length === 0 ||
        !styleHint.ok ||
        !model.ok ||
        !profile.ok
    ) {
        return null;
    }
    const shots: HNStoryboardShot[] = [];
    for (const item of raw.shots) {
        const s = validateStoryboardShot(item);
        if (!s) return null;
        shots.push(s);
    }
    return {
        projectId,
        title,
        aspectRatio: raw.aspectRatio,
        ...(styleHint.value !== undefined ? { styleHint: styleHint.value } : {}),
        source,
        ...(model.value !== undefined ? { model: model.value } : {}),
        ...(profile.value !== undefined ? { profile: profile.value } : {}),
        shots,
        updatedAt,
    };
}

function validateAIStudioStatus(raw: unknown): HNAIStudioStatus | null {
    if (
        !isRecord(raw) ||
        typeof raw.configured !== "boolean" ||
        typeof raw.defaultModel !== "string" ||
        !Array.isArray(raw.models) ||
        raw.models.some((m) => typeof m !== "string")
    ) {
        return null;
    }
    return {
        configured: raw.configured,
        defaultModel: raw.defaultModel,
        models: raw.models as string[],
    };
}

function validateCLIStatus(raw: unknown): HNGeminiCLIStatus | null {
    if (!isRecord(raw) || typeof raw.available !== "boolean" || !Array.isArray(raw.models) || !Array.isArray(raw.profiles)) {
        return null;
    }
    if (raw.models.some((m) => typeof m !== "string")) return null;
    const profiles: HNGeminiCLIProfileStatus[] = [];
    for (const p of raw.profiles) {
        if (
            !isRecord(p) ||
            !isHNGeminiCLIProfileId(p.id) ||
            typeof p.label !== "string" ||
            typeof p.authenticated !== "boolean"
        ) {
            return null;
        }
        profiles.push({ id: p.id, label: p.label, authenticated: p.authenticated });
    }
    return {
        available: raw.available,
        models: raw.models as string[],
        profiles,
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

export async function fetchHNStoryboardStatus(
    input: { projectId: string },
    { request = fetch }: Dependencies = {}
): Promise<HNStoryboardStatusResponse> {
    if (!isHNProjectId(input.projectId)) {
        throw new Error("HN 项目标识无效");
    }
    const base = await resolveLocalBackendBase(request);
    const response = await request(
        `${base}/api/hn/projects/${encodeURIComponent(input.projectId)}/storyboard/status`,
        {
            method: "GET",
            credentials: "omit",
            cache: "no-store",
            headers: { "X-HN-Local-Request": "1" },
        }
    );
    const parsed = await parseJSONObject(response, `剧本拆镜状态响应无效 (${response.status})`);
    if (!response.ok || parsed.code !== 0 || !isRecord(parsed.data)) {
        const msg = typeof parsed.msg === "string" && parsed.msg.trim() ? parsed.msg : `无法读取剧本拆镜状态 (${response.status})`;
        throw new Error(msg);
    }
    const d = parsed.data;
    const aiStudio = validateAIStudioStatus(d.aiStudio);
    const cli = validateCLIStatus(d.cli);
    if (d.projectId !== input.projectId || !aiStudio || !cli) {
        throw new Error("剧本拆镜状态结构无效");
    }
    let draft: HNStoryboardDraft | undefined;
    if (d.draft !== undefined && d.draft !== null) {
        const valid = validateStoryboardDraft(d.draft);
        if (!valid || valid.projectId !== input.projectId) {
            throw new Error("剧本分镜草稿结构无效");
        }
        draft = valid;
    }
    return { projectId: d.projectId, aiStudio, cli, ...(draft ? { draft } : {}) };
}

export async function breakdownHNStoryboard(
    input: {
        projectId: string;
        provider?: HNStoryboardProvider;
        scriptText: string;
        targetShotCount?: number;
        aspectRatio?: HNHandoffAspectRatio;
        styleHint?: string;
        model?: HNAIStudioModel | HNGeminiCLIModel;
        profile?: HNGeminiCLIProfileId;
    },
    { request = fetch }: Dependencies = {}
): Promise<HNStoryboardDraft> {
    if (!isHNProjectId(input.projectId)) {
        throw new Error("HN 项目标识无效");
    }
    const scriptText = input.scriptText.trim();
    if (Array.from(scriptText).length < 10) {
        throw new Error("请至少输入 10 个字的剧本或故事梗概");
    }
    const provider: HNStoryboardProvider = input.provider ?? "ai-studio";
    const base = await resolveLocalBackendBase(request);
    const response = await request(
        `${base}/api/hn/projects/${encodeURIComponent(input.projectId)}/storyboard/breakdown`,
        {
            method: "POST",
            credentials: "omit",
            cache: "no-store",
            headers: {
                "Content-Type": "application/json",
                "X-HN-Local-Request": "1",
            },
            body: JSON.stringify({
                provider,
                scriptText,
                targetShotCount: input.targetShotCount ?? 5,
                aspectRatio: input.aspectRatio ?? "16:9",
                styleHint: input.styleHint?.trim() ?? "",
                model: input.model ?? (provider === "ai-studio" ? "gemini-3.5-flash-lite" : "gemini-2.5-pro"),
                ...(provider === "gemini-cli" ? { profile: input.profile ?? "pro-1" } : {}),
            }),
        }
    );
    const parsed = await parseJSONObject(response, `自动拆镜响应无效 (${response.status})`);
    if (!response.ok || parsed.code !== 0 || !isRecord(parsed.data)) {
        const msg = typeof parsed.msg === "string" && parsed.msg.trim() ? parsed.msg : `自动拆镜失败 (${response.status})`;
        throw new Error(msg);
    }
    const draft = validateStoryboardDraft(parsed.data);
    if (!draft || draft.projectId !== input.projectId) {
        throw new Error("返回的分镜结构无效");
    }
    return draft;
}

export async function importHNStoryboard(
    input: {
        projectId: string;
        rawJson: string;
        aspectRatio?: HNHandoffAspectRatio;
        styleHint?: string;
    },
    { request = fetch }: Dependencies = {}
): Promise<HNStoryboardDraft> {
    if (!isHNProjectId(input.projectId)) {
        throw new Error("HN 项目标识无效");
    }
    const rawJson = input.rawJson.trim();
    if (!rawJson) {
        throw new Error("请先粘贴从 Gemini 网页复制的分镜 JSON");
    }
    const base = await resolveLocalBackendBase(request);
    const response = await request(
        `${base}/api/hn/projects/${encodeURIComponent(input.projectId)}/storyboard/import`,
        {
            method: "POST",
            credentials: "omit",
            cache: "no-store",
            headers: {
                "Content-Type": "application/json",
                "X-HN-Local-Request": "1",
            },
            body: JSON.stringify({
                rawJson,
                aspectRatio: input.aspectRatio ?? "16:9",
                styleHint: input.styleHint?.trim() ?? "",
            }),
        }
    );
    const parsed = await parseJSONObject(response, `导入分镜响应无效 (${response.status})`);
    if (!response.ok || parsed.code !== 0 || !isRecord(parsed.data)) {
        const msg = typeof parsed.msg === "string" && parsed.msg.trim() ? parsed.msg : `导入分镜失败 (${response.status})`;
        throw new Error(msg);
    }
    const draft = validateStoryboardDraft(parsed.data);
    if (!draft || draft.projectId !== input.projectId) {
        throw new Error("导入的分镜结构无效");
    }
    return draft;
}

export async function applyHNStoryboard(
    input: {
        projectId: string;
        title: string;
        aspectRatio: HNHandoffAspectRatio;
        styleHint?: string;
        source?: string;
        model?: string;
        profile?: string;
        shots: HNStoryboardShot[];
    },
    { request = fetch }: Dependencies = {}
): Promise<HNStoryboardApplyResult> {
    if (!isHNProjectId(input.projectId)) {
        throw new Error("HN 项目标识无效");
    }
    if (!Array.isArray(input.shots) || input.shots.length === 0) {
        throw new Error("至少需要 1 个有效镜头才能批量建镜");
    }
    const base = await resolveLocalBackendBase(request);
    const response = await request(
        `${base}/api/hn/projects/${encodeURIComponent(input.projectId)}/storyboard/apply`,
        {
            method: "POST",
            credentials: "omit",
            cache: "no-store",
            headers: {
                "Content-Type": "application/json",
                "X-HN-Local-Request": "1",
            },
            body: JSON.stringify({
                title: input.title,
                aspectRatio: input.aspectRatio,
                styleHint: input.styleHint ?? "",
                source: input.source ?? "manual-import",
                model: input.model ?? "",
                profile: input.profile ?? "",
                shots: input.shots,
            }),
        }
    );
    const parsed = await parseJSONObject(response, `批量建镜响应无效 (${response.status})`);
    if (!response.ok || parsed.code !== 0 || !isRecord(parsed.data)) {
        const msg = typeof parsed.msg === "string" && parsed.msg.trim() ? parsed.msg : `批量建镜失败 (${response.status})`;
        throw new Error(msg);
    }
    const d = parsed.data;
    const draft = validateStoryboardDraft(d.draft);
    if (
        !draft ||
        draft.projectId !== input.projectId ||
        typeof d.appliedCount !== "number" ||
        typeof d.preparedCount !== "number"
    ) {
        throw new Error("批量建镜响应结构无效");
    }
    return {
        draft,
        appliedCount: d.appliedCount,
        preparedCount: d.preparedCount,
    };
}
