import { test } from "node:test";
import assert from "node:assert/strict";
import { renderToStaticMarkup } from "react-dom/server";
import { HNStoryboardBreakdownPanel } from "./canvas-hn-storyboard-panel";

test("HNStoryboardBreakdownPanel renders controls safely in SSR with zero implicit requests", () => {
    let fetchCalls = 0;
    const trackingFetch: typeof fetch = async () => {
        fetchCalls++;
        throw new Error("should not fetch during SSR");
    };

    const html = renderToStaticMarkup(
        <HNStoryboardBreakdownPanel hnProjectId="proj-sb-1" panelActive={true} request={trackingFetch} />
    );
    assert.ok(html.includes('data-hn-storyboard-panel="1"'));
    assert.ok(html.includes("剧本自动拆镜"));
    assert.ok(html.includes("调用 Gemini CLI 自动拆镜"));
    assert.ok(html.includes("从 Gemini 网页导入 JSON"));
    assert.ok(html.includes("复制网页拆镜模板"));
    assert.ok(html.includes("一键批量建镜并本地准备"));
    assert.equal(fetchCalls, 0);
});
