<p align="center">
  <img src="icon_preview.png" width="108" alt="WxVideoTool Icon" />
</p>

<h1 align="center">WxVideoTool — 微信视频号保存工具</h1>

<p align="center">
  <b>纯 Go 标准库 · 单文件便携版 · 原生 Win32 高分屏界面 · 抗微信升级的旁路嗅探架构</b>
</p>

<p align="center">
  <img src="https://img.shields.io/badge/Go-1.24%2B-00ADD8?style=flat-square&logo=go" alt="Go" />
  <img src="https://img.shields.io/badge/Platform-Windows%2010%2F11%20x64-0078D6?style=flat-square&logo=windows" alt="Windows" />
  <img src="https://img.shields.io/badge/Dependencies-Zero-2EA043?style=flat-square" alt="Zero Dependencies" />
  <img src="https://img.shields.io/badge/Size-~7.9%20MB-informational?style=flat-square" alt="Size" />
  <img src="https://img.shields.io/badge/License-MIT-yellow?style=flat-square" alt="License" />
</p>

---

## 项目简介

**WxVideoTool** 是一个专为 Windows 打造的轻量级微信视频号原始视频保存工具。

它追求的是**极简便携**与**更低的微信版本耦合度**：
- **真正单文件**：整个程序（内置 HTTPS 代理、标准 API Hook、ISAAC-64 解密、下载器、原生 Win32 GUI、高分屏 Manifest 与多尺寸图标）全部编译进 **1 个约 7.9 MB 的 `WxVideoTool.exe`**，拷贝到任何 Windows 10/11 电脑双击即用，无需 Python、无需 `mitmproxy`、无需 VC 运行库。
- **零第三方依赖**：`go.mod` 没有任何外部 `require`，完全基于 Go 标准库和 Windows 原生 API（`user32` / `gdi32` / `comctl32` / `crypt32` / `wininet`）构建。
- **抗微信升级**：不扫描 `flue.dll` 内存偏移，不用脆弱正则去改写 `index.publish` 等混淆 JS 源码，仅在 `channels.weixin.qq.com` 网页容器里注入一段极简的标准 **Web / `WeixinJSBridge` 只读观测脚本**。

---

## 核心特性

- **内置轻量 MITM 代理**
  - **严格域名白名单**：仅解密 `channels.weixin.qq.com`，视频 CDN（`finder.video.qq.com`）与其它所有软件保持原生 TCP 透传，不拖慢播放、不影响日常上网。
  - **自动串联上游代理**：自动检测系统原有代理（如 Clash `127.0.0.1:7890`）并建立 `CONNECT` 隧道，停止或关闭窗口时**自动恢复原始系统代理**。
  - **自动生成独立根证书**：持久化在 `%USERPROFILE%\.wxvideotool\wxvideotool-ca-cert.cer`，内置 `crypt32.dll` 校验，可精准识别“未安装”或“误装到中级证书颁发机构 (CA)”，并调起系统 `certutil` 由用户亲自确认安装到 `Root`。
- **微信 4.x LiteApp 兼容切换**
  - 自动检测 `%APPDATA%\Tencent\xwechat` 下的 `engineConfig.json`。
  - 支持一键备份（`.wxtool.bak`）并切换 **「切Web模式」**（`handleFinder -> false`），抓完随时可点 **「恢复LiteApp」** 原样还原。
- **分享链接自动精准匹配**
  - 填写或粘贴 `https://weixin.qq.com/sph/...` 后防抖自动解析并锁定作者与完整文案，无需手动点按钮。
  - 自动过滤推荐流与同作者续集视频，匹配项以 `★ ` 置顶并按文件大小降序排列。
  - **同作者 + 同标题 + 同分辨率 + 同大小**的重复项自动合并并保留最新 `url` 与 `key`，**不同大小/分辨率的版本全部保留展示**。
  - 若提供合法授权的 `generalToken`，预览接口返回直链时将直接自动填入下载框。
- **原生下载与 ISAAC-64 解密**
  - 保留微信 CDN 原始查询参数顺序与编码（避免签名参数重排导致 HTTP 400），直连流式下载并显示实时进度条。
  - 内置纯 Go 实现的 **ISAAC-64** 流式异或解密（前 128 KB）与 MP4 Box 头校验（`ftyp` / `styp` / `moov` / `mdat`）。
  - 同时支持**离线解密本地加密视频文件**。
- **原生 Win32 高分屏界面**
  - 嵌入 `Per-Monitor V2` DPI Awareness + `Common Controls v6` Manifest。
  - 所有字号、控件尺寸、边距、ListView 列宽均随显示器 DPI 实时计算，支持自由缩放与跨多屏（`WM_DPICHANGED`）无模糊重排。
  - 内置多尺寸 PNG-in-ICO 应用图标（16 / 24 / 32 / 48 / 64 / 256）。

---

## 工作原理

```mermaid
flowchart LR
    WX["PC 微信 (Web 模式)"] -->|HTTPS| P["内置 Go 代理 (127.0.0.1:8899)"]
    P -->|仅 channels.weixin.qq.com| H["注入极简只读 Hook"]
    H -->|"WeixinJSBridge / fetch / XHR 回调"| CAP["POST /__wx_local_cap__ (本地拦截)"]
    CAP --> J["嵌套 JSON 解析 + 匹配筛选"]
    P -->|"其他域名 / finder.video.qq.com"| PASS["原生 TCP 透传 (可选串联上游代理)"]
    J --> DL["直连 CDN 下载 (保留参数顺序)"]
    DL --> DEC["ISAAC-64 解密前 128KB + MP4 头校验"]
    DEC --> MP4["本地原始 MP4 文件"]
```

### 为什么不直接做“无登录分享链接下载”？

实测微信官方公开预览接口 `POST https://channels.weixin.qq.com/finder-preview/api/feed/get_feed_info`：
- **未登录且无有效 `generalToken` 时**，服务端仅返回作者、文案、互动数据、封面图和动态 `dynamicExportId`，**不会下发 `videoUrl` 和 `decodeKey`**；
- **在微信 4.x LiteApp 模式下**（`handleFinder: true`），视频详情走原生 MMTLS 通道与 `flue.dll`，普通 HTTPS 代理看不到 `decodeKey`；
- 因此切换到 Web 兼容模式（`handleFinder: false`）后，通过标准 `WeixinJSBridge` 只读 Hook 捕获元数据，是目前在**零 DLL、零特征码、抗微信升级、保留原画质**之间最稳妥的折中方案。

---

## 快速使用

1. 从 Releases 下载并运行 **`WxVideoTool.exe`**（或自行编译）。
2. **首次使用安装一次根证书**：
   - 点击 **「检查/安装证书」** → 弹窗点 **「是」** → 在 Windows「安全警告」对话框中点 **「是」**，将证书安装到 **「受信任的根证书颁发机构」**。
3. **微信 4.x 首次切换 Web 模式**：
   - 点击 **「切Web模式」**（自动备份原配置为 `.wxtool.bak`）；
   - **完全退出微信（包含托盘图标）并重新打开**。
4. **开始捕获并保存**：
   - 在「分享链接」框填入或粘贴目标链接（自动解析并默认勾选「仅看分享链接匹配」）；
   - 点击 **「开启自动嗅探」**；
   - 在电脑微信中打开该视频播放；
   - 列表中出现 `★ ` 匹配项后，**单击**自动填入参数（**双击**直接下载并自动解密保存为 MP4）；
   - 用完后点 **「停止嗅探」** 或直接关闭窗口，工具会自动恢复原系统代理。

---

## 常见问题

<details>
<summary><b>1. 提示「暂无法观看此视频，可尝试切换网络或检查是否配置了代理」怎么办？</b></summary>

最常见的原因是根证书未装入 **「受信任的根证书颁发机构 (Root)」**（Windows 双击默认“自动选择”常会误装到 `CA` 中级证书颁发机构）。点击界面上的 **「检查/安装证书」** 即可自动检测并引导重新安装到 `Root`。
</details>

<details>
<summary><b>2. 视频能正常播放，但列表抓不到任何内容？</b></summary>

请确认：
- 若你使用的是 PC 微信 4.x（`xwechat`），请先点 **「切Web模式」** 并**完全退出重启微信**；
- 关掉正在播放的视频窗口后重新点开（确保重新加载被注入观测脚本的 `/web/pages/feed`）。
</details>

<details>
<summary><b>3. 「恢复LiteApp」有什么作用？不恢复有什么影响？</b></summary>

点击后会从 `.wxtool.bak` 将 `engineConfig.json` 中的 `handleFinder` 还原为 `true`（重启微信生效）。不恢复日常基本无负面影响（视频号照常播放、点赞、收藏、转发，直播开关未改动）；只是容器从 LiteApp 退回微信自带 Web 页，微信以后更新客户端/资源包时也可能会自动覆盖回 `true`。
</details>

<details>
<summary><b>4. 本机原本开了 Clash 等系统代理会冲突吗？</b></summary>

不会。工具启动嗅探时会自动识别并串联原有 HTTP 代理（`CONNECT` 隧道），停止或退出时自动还原系统代理设置。
</details>

---

## 目录结构

```text
wx_video_go/
├── main.go                 # Win32 界面入口、交互逻辑、高分屏 WM_SIZE / WM_DPICHANGED
├── win_gui.go              # Win32 API 封装与 DPI 缩放辅助函数
├── win_sys.go              # 系统代理备份恢复、crypt32 证书校验、engineConfig.json 切换
├── proxy.go                # 内置轻量 MITM HTTPS 代理与 TCP 透传
├── hook.go                 # 标准 WeixinJSBridge / fetch / XHR 只读观测脚本注入
├── json_extract.go         # 递归 JSON（含嵌套字符串）解析与画质参数保序
├── share.go                # 分享短链元数据解析与 CDN 直连下载
├── isaac64.go              # 原生 ISAAC-64 解密与 MP4 Box 头校验
├── main_test.go            # 核心算法与解析单元测试
├── app.manifest            # Per-Monitor V2 High-DPI & Common Controls v6 Manifest
├── app.ico                 # 多尺寸应用图标 (16/24/32/48/64/256)
├── icon_preview.png        # 图标预览图
├── rsrc_windows_amd64.syso # Go 链接器兼容的资源文件（图标 + Manifest）
├── build.bat               # 一键编译脚本
└── go.mod                  # 零第三方依赖模块定义
```

---

## 从源码编译

需要 **Go 1.24+**（无需 CGO，无需下载任何第三方包）：

```powershell
# 运行单元测试
go test -v ./...

# 编译单文件 Windows 可执行程序
$env:GOOS="windows"
$env:GOARCH="amd64"
$env:CGO_ENABLED="0"
go build -trimpath -ldflags="-s -w -H=windowsgui" -o WxVideoTool.exe .
```

或直接运行仓库内的 [build.bat](build.bat)（若使用其他目录的 Go，只需修改脚本中的 `GOROOT` 路径）。

---

## 免责声明

- 本项目仅供个人学习、技术研究与合规内容备份使用。
- 请尊重原作者版权与平台服务协议，勿将本工具用于未授权分发、侵权搬运或任何商业用途。
- 本地根证书仅用于在本机调试回环代理中观测 `channels.weixin.qq.com` 响应，请勿向他人泄露 `~/.wxvideotool/wxvideotool-ca-key.pem` 私钥文件。

## License

[MIT License](LICENSE)
