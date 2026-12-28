# HN_AI_IC 日常启动与 DaVinci Resolve Studio 联动指南

## 1. 一键启动本地前后端（零全局环境侵入）

在仓库根目录 `app/infinite-canvas` 下执行：

```powershell
powershell.exe -NoProfile -ExecutionPolicy Bypass -File tools\dev\start_local.ps1
```

- 自动探测本机 `go.exe`、`bun.exe` 与 `ffmpeg.exe`（支持 `PATH`、`temp\toolchain\ffmpeg\bin`、`C:\ffmpeg6.0\bin`、`C:\ffmpeg\bin`，也可显式传 `-FFmpegPath`）。
- 浏览器访问：`http://127.0.0.1:3000/canvas`，点击顶栏 **「短片工作台」** → **「精剪与达芬奇导出」**。

## 2. 从工作台导出至 DaVinci Resolve Studio 21.2

1. 在工作台配置逐镜入出点、字幕、转场（`dissolve` / `fade` 等）、24/30fps 与 BGM/旁白混音，点击 **「一键生成精剪与达芬奇交接包」**。
2. 交接包自动产出：
   - `timeline.fcpxml`（FCPXML 1.9 开放时间轴，含精确帧对齐裁剪、转场手柄与独立 BGM/旁白音轨）
   - `subtitles.srt`（UTF-8 标准字幕轨）
   - `rough-cut-preview.mp4`（FFmpeg 6.0 精剪/粗剪成片）
   - `media/`（SHA-256 校验后的原片）与 `audio/`（配乐/旁白素材）
3. 在 **DaVinci Resolve Studio** 中选择 **文件 → 导入 → 时间线** 并选中 `timeline.fcpxml`（或通过已接入的 `davinci-resolve` MCP 自动导入建轨）。

## 3. 柯达 2383 胶片感 + 2.39:1 宽银幕电影预设

本目录附带经 DaVinci Resolve Studio 21.2 GPU 实测验证的 DCTL 着色器 [hn_kodak2383_prep.dctl](./hn_kodak2383_prep.dctl)：

1. 将 `hn_kodak2383_prep.dctl` 放入 DaVinci Resolve LUT 目录（如 `C:\ProgramData\Blackmagic Design\DaVinci Resolve\Support\LUT\MCP\`）并在项目设置中点击刷新 LUT。
2. 在调色页使用 **双层节点栈（`nodeStackLayers = 2`）** 或串联两枚节点：
   - **节点 1**：加载 `hn_kodak2383_prep.dctl`（线性空间高光滚落 + 2.39:1 光学暗角 + 精确 Cineon Log 编码）；
   - **节点 2**：加载达芬奇官方自带 **`Film Looks\Rec709 Kodak 2383 D65.cube`**。
3. 可选开启时间线输出遮幅 **2.39:1 CinemaScope**（1920×1080 下为 `Top: 138, Bottom: 942, Left: 0, Right: 1920`）与片段 **Dynamic Zoom（Ease In and Out）** 缓慢推进运镜。
