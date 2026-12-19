import { isHNProjectId, localBackendURL } from "./local-reference";

export type HNWorkbenchShot = {
    id: string;
    label: string;
    sourceNodeId?: string;
    selectedCandidateId?: string;
    createdAt: string;
    updatedAt: string;
};

export type HNWorkbenchGeneration = {
    id: string;
    nodeId?: string;
    shotId?: string;
    promptPreview: string;
    model?: string;
    providerIdentity?: string;
    status: string;
    submissionState: string;
    frozen: boolean;
    frozenHash?: string;
    referenceCount: number;
    createdAt: string;
    updatedAt: string;
};

export type HNWorkbenchTaskBinding = {
    id: string;
    generationId: string;
    providerTaskId?: string;
    providerIdentity?: string;
    bindingState: string;
    lastPolledAt?: string;
    errorClass?: string;
    createdAt: string;
    updatedAt: string;
};

export type HNWorkbenchResult = {
    id: string;
    generationId: string;
    taskBindingId?: string;
    resultKind: string;
    status: string;
    archiveJobId?: string;
    archivedRelativePath?: string;
    sha256?: string;
    byteLength: number;
    mimeType?: string;
    createdAt: string;
};

export type HNWorkbenchCandidate = {
    id: string;
    shotId: string;
    generationId: string;
    resultId: string;
    label?: string;
    availabilityStatus: string;
    selected: boolean;
    createdAt: string;
};

export type HNWorkbenchSequenceItem = {
    id: string;
    sequenceId: string;
    orderIndex: number;
    shotId: string;
    candidateId: string;
    resultId: string;
    createdAt: string;
    updatedAt: string;
};

export type HNWorkbenchSnapshot = {
    projectId: string;
    exists: boolean;
    shots: HNWorkbenchShot[];
    generations: HNWorkbenchGeneration[];
    taskBindings: HNWorkbenchTaskBinding[];
    results: HNWorkbenchResult[];
    candidates: HNWorkbenchCandidate[];
    mainSequence: HNWorkbenchSequenceItem[];
};

type Dependencies = { request?: typeof fetch };

function isRecord(value: unknown): value is Record<string, unknown> {
    return typeof value === "object" && value !== null && !Array.isArray(value);
}

function isNonNegSafeInt(value: unknown): value is number {
    return typeof value === "number" && Number.isSafeInteger(value) && value >= 0;
}

function readRequiredString(obj: Record<string, unknown>, key: string): string | null {
    const v = obj[key];
    return typeof v === "string" ? v : null;
}

function readOptionalString(obj: Record<string, unknown>, key: string): { ok: true; value?: string } | { ok: false } {
    const v = obj[key];
    if (v === undefined) return { ok: true };
    if (typeof v === "string") return { ok: true, value: v };
    return { ok: false };
}

function validateShot(raw: unknown): HNWorkbenchShot | null {
    if (!isRecord(raw)) return null;
    const id = readRequiredString(raw, "id");
    const label = readRequiredString(raw, "label");
    const createdAt = readRequiredString(raw, "createdAt");
    const updatedAt = readRequiredString(raw, "updatedAt");
    const sourceNodeId = readOptionalString(raw, "sourceNodeId");
    const selectedCandidateId = readOptionalString(raw, "selectedCandidateId");
    if (id === null || label === null || createdAt === null || updatedAt === null || !sourceNodeId.ok || !selectedCandidateId.ok) {
        return null;
    }
    return {
        id,
        label,
        ...(sourceNodeId.value !== undefined ? { sourceNodeId: sourceNodeId.value } : {}),
        ...(selectedCandidateId.value !== undefined ? { selectedCandidateId: selectedCandidateId.value } : {}),
        createdAt,
        updatedAt,
    };
}

function validateGeneration(raw: unknown): HNWorkbenchGeneration | null {
    if (!isRecord(raw)) return null;
    const id = readRequiredString(raw, "id");
    const promptPreview = readRequiredString(raw, "promptPreview");
    const status = readRequiredString(raw, "status");
    const submissionState = readRequiredString(raw, "submissionState");
    const createdAt = readRequiredString(raw, "createdAt");
    const updatedAt = readRequiredString(raw, "updatedAt");
    const nodeId = readOptionalString(raw, "nodeId");
    const shotId = readOptionalString(raw, "shotId");
    const model = readOptionalString(raw, "model");
    const providerIdentity = readOptionalString(raw, "providerIdentity");
    const frozenHash = readOptionalString(raw, "frozenHash");
    if (
        id === null ||
        promptPreview === null ||
        status === null ||
        submissionState === null ||
        createdAt === null ||
        updatedAt === null ||
        typeof raw.frozen !== "boolean" ||
        !isNonNegSafeInt(raw.referenceCount) ||
        !nodeId.ok ||
        !shotId.ok ||
        !model.ok ||
        !providerIdentity.ok ||
        !frozenHash.ok
    ) {
        return null;
    }
    return {
        id,
        ...(nodeId.value !== undefined ? { nodeId: nodeId.value } : {}),
        ...(shotId.value !== undefined ? { shotId: shotId.value } : {}),
        promptPreview,
        ...(model.value !== undefined ? { model: model.value } : {}),
        ...(providerIdentity.value !== undefined ? { providerIdentity: providerIdentity.value } : {}),
        status,
        submissionState,
        frozen: raw.frozen,
        ...(frozenHash.value !== undefined ? { frozenHash: frozenHash.value } : {}),
        referenceCount: raw.referenceCount,
        createdAt,
        updatedAt,
    };
}

function validateTaskBinding(raw: unknown): HNWorkbenchTaskBinding | null {
    if (!isRecord(raw)) return null;
    const id = readRequiredString(raw, "id");
    const generationId = readRequiredString(raw, "generationId");
    const bindingState = readRequiredString(raw, "bindingState");
    const createdAt = readRequiredString(raw, "createdAt");
    const updatedAt = readRequiredString(raw, "updatedAt");
    const providerTaskId = readOptionalString(raw, "providerTaskId");
    const providerIdentity = readOptionalString(raw, "providerIdentity");
    const lastPolledAt = readOptionalString(raw, "lastPolledAt");
    const errorClass = readOptionalString(raw, "errorClass");
    if (
        id === null ||
        generationId === null ||
        bindingState === null ||
        createdAt === null ||
        updatedAt === null ||
        !providerTaskId.ok ||
        !providerIdentity.ok ||
        !lastPolledAt.ok ||
        !errorClass.ok
    ) {
        return null;
    }
    return {
        id,
        generationId,
        ...(providerTaskId.value !== undefined ? { providerTaskId: providerTaskId.value } : {}),
        ...(providerIdentity.value !== undefined ? { providerIdentity: providerIdentity.value } : {}),
        bindingState,
        ...(lastPolledAt.value !== undefined ? { lastPolledAt: lastPolledAt.value } : {}),
        ...(errorClass.value !== undefined ? { errorClass: errorClass.value } : {}),
        createdAt,
        updatedAt,
    };
}

function validateResult(raw: unknown): HNWorkbenchResult | null {
    if (!isRecord(raw)) return null;
    const id = readRequiredString(raw, "id");
    const generationId = readRequiredString(raw, "generationId");
    const resultKind = readRequiredString(raw, "resultKind");
    const status = readRequiredString(raw, "status");
    const createdAt = readRequiredString(raw, "createdAt");
    const taskBindingId = readOptionalString(raw, "taskBindingId");
    const archiveJobId = readOptionalString(raw, "archiveJobId");
    const archivedRelativePath = readOptionalString(raw, "archivedRelativePath");
    const sha256 = readOptionalString(raw, "sha256");
    const mimeType = readOptionalString(raw, "mimeType");
    if (
        id === null ||
        generationId === null ||
        resultKind === null ||
        status === null ||
        createdAt === null ||
        !isNonNegSafeInt(raw.byteLength) ||
        !taskBindingId.ok ||
        !archiveJobId.ok ||
        !archivedRelativePath.ok ||
        !sha256.ok ||
        !mimeType.ok
    ) {
        return null;
    }
    return {
        id,
        generationId,
        ...(taskBindingId.value !== undefined ? { taskBindingId: taskBindingId.value } : {}),
        resultKind,
        status,
        ...(archiveJobId.value !== undefined ? { archiveJobId: archiveJobId.value } : {}),
        ...(archivedRelativePath.value !== undefined ? { archivedRelativePath: archivedRelativePath.value } : {}),
        ...(sha256.value !== undefined ? { sha256: sha256.value } : {}),
        byteLength: raw.byteLength,
        ...(mimeType.value !== undefined ? { mimeType: mimeType.value } : {}),
        createdAt,
    };
}

function validateCandidate(raw: unknown): HNWorkbenchCandidate | null {
    if (!isRecord(raw)) return null;
    const id = readRequiredString(raw, "id");
    const shotId = readRequiredString(raw, "shotId");
    const generationId = readRequiredString(raw, "generationId");
    const resultId = readRequiredString(raw, "resultId");
    const availabilityStatus = readRequiredString(raw, "availabilityStatus");
    const createdAt = readRequiredString(raw, "createdAt");
    const label = readOptionalString(raw, "label");
    if (
        id === null ||
        shotId === null ||
        generationId === null ||
        resultId === null ||
        availabilityStatus === null ||
        createdAt === null ||
        typeof raw.selected !== "boolean" ||
        !label.ok
    ) {
        return null;
    }
    return {
        id,
        shotId,
        generationId,
        resultId,
        ...(label.value !== undefined ? { label: label.value } : {}),
        availabilityStatus,
        selected: raw.selected,
        createdAt,
    };
}

function validateSequenceItem(raw: unknown): HNWorkbenchSequenceItem | null {
    if (!isRecord(raw)) return null;
    const id = readRequiredString(raw, "id");
    const sequenceId = readRequiredString(raw, "sequenceId");
    const shotId = readRequiredString(raw, "shotId");
    const candidateId = readRequiredString(raw, "candidateId");
    const resultId = readRequiredString(raw, "resultId");
    const createdAt = readRequiredString(raw, "createdAt");
    const updatedAt = readRequiredString(raw, "updatedAt");
    if (
        id === null ||
        sequenceId === null ||
        shotId === null ||
        candidateId === null ||
        resultId === null ||
        createdAt === null ||
        updatedAt === null ||
        !isNonNegSafeInt(raw.orderIndex)
    ) {
        return null;
    }
    return {
        id,
        sequenceId,
        orderIndex: raw.orderIndex,
        shotId,
        candidateId,
        resultId,
        createdAt,
        updatedAt,
    };
}

function validateArray<T>(raw: unknown, itemValidator: (item: unknown) => T | null): T[] | null {
    if (!Array.isArray(raw)) return null;
    const out: T[] = [];
    for (const item of raw) {
        const validated = itemValidator(item);
        if (validated === null) return null;
        out.push(validated);
    }
    return out;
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

export async function fetchHNWorkbenchSnapshot(
    input: { projectId: string },
    { request = fetch }: Dependencies = {}
): Promise<HNWorkbenchSnapshot> {
    if (!isHNProjectId(input.projectId)) {
        throw new Error("HN 项目标识无效");
    }
    const discovery = await request("/api/hn/local-endpoint", { credentials: "omit", cache: "no-store" });
    const endpoint = await parseJSONObject(discovery, "无法获取本机 HN 后端地址");
    const epData = isRecord(endpoint.data) ? endpoint.data : null;
    if (!discovery.ok || endpoint.code !== 0 || !epData || typeof epData.url !== "string") {
        throw new Error("无法获取本机 HN 后端地址");
    }
    const base = localBackendURL(epData.url);
    const response = await request(`${base}/api/hn/projects/${encodeURIComponent(input.projectId)}/workbench`, {
        method: "GET",
        credentials: "omit",
        cache: "no-store",
        headers: { "X-HN-Local-Request": "1" },
    });
    const parsed = await parseJSONObject(response, `HN 工作台快照响应格式无效 (${response.status})`);
    if (!response.ok || parsed.code !== 0 || !isRecord(parsed.data)) {
        const msg = typeof parsed.msg === "string" && parsed.msg.trim() ? parsed.msg : `HN 工作台快照读取失败 (${response.status})`;
        throw new Error(msg);
    }
    const d = parsed.data;
    const shots = validateArray(d.shots, validateShot);
    const generations = validateArray(d.generations, validateGeneration);
    const taskBindings = validateArray(d.taskBindings, validateTaskBinding);
    const results = validateArray(d.results, validateResult);
    const candidates = validateArray(d.candidates, validateCandidate);
    const mainSequence = validateArray(d.mainSequence, validateSequenceItem);
    if (
        d.projectId !== input.projectId ||
        typeof d.exists !== "boolean" ||
        !shots ||
        !generations ||
        !taskBindings ||
        !results ||
        !candidates ||
        !mainSequence
    ) {
        throw new Error("HN 工作台快照结构无效");
    }
    return {
        projectId: d.projectId,
        exists: d.exists,
        shots,
        generations,
        taskBindings,
        results,
        candidates,
        mainSequence,
    };
}
