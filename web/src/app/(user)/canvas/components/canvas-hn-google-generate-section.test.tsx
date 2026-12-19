import { test } from "node:test";
import assert from "node:assert/strict";
import { renderToStaticMarkup } from "react-dom/server";
import { HNGoogleGeneratePanel } from "./canvas-hn-google-generate-section";
import { HN_GOOGLE_PROVIDER_IDENTITY } from "@/services/hn/local-provider";

const configuredProvider = {
    providerIdentity: HN_GOOGLE_PROVIDER_IDENTITY,
    configured: true,
    authMode: "adc",
    defaultModel: "gemini-omni-1.2-flash",
    deliveryMode: "inline",
    projectBound: true,
    bucketBound: false,
};

test("HNGoogleGeneratePanel renders unconfigured, ready-to-submit, submitting, error, terminal-failed, and archived states safely", () => {
    const unconfiguredHtml = renderToStaticMarkup(
        <HNGoogleGeneratePanel
            provider={null}
            execution={null}
            pollOutcome={null}
            activeAction={null}
            error={null}
            onSubmit={() => {}}
            onPoll={() => {}}
        />
    );
    assert.ok(unconfiguredHtml.includes("尚未配置"));
    assert.equal(/apiKey|Authorization|ya29\.|sk-/.test(unconfiguredHtml), false);

    const readyHtml = renderToStaticMarkup(
        <HNGoogleGeneratePanel
            provider={configuredProvider}
            execution={{
                projectId: "canvas-p1",
                generationId: "gen-1",
                status: "PREPARED",
                submissionState: "PREPARED",
                frozen: true,
            }}
            pollOutcome={null}
            activeAction={null}
            error={null}
            onSubmit={() => {}}
            onPoll={() => {}}
        />
    );
    assert.ok(readyHtml.includes("gemini-omni-1.2-flash"));
    assert.ok(readyHtml.includes("单次提交生成"));

    // Submitting state shows loading spinner class and disables buttons.
    const submittingHtml = renderToStaticMarkup(
        <HNGoogleGeneratePanel
            provider={configuredProvider}
            execution={{
                projectId: "canvas-p1",
                generationId: "gen-1",
                status: "PREPARED",
                submissionState: "PREPARED",
                frozen: true,
            }}
            pollOutcome={null}
            activeAction="submit"
            error={null}
            onSubmit={() => {}}
            onPoll={() => {}}
        />
    );
    assert.ok(submittingHtml.includes("ant-btn-loading"));

    // Error & terminal failure renders alert and keeps poll disabled.
    const failedHtml = renderToStaticMarkup(
        <HNGoogleGeneratePanel
            provider={configuredProvider}
            execution={{
                projectId: "canvas-p1",
                generationId: "gen-1",
                status: "SUBMITTED",
                submissionState: "SUBMITTED",
                frozen: true,
                taskBindingId: "bind-1",
                providerTaskId: "interaction_123",
                errorClass: "GOOGLE_INTERACTION_FAILED",
            }}
            pollOutcome={null}
            activeAction={null}
            error="提交结果未确认（SUBMISSION_UNKNOWN）"
            onSubmit={() => {}}
            onPoll={() => {}}
        />
    );
    assert.ok(failedHtml.includes('role="alert"'));
    assert.ok(failedHtml.includes("SUBMISSION_UNKNOWN"));
    assert.ok(failedHtml.includes("GOOGLE_INTERACTION_FAILED"));
    // Both submit and poll buttons must be disabled in terminal failure state.
    const disabledButtons = failedHtml.match(/disabled=""/g) ?? [];
    assert.equal(disabledButtons.length, 2);

    const archivedHtml = renderToStaticMarkup(
        <HNGoogleGeneratePanel
            provider={configuredProvider}
            execution={{
                projectId: "canvas-p1",
                generationId: "gen-1",
                status: "SUBMITTED",
                submissionState: "SUBMITTED",
                frozen: true,
                taskBindingId: "bind-1",
                providerTaskId: "interaction_123",
                archive: {
                    resultId: "res-1",
                    generationId: "gen-1",
                    archiveJobId: "job-1",
                    resultStatus: "ARCHIVED",
                    archiveStatus: "ARCHIVED",
                    archivedRelativePath: "generated/gen-1/res-1/media.mp4",
                    sha256: "b".repeat(64),
                    byteLength: 4096,
                    mimeType: "video/mp4",
                },
            }}
            pollOutcome={null}
            activeAction={null}
            error={null}
            onSubmit={() => {}}
            onPoll={() => {}}
        />
    );
    assert.ok(archivedHtml.includes("已自动原子归档"));
    assert.ok(archivedHtml.includes("res-1"));
    assert.ok(archivedHtml.includes("b".repeat(12)));
});
