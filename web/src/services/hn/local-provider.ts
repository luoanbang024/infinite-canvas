import { isHNProjectId, localBackendURL } from "./local-reference";
import type { LocalArchiveFacts } from "./local-result-archive";

export const HN_GOOGLE_PROVIDER_IDENTITY = "google-agent-platform-interactions-v1beta1";

export type HNVideoProviderStatus = {
    providerIdentity: string;
    configured: boolean;
    authMode: string;
    defaultModel: string;
    deliveryMode: string;
    projectBound: boolean;
    bucketBound: boolean;
};

export type HNProvidersStatusPayload = {
    projectsRootConfigured: boolean;
    providers: HNVideoProviderStatus[];
};

export type HNTaskBinding = {
    id: string;
    projectId: string;
    generationId: string;
    providerTaskId: string;
    providerIdentity?: string;
    bindingState: string;
    lastPolledAt?: string;
    errorClass?: string;
    createdAt: string;
    updatedAt: string;
};

export type HNProviderPollArchiveOutcome = {
    taskBindingId: string;
    generationId: string;
    providerIdentity: string;
    providerTaskId: string;
    state: "queued" | "running" | "succeeded" | "failed" | "cancelled";
    terminal: boolean;
    polledAt: string;
    safeFailureClass?: string;
    archive?: LocalArchiveFacts;
};

export type HNGenerationExecutionState = {
    projectId: string;
    generationId: string;
    status: string;
    submissionState: string;
    frozen: boolean;
    frozenHash?: string;
    model?: string;
    providerIdentity?: string;
    taskBindingId?: string;
    providerTaskId?: string;
    bindingState?: string;
    lastPolledAt?: string;
    errorClass?: string;
    archive?: LocalArchiveFacts;
};

type Dependencies = { request?: typeof fetch };

const VALID_POLL_STATES = new Set(["queued", "running", "succeeded", "failed", "cancelled"]);
const SHA256_RE = /^[a-f0-9]{64}$/;

function isRecord(value: unknown): value is Record<string, unknown> {
    return typeof value === "object" && value !== null && !Array.isArray(value);
}

async function parseJSONObject(response: Response, fallbackMessage: string): Promise<Record<string, unknown>> {
    let parsed: unknown;
    try {
        parsed = await response.json();
    } catch {
        throw new Error(fallbackMessage);
    }
    if (!isRecord(parsed)) {
        throw new Error(fallbackMessage);
    }
    return parsed;
}

function validateArchiveFacts(value: unknown): LocalArchiveFacts {
    if (!isRecord(value)) {
        throw new Error("HN 归档回执格式无效");
    }
    const {
        resultId,
        generationId,
        archiveJobId,
        resultStatus,
        archiveStatus,
        archivedRelativePath,
        sha256,
        byteLength,
        mimeType,
    } = value;
    if (
        typeof resultId !== "string" ||
        !isHNProjectId(resultId) ||
        typeof generationId !== "string" ||
        !isHNProjectId(generationId) ||
        typeof archiveJobId !== "string" ||
        !isHNProjectId(archiveJobId) ||
        typeof resultStatus !== "string" ||
        typeof archiveStatus !== "string" ||
        typeof archivedRelativePath !== "string" ||
        typeof sha256 !== "string" ||
        !SHA256_RE.test(sha256) ||
        typeof byteLength !== "number" ||
        !Number.isSafeInteger(byteLength) ||
        byteLength <= 0 ||
        typeof mimeType !== "string"
    ) {
        throw new Error("HN 归档回执字段校验失败");
    }
    return {
        resultId,
        generationId,
        archiveJobId,
        resultStatus,
        archiveStatus,
        archivedRelativePath,
        sha256,
        byteLength,
        mimeType,
    };
}

function validateProviderStatus(value: unknown): HNVideoProviderStatus {
    if (!isRecord(value)) {
        throw new Error("HN Provider 状态项格式无效");
    }
    const { providerIdentity, configured, authMode, defaultModel, deliveryMode, projectBound, bucketBound } = value;
    if (
        typeof providerIdentity !== "string" ||
        typeof configured !== "boolean" ||
        typeof authMode !== "string" ||
        typeof defaultModel !== "string" ||
        typeof deliveryMode !== "string" ||
        typeof projectBound !== "boolean" ||
        typeof bucketBound !== "boolean"
    ) {
        throw new Error("HN Provider 状态字段无效");
    }
    return { providerIdentity, configured, authMode, defaultModel, deliveryMode, projectBound, bucketBound };
}

async function discoverBackendBase(request: typeof fetch): Promise<string> {
    const discovery = await request("/api/hn/local-endpoint", { credentials: "omit", cache: "no-store" });
    const endpoint = await parseJSONObject(discovery, "无法获取本机 HN 后端地址");
    const data = isRecord(endpoint.data) ? endpoint.data : null;
    if (!discovery.ok || endpoint.code !== 0 || !data || typeof data.url !== "string") {
        throw new Error("无法获取本机 HN 后端地址");
    }
    return localBackendURL(data.url);
}

async function hnProviderRequest(
    path: string,
    init: { method: "GET" | "POST"; body?: object },
    { request = fetch }: Dependencies = {}
): Promise<unknown> {
    const base = await discoverBackendBase(request);
    const headers: Record<string, string> = { "X-HN-Local-Request": "1" };
    let body: string | undefined;
    if (init.body !== undefined) {
        headers["Content-Type"] = "application/json";
        body = JSON.stringify(init.body);
    }
    const response = await request(`${base}${path}`, {
        method: init.method,
        credentials: "omit",
        cache: "no-store",
        headers,
        body,
    });
    const parsed = await parseJSONObject(response, `HN Provider 响应格式无效 (${response.status})`);
    if (!response.ok || parsed.code !== 0 || parsed.data === undefined) {
        const msg = typeof parsed.msg === "string" && parsed.msg.trim() ? parsed.msg : `HN Provider 请求失败 (${response.status})`;
        throw new Error(msg);
    }
    return parsed.data;
}

export async function fetchHNProviderStatus(dependencies: Dependencies = {}): Promise<HNProvidersStatusPayload> {
    const raw = await hnProviderRequest("/api/hn/providers/status", { method: "GET" }, dependencies);
    if (!isRecord(raw) || typeof raw.projectsRootConfigured !== "boolean" || !Array.isArray(raw.providers)) {
        throw new Error("HN Provider 状态响应结构无效");
    }
    return {
        projectsRootConfigured: raw.projectsRootConfigured,
        providers: raw.providers.map(validateProviderStatus),
    };
}

export async function fetchHNGenerationExecution(
    input: { projectId: string; generationId: string },
    dependencies: Dependencies = {}
): Promise<HNGenerationExecutionState> {
    if (!isHNProjectId(input.projectId) || !isHNProjectId(input.generationId)) {
        throw new Error("HN 项目或 Generation 标识无效");
    }
    const raw = await hnProviderRequest(
        `/api/hn/projects/${encodeURIComponent(input.projectId)}/generations/${encodeURIComponent(input.generationId)}/execution`,
        { method: "GET" },
        dependencies
    );
    if (
        !isRecord(raw) ||
        raw.projectId !== input.projectId ||
        raw.generationId !== input.generationId ||
        typeof raw.status !== "string" ||
        typeof raw.submissionState !== "string" ||
        typeof raw.frozen !== "boolean"
    ) {
        throw new Error("HN 执行状态响应结构无效");
    }
    const state: HNGenerationExecutionState = {
        projectId: raw.projectId,
        generationId: raw.generationId,
        status: raw.status,
        submissionState: raw.submissionState,
        frozen: raw.frozen,
        frozenHash: typeof raw.frozenHash === "string" ? raw.frozenHash : undefined,
        model: typeof raw.model === "string" ? raw.model : undefined,
        providerIdentity: typeof raw.providerIdentity === "string" ? raw.providerIdentity : undefined,
        taskBindingId: typeof raw.taskBindingId === "string" ? raw.taskBindingId : undefined,
        providerTaskId: typeof raw.providerTaskId === "string" ? raw.providerTaskId : undefined,
        bindingState: typeof raw.bindingState === "string" ? raw.bindingState : undefined,
        lastPolledAt: typeof raw.lastPolledAt === "string" ? raw.lastPolledAt : undefined,
        errorClass: typeof raw.errorClass === "string" ? raw.errorClass : undefined,
    };
    if (raw.archive !== undefined && raw.archive !== null) {
        state.archive = validateArchiveFacts(raw.archive);
    }
    return state;
}

export async function submitHNGeneration(
    input: { projectId: string; generationId: string; providerIdentity?: string },
    dependencies: Dependencies = {}
): Promise<HNTaskBinding> {
    if (!isHNProjectId(input.projectId) || !isHNProjectId(input.generationId)) {
        throw new Error("HN 项目或 Generation 标识无效");
    }
    const raw = await hnProviderRequest(
        `/api/hn/projects/${encodeURIComponent(input.projectId)}/generations/${encodeURIComponent(input.generationId)}/submit`,
        { method: "POST", body: { providerIdentity: input.providerIdentity ?? HN_GOOGLE_PROVIDER_IDENTITY } },
        dependencies
    );
    if (
        !isRecord(raw) ||
        typeof raw.id !== "string" ||
        !isHNProjectId(raw.id) ||
        raw.projectId !== input.projectId ||
        raw.generationId !== input.generationId ||
        typeof raw.providerTaskId !== "string" ||
        !raw.providerTaskId ||
        typeof raw.bindingState !== "string" ||
        typeof raw.createdAt !== "string" ||
        typeof raw.updatedAt !== "string"
    ) {
        throw new Error("HN 提交回执结构无效");
    }
    return {
        id: raw.id,
        projectId: raw.projectId,
        generationId: raw.generationId,
        providerTaskId: raw.providerTaskId,
        providerIdentity: typeof raw.providerIdentity === "string" ? raw.providerIdentity : undefined,
        bindingState: raw.bindingState,
        lastPolledAt: typeof raw.lastPolledAt === "string" ? raw.lastPolledAt : undefined,
        errorClass: typeof raw.errorClass === "string" ? raw.errorClass : undefined,
        createdAt: raw.createdAt,
        updatedAt: raw.updatedAt,
    };
}

export async function pollAndArchiveHNTask(
    input: { projectId: string; taskBindingId: string },
    dependencies: Dependencies = {}
): Promise<HNProviderPollArchiveOutcome> {
    if (!isHNProjectId(input.projectId) || !isHNProjectId(input.taskBindingId)) {
        throw new Error("HN 项目或任务绑定标识无效");
    }
    const raw = await hnProviderRequest(
        `/api/hn/projects/${encodeURIComponent(input.projectId)}/task-bindings/${encodeURIComponent(input.taskBindingId)}/poll-archive`,
        { method: "POST" },
        dependencies
    );
    if (
        !isRecord(raw) ||
        raw.taskBindingId !== input.taskBindingId ||
        typeof raw.generationId !== "string" ||
        !isHNProjectId(raw.generationId) ||
        typeof raw.providerIdentity !== "string" ||
        typeof raw.providerTaskId !== "string" ||
        typeof raw.state !== "string" ||
        !VALID_POLL_STATES.has(raw.state) ||
        typeof raw.terminal !== "boolean" ||
        typeof raw.polledAt !== "string"
    ) {
        throw new Error("HN 轮询归档回执结构无效");
    }
    const outcome: HNProviderPollArchiveOutcome = {
        taskBindingId: raw.taskBindingId,
        generationId: raw.generationId,
        providerIdentity: raw.providerIdentity,
        providerTaskId: raw.providerTaskId,
        state: raw.state as HNProviderPollArchiveOutcome["state"],
        terminal: raw.terminal,
        polledAt: raw.polledAt,
        safeFailureClass: typeof raw.safeFailureClass === "string" ? raw.safeFailureClass : undefined,
    };
    if (raw.archive !== undefined && raw.archive !== null) {
        outcome.archive = validateArchiveFacts(raw.archive);
    }
    return outcome;
}
