# HN_AI_IC 项目全景规划与动态进度表

> **用途**：本文件是跨对话交接的唯一动态真源（由根目录 `GEMINI.md` 自动引导读取）。每次完成一个阶段并准备开启新对话前更新本文件。

**最后更新**：2026-12-29  
**主仓库**：`e:\GPT_Work\HN_AI_Infinite_Canvas\app\infinite-canvas`  
**当前分支**：`our-main`  
**本地最新代码 Commit**：`98aac15`（随后提交本进度文档）  
**远端 `origin/our-main`**：停留在 `02091f0`（本地领先待用户确认后统一 `git push`）

---

## 一、项目总目标与架构定位

**HN_AI_IC（无限画布 / Infinite Canvas）** 是面向本地创作者的 **AI 短片制作工作台**，采用「Go 后端 + Next.js 前端 + 本地 SQLite/项目工作区」架构，打通完整短片生产闭环：

```
剧本/梗概
  ─▶ AI 剧本自动拆镜（AI Studio API / Gemini 网页 JSON 0 费用导入）
  ─▶ 镜头管理 & 角色参考库 & 提示词冻结（本地零扣费准备）
  ─▶ 多版本成片挑选 & 主序列编排（R22–R36 强一致恢复协议）
  ─▶ 精剪工作台（裁切 / 转场 / 字幕 / 音乐配音轨 / FFmpeg 6.0 渲染）
  ─▶ 剪映草稿 & 达芬奇 FCPXML 1.9 + SRT 交付（支持 DaVinci Resolve MCP 调色出片）
```

---

## 二、已完成阶段里程碑（`our-main`）

| 阶段 | Commit | 核心交付内容 | 质检与实测状态 |
| :--- | :---: | :--- | :--- |
| **Phase 0–2** | `<= 0ea9663` | 无限画布基础底座、`hn/foundation` 工作区、本地参考图/准备/候选/归档/主序列/剪映草稿与 R22–R36 恢复协议 | `check_all.ps1` 6/6 PASS |
| **Phase 3 (A+C)** | `b742000` | 项目音频素材库（`hn_audio_assets.go`）、FCPXML 1.9 + SRT 生成器（`hn_fcpxml.go`）、FFmpeg 6.0 精剪引擎（`hn_ffmpeg_assembly.go`）、前端精剪与达芬奇交付工作台 | 6/6 PASS + Reviewer PASS + 达芬奇 Studio 21.2 MCP 实测导入 FCPXML、Kodak 2383 调色、2.39:1 遮幅渲染出片 |
| **Ops & Resolve** | `02091f0` | `tools/dev/start_local.ps1` 自动探测 FFmpeg 6.0；归档 GPU 验证通过的 `tools/resolve/hn_kodak2383_prep.dctl` 与使用文档 | 已推送至 `origin/our-main` |
| **Phase 4** | `83235f0` | 剧本拆镜工作台底座（`/storyboard/{status,breakdown,import,apply}`）、一键批量建镜 + 本地冻结准备 + 精剪字幕自动联动回填 | 6/6 PASS + Reviewer PASS |
| **Phase 4.1** | `b215e34` | **双通道剧本拆镜**：Google AI Studio REST API（`hn_aistudio_storyboard.go`，原生 `responseSchema`、`x-goog-api-key` 请求头、禁重定向） + **Gemini 网页版 JSON 0 费用导入** | 6/6 PASS + Reviewer PASS |
| **Phase 4.2** | `98aac15` | 升级 AI Studio 活跃 3.x 模型（`gemini-3.5-flash-lite`、`gemini-3.6-flash`、`gemini-3.8-flash`、`gemini-3-flash-preview`、`gemini-3.1-pro-preview`）；细化 400/404/429/503 错误分类与脱敏日志；新增 **Windows DPAPI 本机加密保存**（`tools/dev/set_aistudio_key.ps1` + `start_local.ps1` 自动解密加载，严格隔离于 Git 仓库与前端外） | 6/6 PASS + Reviewer PASS + 实机用 DPAPI + 日本节点 + `gemini-3.6-flash` 拆出《别信镜子》3 镜成功 |

---

## 三、常用本地操作速查

- **一次性保存/管理 AI Studio API Key（Windows DPAPI 加密，存 `local-data\secrets\aistudio_key.dpapi`）**：
  - 保存：`powershell.exe -NoProfile -ExecutionPolicy Bypass -File tools\dev\set_aistudio_key.ps1`
  - 状态：`powershell.exe -NoProfile -ExecutionPolicy Bypass -File tools\dev\set_aistudio_key.ps1 -Status`
  - 清除：`powershell.exe -NoProfile -ExecutionPolicy Bypass -File tools\dev\set_aistudio_key.ps1 -Clear`
- **日常一键启动本地工作台（自动加载 DPAPI Key + 7890 代理 + FFmpeg）**：
  - `powershell.exe -NoProfile -ExecutionPolicy Bypass -File tools\dev\start_local.ps1`
  - 若改动了前端 `.tsx/.ts`，加 `-BuildFrontend` 重新打包。
- **全量 6 步质检门禁**：
  - `powershell.exe -NoProfile -ExecutionPolicy Bypass -File tools\verify\check_all.ps1`

---

## 四、已验证踩坑备忘（新对话勿重踩）

1. **Gemini CLI 个人账号策略变更（2026-12 实测）**：`@google/gemini-cli` 对个人 Pro OAuth 已返回停用提示（要求迁移 Antigravity），因此个人用户拆镜主路线为 **AI Studio API + Gemini 网页 JSON 导入**。
2. **Google AI Studio 模型与参数变化（2026-12 实测）**：
   - `gemini-2.5-flash` 已对新账号返回 `404 NOT_FOUND`；
   - 3.x Flash 模型已弃用 `temperature` 字段，且需跳过 `thought: true` 思考段；
   - `gemini-3.6-flash` 实测拆镜质量高、速度快且一次通过校验；`gemini-3.5-flash-lite` 有时输出极长（~4.7 KB）触发单字段长度/换行校验失败（见下方 P0 优化）；
   - 代理节点若选香港/澳门会被 Google AI Studio 返回 HTTP 400 地区拒绝，需使用日本/美国/新加坡节点。
3. **达芬奇 Resolve Studio 21.2 MCP 经验**：
   - `SetOutputBlanking` 使用像素坐标（1080p 2.39:1 为 `Left:0, Right:1920, Top:138, Bottom:942`），不是边距厚度；
   - 2 层节点栈（`nodeStackLayers = 2`）：Layer 1 挂 `hn_kodak2383_prep.dctl`（Cineon 18% 灰 = `445.0f/1023.0f`），Layer 2 挂 Kodak 2383 D65 LUT。
4. **后端兼容约束**：剪映草稿接口省略 `fps` 时后端默认值保持 `30`（`TestCreateHNJianyingDraftMultiShotAndManifestIsolation` 依赖此行为），前端显式传 `24`/`30`。

---

## 五、下一阶段待办路线图（Next Up）

按推荐优先级排序，新对话启动后请让用户拍板选择执行哪一项：

1. **P0 — 拆镜小优化 & 推送 GitHub 备份（轻量收尾）**
   - 将 AI Studio 默认模型切换为实测最稳的 `gemini-3.6-flash`；
   - 放宽/自动清洗 `ParseAndValidateHNStoryboardJSON` 对 LLM 返回文本的换行、制表符与超长字段截断（让 `gemini-3.5-flash-lite` 也 100% 稳定解析）；
   - 征得用户确认后，将 `our-main` 领先的本地提交统一推送至 `origin/our-main`。
2. **P1 — 字幕转配音（TTS 配音流水线）**
   - 将剧本拆镜与精剪工作台里的分镜字幕一键合成为配音音频，自动存入项目音频素材库（`hn_audio_assets.go`）并绑定至精剪配音轨与 FCPXML 音频轨道；
   - 需先与用户确认 TTS 引擎选型（如免费 Edge TTS / 本地语音模型 / 付费云端 TTS API）。
3. **P2 — 分镜一键生片（视频生成 Provider 实装联动）**
   - 在「镜头与成片挑选」将已冻结的分镜参数安全对接到用户授权的视频生成通道（如 Google Veo 后端 ADC 或 MiniMax 官方适配器），严格保持逐镜人工确认闸门，防止误扣费。
4. **P3 — 达芬奇 MCP 一键自动化工作流**
   - 将「导入 FCPXML 1.9 → 导入 SRT 字幕轨 → 挂载 Kodak 2383 2 层节点栈 → 2.39:1 遮幅 → 渲染队列」封装为可复用的达芬奇 MCP 一键预设流程。
