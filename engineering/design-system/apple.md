# MyDouyin Apple 全家桶 · 原生 SwiftUI Design System 与交互规范

> **目标设备**：**macOS 15+（Sequoia，仅 Apple Silicon `arm64`）**、**iPadOS 18+（含 Stage Manager / Split View / 妙控键盘）**、**iOS 18+（含 ProMotion / 灵动岛）**。\
> **视觉标杆**：Apple TV / Apple Music / Apple Books 官方原生质感。\
> **技术红线**：纯原生 Swift 6 + SwiftUI + AVFoundation / AVKit + CoreText，**严格 0 WebView（不链接 `WebKit`/`WKWebView`）**，极致低内存（Go Core 软上限 iOS/iPadOS `96 MiB`、macOS `192 MiB`）、低能耗（静态阅读 ProMotion LTPO 自然降帧，空闲 0% CPU/GPU）与免费 Apple ID（7 天 / SideStore / AltStore）零阻塞签名。

---

## 一、设计哲学、核心主张与 Apple HIG 准则对齐

### 1. 一句话设计主张（Design Thesis）与标志性体验（Signature）
- **设计主张**：一个安静、原生、零打扰的 Apple 媒体与阅读库——导航与控件退居平台原生毛玻璃/Liquid Glass 功能层，把 90% 的视觉舞台交给视频、书籍与有声内容本身。
- **标志性体验（Media-Adaptive Surface Continuity）**：
  - **浏览态**：遵循 Apple 官方浅色/暗色动态语义层级，通透、克制、与 macOS / iPadOS / iOS 系统融为一体。
  - **观影态（B 站 / YouTube / 红果）**：切入永久暗黑影院场（`#000000` OLED 纯黑画布），杜绝边框溢光。
  - **阅读态（番茄小说）**：切换至 Apple Books 级纸张/护眼/纯黑 OLED 排印舞台，翻页外零常驻渲染循环，让 ProMotion LTPO 自由降帧省电。
  - **听书态（喜马拉雅 / 番茄双引擎听书）**：退化为跨模式共享的轻量胶囊迷你条、macOS `MenuBarExtra` 菜单栏播控与 iOS 零 App Groups 灵动岛，播视频时自动优雅暂停。

### 2. 严格遵循的 Apple HIG 关键红线（引用核验）
| 维度 | Apple HIG 准则依据 | 本项目落地约束 |
| --- | --- | --- |
| **深浅外观** | `dark-mode.md › Best practices`：*"Avoid offering an app-specific appearance setting... In rare cases, consider using only a dark appearance in the interface [for immersive media viewing]."* | **不提供 App 级强制浅/深色开关**，浏览界面始终跟随系统浅色/深色/自动切换；全屏视频播放器固定使用深色影院外观；番茄阅读器按 Apple Books 惯例提供独立「纸张主题」。 |
| **材质边界** | `materials.md › Liquid Glass`：*"Don't use Liquid Glass in the content layer... Only use clear Liquid Glass for components that appear over visually rich backgrounds."* | Liquid Glass / 系统毛玻璃**仅用于浮动功能层**（Tab Bar、Sidebar、播放 HUD、迷你音频条、浮层工具栏），内容卡片与文本容器一律使用标准语义背景色与实体填充，绝不在内容层堆砌实时模糊。 |
| **色彩语义** | `color.md › System colors` & `Inclusive color`：*"Avoid hard-coding system color values... Avoid relying solely on color."* | 所有 UI 底色、文本、分隔线均绑定 SwiftUI / AppKit / UIKit 动态语义色；状态与平台身份始终搭配 SF Symbols 或短文字，不靠单一颜色区分；全场景覆盖浅色、深色与「增强对比度」。 |
| **导航与 Tab 上限** | `tab-bars.md › Best practices` & `sidebars.md › Desktop (macOS)`：*"Avoid overflow tabs... Avoid putting critical information or actions at the bottom of a sidebar."* | iPhone 严格控制在 **5 个一级 Tab（绝不触发 `More` 溢出）**；iPadOS 采用 `.tabViewStyle(.sidebarAdaptable)`；macOS 采用 `NavigationSplitView` 两层侧边栏，**侧边栏底部不放关键操作**，设置通过菜单栏 `⌘,` 打开独立固定工具栏窗口（`settings.md › Desktop (macOS)`）。 |
| **尺寸类优先** | `layout.md › Size classes`：*"Determine layout based on size classes, not device type or orientation."* | 布局随 `horizontalSizeClass`、`verticalSizeClass` 与窗口实时宽度自适应（支持 iPad Stage Manager / Split View 与 macOS 任意缩放），同一套功能在任何窗口尺寸下均完整可达。 |
| **最小字号与触控区** | `typography.md › Ensuring legibility` & `accessibility.md › Mobility` | iOS/iPadOS 默认正文 `17pt`（最小 `11pt`）、默认触控热区 `44×44pt`（最小 `28×28pt`）；macOS 默认正文 `13pt`（最小 `10pt`）、默认控件 `28×28pt`（最小 `20×20pt`）；全面响应 Dynamic Type、降低透明度与减弱动态效果。 |

### 3. 零 WebView 与极致能耗/内存架构红线
1. **0 WebView 链接约束**：整个 `apple/` 工程（`MyDouyinKit` / `MyDouyinApp` / `MyDouyinLiveActivity`）**禁止 `import WebKit`**，所有登录均走 Go Core 纯 Go 扫码 / OAuth2 / 可选 Cookie 粘贴。
2. **冷启动 0 外网请求**：默认启动进入聚合「继续看 / 继续读听」首页，仅读本地 `hub.json` 与 WebDAV 同步缓存，首屏 `< 400ms` 可交互；点击具体平台或续播项才按需激活对应模式适配器。
3. **解码器严格隔离**：
   - 视频硬解直出：`AVPlayerLayer` + `AVURLAssetUsesNoPersistentCacheKey`（流式播放零写盘），切入番茄阅读或喜马拉雅纯音频时立即 `replaceCurrentItem(with: nil)` 彻底释放硬件解码管线。
   - 封面解码：`ImagePipeline` 按卡片实际显示点尺寸 × 屏幕倍率（`@2x`/`@3x`）通过 `CGImageSourceCreateThumbnailAtIndex` 精准下采样，上传 GPU 后释放 CPU 缓冲，**严禁预缓冲下一集视频流**。
   - 后台激进回收：退后台（且无喜马拉雅/听书播放、无活跃下载）满 10 秒，立即清空内存图像缓存并触发 Go Core `Trim`。
4. **ProMotion LTPO 零空转阅读**：番茄阅读器不使用 `CADisplayLink` / 常驻计时器驱动渲染（自动阅读模式除外），静止翻页后刷新率自然降至 10Hz/1Hz，待机功耗趋近于零。

---

## 二、三层设计令牌（Design Tokens）

### 1. 语义色彩系统（`AppleThemeColors`）

#### A. 浏览与系统层（动态跟随系统浅色 / 深色 / 增强对比度）
> 依据 `color.md › System colors`，代码中不写死 RGB，以下 Hex 仅作设计基准与 WCAG 对比度验算参考。

| 语义角色 | SwiftUI / 系统 API | Light 基准 | Dark 基准 | 对比度（对主底色） | 用途 |
| --- | --- | --- | --- | :---: | --- |
| `canvasPrimary` | iOS: `Color(.systemBackground)`<br>macOS: `Color(nsColor: .windowBackgroundColor)` | `#FFFFFF` | `#000000` (iOS) / `#1E1E1E` (macOS) | — | 主内容区画布底色 |
| `canvasGrouped` | iOS: `Color(.systemGroupedBackground)`<br>macOS: `Color(nsColor: .underPageBackgroundColor)` | `#F2F2F7` | `#000000` (iOS) / `#1A1A1A` (macOS) | — | 首页聚合分区、设置表单底色 |
| `surfaceCard` | iOS: `Color(.secondarySystemGroupedBackground)`<br>macOS: `Color(nsColor: .controlBackgroundColor)` | `#FFFFFF` | `#1C1C1E` (iOS) / `#28282A` (macOS) | — | 卡片容器、列表分组、状态摘要卡 |
| `surfaceControl` | `Color(.tertiarySystemFill)` / `.quaternary` | `#767680` @ 12% | `#767680` @ 24% | — | 胶囊筛选器、未选中按钮底色 |
| `inkPrimary` | `Color.primary` | `#000000` | `#FFFFFF` | **21.0:1 / 16.2:1** | 页面标题、作品标题、正文 |
| `inkSecondary` | `Color.secondary` | `#3C3C43` @ 60% | `#EBEBF5` @ 60% | **5.7:1 / 7.8:1** | 副标题、UP 主/作者、集数与时长 |
| `inkTertiary` | `Color(.tertiaryLabel)` | `#3C3C43` @ 30% | `#EBEBF5` @ 30% | 仅装饰/禁用态 | 占位提示、非关键辅助说明 |
| `hairline` | `Color(.separator)` | `#3C3C43` @ 29% | `#545458` @ 60% | — | 列表与面板内 `0.5pt`（`@2x`/`@3x` 1px）分隔线 |
| `accentPrimary` | `Color.accentColor`（跟随系统强调色，默认 Apple Blue `#007AFF` / Dark `#0A84FF`） | `#007AFF` | `#0A84FF` | **4.5:1+（大字/按钮反白）** | 主操作按钮、选中态、macOS 侧边栏跟随系统 Accent |

#### B. 影院沉浸层（全屏视频播放器、红果播放器，永久深色）
| 令牌名 | Hex | 对比度（对 `#000000`） | 用途 |
| --- | --- | :---: | --- |
| `theaterCanvas` | `#000000` | — | 视频底色、红果纯黑居中两侧（OLED 零发光） |
| `theaterSidePane` | `#111216`（macOS/iPad 分栏） | — | 红果横屏右侧选集/简介/弹幕面板底色 |
| `theaterInkPrimary` | `#F5F5F7` | **19.1:1** | 播放器标题、当前时间、HUD 主操作 |
| `theaterInkSecondary` | `#AEAEB2` | **9.5:1** | 集数副标题、缓冲速率、音轨标签 |
| `theaterScrimTopBottom` | `#000000` @ 72% → 0% | — | 播放 HUD 顶底渐变遮罩（零模糊开销） |
| `badgeHdrGold` | `#F5B742`（底 `18%`） | **11.5:1** | `Dolby Vision` / `杜比全景声` / `空间音频` 徽章 |
| `badgeTechBlue` | `#5AC8FA`（底 `18%`） | **10.9:1** | `4K` / `HDR` / `60fps` / `双语字幕` 徽章 |

#### C. 5 平台克制品牌点缀色（仅用于平台标识徽章、侧边栏固定功能图标或进度条点缀，绝不铺满背景）
| 平台 | Light Hex | Dark Hex | 对应 SF Symbol |
| --- | --- | --- | --- |
| **哔哩哔哩** | `#E84C7A` | `#FB7299` | `play.tv.fill` |
| **YouTube** | `#D70015` | `#FF453A` | `play.rectangle.fill` |
| **红果短剧** | `#E04322` | `#FF6947` | `rectangle.portrait.on.rectangle.portrait.fill` |
| **番茄小说** | `#D96800` | `#FF9F0A` | `book.closed.fill` |
| **喜马拉雅** | `#D64226` | `#FF6347` | `headphones` |

#### D. 番茄阅读器 5 套内置纸张主题（独立于系统浅/深色，自动遵循 Apple Books 护眼逻辑，正文对比度全 ≥ 7:1）
| 主题名 | 纸张底色 | 正文墨色 | 辅助/页眉色 | 实测对比度 | 适用场景 |
| --- | --- | --- | --- | :---: | --- |
| **素纸白（Paper）** | `#FAF9F6` | `#1C1C1E` | `#6E6E73` | **16.3:1** | 日间强光阅读（柔化纯白防刺眼） |
| **暖羊皮（Sepia）** | `#F4ECD8` | `#3B2E1E` | `#7A6A56` | **11.4:1** | 长时间小说沉浸（默认推荐） |
| **护眼青（Mist Green）** | `#E6F0E6` | `#1D2B22` | `#556B5C` | **12.8:1** | 午后/柔和光环境 |
| **深炭灰（Charcoal）** | `#1C1C1E` | `#D1D1D6` | `#8E8E93` | **11.1:1** | 夜间开灯阅读（低眩光） |
| **纯黑 OLED（True Black）** | `#000000` | `#B8B8BE` | `#6E6E73` | **10.5:1** | 关灯暗室，iPhone / iPad Pro OLED 极限省电 |

---

### 2. 材质与层次规范（Liquid Glass vs Standard Materials）
- **浮动功能层（可用系统标准 Liquid Glass / `.ultraThinMaterial`）**：
  - iOS 底部 `TabView`、iPadOS 顶部浮动 Tab Bar / 展开侧边栏、macOS `NavigationSplitView` 侧边栏与工具栏——**完全交由 SwiftUI 原生组件自动呈现**，不手搓自定义毛玻璃遮罩。
  - **跨模式迷你音频条**（iOS/iPadOS 吸附于 Tab Bar 上方；macOS 位于窗口内容区顶部工具栏胶囊或 `MenuBarExtra` 弹出窗，避免放窗口最底边被遮挡）：使用系统 `.regularMaterial`（支持「降低透明度」自动回落实体底色）。
  - **播放器浮动控制胶囊**（浮于高饱和度视频之上）：使用高透 `.ultraThinMaterial` 或清晰渐变 Scrim（`materials.md › Liquid Glass`：媒体上方保持内容通透，亮画面叠加 `35%` 暗遮罩保障对比度）。
- **内容层（严禁 Liquid Glass / 实时模糊）**：
  - 媒体卡片、详情页简介块、评论列表、番茄正文页、设置分组均采用纯语义底色（`surfaceCard`），确保滚屏 120Hz 零掉帧与最低 GPU 功耗。

---

### 3. 字体阶梯（`AppleTypography`）
UI 与导航统一使用系统字体（**SF Pro + 苹方 PingFang SC**），全面启用 SwiftUI 原生 `Font` Text Styles 以响应 iOS/iPadOS **Dynamic Type**；所有播放时间、进度百分比、章节号、下载速度统一加 **`.monospacedDigit()`** 防止数字跳动。

| 角色 | SwiftUI Style | iOS / iPadOS 基准 | macOS 基准 | 字重 | 用途 |
| --- | --- | :---: | :---: | --- | --- |
| `heroTitle` | `.largeTitle` / `.title` | `28–34pt` | `24–28pt` | Bold | 首页续播 Hero、详情页片名（最多 2 行） |
| `sectionTitle` | `.title2` / `.title3` | `20–22pt` | `17–19pt` | Bold / Semibold | 泳道标题（「继续看与读听」「推荐」「选集」） |
| `cardTitle` | `.subheadline` / `.headline` | `15pt` | `13pt` | Semibold / Medium | 卡片主标题（1–2 行，避免 Light/Thin） |
| `cardMeta` | `.footnote` | `13pt` | `11.5pt` | Regular | UP 主、作者、播放量、剩余时长、集数 |
| `body` | `.body` | `17pt` | `13.5pt` | Regular | 剧集简介、评论正文、喜马拉雅文稿 |
| `badge` | `.caption2` | `11pt`（不低于下限） | `10pt` | Semibold | `4K`、`DV`、`空间音频`、集数角标、段评计数 |
| `timer` | `.caption` `.monospacedDigit()` | `12–13pt` | `11–12pt` | Medium | 播放进度、睡眠定时倒计时、下载速率 |

> **番茄阅读器正文字体**：独立于系统 UI 字号，支持 `14pt – 32pt` 连续无级调节，可选 **系统默认（苹方）**、**系统宋体（New York + 宋体 SC）**、**系统楷体（楷体 SC）**、**圆体**，零额外字体包体积。

---

### 4. 间距、圆角与自适应卡片网格
- **基础网格**：`4pt` 微距 / `8pt` 主网格（页面外边距：iPhone `16pt`，iPad `24pt`，macOS `28pt`；泳道纵向间距 `28pt`）。
- **圆角（遵循 Apple 同心圆角 `ContainerRelativeShape`）**：
  - 媒体海报卡：`12pt`（iPhone）/ `14pt`（iPad & macOS），细微 `0.5pt` 描边（`Color.primary.opacity(0.08)`）防止亮/暗封面与背景融边。
  - Hero 大卡 / 分组面板：`16pt`–`20pt`。
  - 筛选胶囊 / 操作按钮：`Capsule()`（全圆角）。
  - 进度条：`2pt` 胶囊（常规 `3pt` 高，拖拽时平滑展开至 `7pt` 高并触发 `.sensoryFeedback(.selection)`）。
- **自适应卡片列数（基于可用容器宽度 `GeometryReader` / `GridItem(.adaptive)`，不硬编码机型）**：
  - **16:9 横屏视频卡（B 站 / YouTube / 继续观看）**：最小卡宽 `240pt`（iPhone 竖屏 `1–2` 列或横向泳道 `260pt` 宽；iPad 横屏 `3–4` 列；macOS `3–5` 列）。
  - **2:3 竖屏海报/书籍卡（红果短剧 / 番茄小说）**：最小卡宽 `112pt`（iPhone `3` 列；iPad `5–6` 列；macOS `5–7` 列）。
  - **1:1 方形专辑卡（喜马拉雅）**：最小卡宽 `140pt`（iPhone `2` 列；iPad `4–5` 列；macOS `4–6` 列）。

---

## 三、三端原生导航壳与多窗口架构

### 1. macOS 15+（Sequoia，Apple Silicon）
采用 `NavigationSplitView` + 原生 Toolbar + 独立 `Settings` 窗口 + 多窗口 + **`MenuBarExtra`** 组合，**无底栏关键按钮**，所有命令皆可在顶部菜单栏找到（`the-menu-bar.md › Best practices`）：

```text
菜单栏：[] [MyDouyin] [文件] [编辑] [显示] [播放] [窗口] [帮助]       [🎧 正在听: 凡人修仙传 ❚❚] ← MenuBarExtra
┌────────────────────┬───────────────────────────────────────────────────────────────────────┐
│ ● ● ●     [◫]     │  继续看与读听               [↓ 下载] [⇄ 同步]   [⌕ 搜索全部平台…]        │
├────────────────────┼───────────────────────────────────────────────────────────────────────┤
│  ◉ 继续看与读听     │  ┌─────────────────────────────────────────────────────────────────┐ │
│  ⌕ 全局搜索        │  │  [B站 · 第 3 集]  [4K] [空间音频]                 [16:9 羽化剧照] │ │
│                    │  │  作品主标题 · 已看 24:18 / 48:10                                 │ │
│  平台              │  │  ━━━━━━━━━━━────────────────                                     │ │
│  📺 哔哩哔哩        │  │  ( ▶ 继续播放 )   ( 详情 )   ( ⧉ 新窗口打开 )                     │ │
│  ▶  YouTube        │  └─────────────────────────────────────────────────────────────────┘ │
│  🎬 红果短剧        │                                                                       │
│  📖 番茄小说        │  继续观看 / 阅读 / 收听                                                │
│  🎧 喜马拉雅        │  ┌──────────┐ ┌──────────┐ ┌──────────┐ ┌──────────┐                  │
│                    │  │  卡片 1   │ │  卡片 2   │ │  卡片 3   │ │  卡片 4   │                  │
│  媒体库            │  └──────────┘ └──────────┘ └──────────┘ └──────────┘                  │
│  ★ 收藏与追剧       │                                                                       │
│  ↓ 离线缓存 (2)    │  快速进入平台                                                          │
│                    │  [ 哔哩哔哩 ] [ YouTube ] [ 红果短剧 ] [ 番茄小说 ] [ 喜马拉雅 ]         │
└────────────────────┴───────────────────────────────────────────────────────────────────────┘
  注：设置通过 ⌘,（MyDouyin › 设置…）打开独立原生 Settings 窗口，不占用侧边栏底部。
```

- **原生多窗口（`WindowGroup(id:for:)`）**：
  - 任意视频卡片右键「在新窗口打开」或按 `⌘⇧O`，可开启独立播放窗口（如一边写代码一边开着 B 站教程/YouTube 播客）。
  - **悬浮置顶小窗（Float on Top）**：播放窗口工具栏一键切换或按 `⌥⌘F`（`NSWindow.Level.floating` + `collectionBehavior = [.canJoinAllSpaces, .fullScreenAuxiliary]`），无多余标题栏干扰，支持自由等比缩放与悬停显示精简播控。
- **菜单栏常驻听书播控（`MenuBarExtra`）**：
  - 仅在有喜马拉雅或番茄听书活跃/最近播放时显示简洁波形/耳机图标（设置中可切换「仅播放时显示 / 始终显示 / 关闭」）。
  - 点击展开原生 Popover：专辑/书名、章节名、进度条、`↺15s / ▶❚❚ / ↻30s`、倍速快捷切、睡眠定时倒计时、AirPlay 音频输出切换与「打开主窗口」。
- **完整 macOS 菜单栏映射**：
  - **MyDouyin**：关于 MyDouyin、`设置… (⌘,)`、隐藏/退出。
  - **文件**：新建浏览窗口 (`⌘N`)、导出当前离线视频到 Finder (`⌘E`)、立即 WebDAV 同步 (`⇧⌘S`)、关闭窗口 (`⌘W`)。
  - **显示**：显示/隐藏侧边栏 (`⌃⌘S`)、进入全屏 (`⌃⌘F`)、悬浮置顶小窗 (`⌥⌘F`)、切换红果纯黑居中 (`⇧⌘B`)。
  - **播放**：播放/暂停 (`Space`)、快退/快进 (`←`/`→`)、上一集/下一集 (`⌘[`/`⌘]`)、弹幕开关 (`D`)、字幕开关 (`C`)、加速/减速、睡眠定时。

---

### 2. iPadOS 18+（含 Stage Manager / Split View / 妙控键盘）
采用 **`TabView` + `.tabViewStyle(.sidebarAdaptable)`**（`tab-bars.md › Tablet (iPadOS)`）：
- **默认顶部浮动 Tab Bar（5 项，不拥挤）**：`继续` | `影视` | `阅读` | `听书` | `搜索`，左侧带系统自带「展开侧边栏」图标。
- **展开侧边栏模式**：呈现与 macOS 一致的两层导航（顶部 `继续`、`搜索`；`平台` 分组平铺 B 站 / YouTube / 红果 / 番茄 / 喜马拉雅；`媒体库` 分组放收藏与离线下载），并支持 `TabViewCustomization` 拖拽常用平台到顶部栏。
- **Stage Manager / Split View 流畅适配**：
  - 窗口缩窄至 `compact` 水平尺寸类时，自动切换为 iPhone 同款底部 Tab Bar + 单栏阅读布局，所有功能零缺失。
  - 窗口处于 `regular` 宽度时：详情页采用左图右文双栏布局、番茄阅读器自动启用 **双栏对开页（Book Spread）**、红果短剧启用 **横屏左右分栏**。
- **键鼠与触控板深度支持**：
  - 所有卡片与按钮挂载 `.hoverEffect(.highlight)` / `.hoverEffect(.lift)`；
  - 妙控键盘完整复用 macOS 播放与阅读快捷键（`Space`、`←`/`→`、`F`、`D`、`C`、`⌘F` 搜索、`⌘,` 设置）。

---

### 3. iOS 18+（iPhone 紧凑宽度）
严格遵守 `tab-bars.md › Best practices`（**最多 5 个 Tab，绝不出现 More 溢出**）与 `tab-bars.md › Phone (iOS)`（支持尾部独立搜索 Tab + 附着于 Tab Bar 上方的迷你音频条 + 向下滚动时自动收敛 `.tabBarMinimizeBehavior(.onScrollDown)`）：

```text
┌────────────────────────────────────┐
│  继续看与读听            [↓]  [⚙]  │ ← 顶栏：仅放离线下载与设置入口
├────────────────────────────────────┤
│  ┌──────────────────────────────┐  │
│  │  [B站 · 第 3 集]     [4K]    │  │
│  │  作品主标题（2 行）            │  │ ← 16:9 续播 Hero（大拇指区直达）
│  │  ━━━━━━━━────  剩余 23 分钟   │  │
│  │  ( ▶ 继续播放 )   ( 详情 )    │  │
│  └──────────────────────────────┘  │
│  继续观看 / 读听                   │
│  ┌──────────────┐ ┌──────────────┐ │
│  │  16:9 / 2:3  │ │  16:9 / 2:3  │ │ ← 横向泳道
│  └──────────────┘ └──────────────┘ │
│  进入平台                          │
│  [B站] [YouTube] [红果] [番茄] [喜] │ ← 5 平台横向快捷胶囊
├────────────────────────────────────┤
│ [封面] 凡人修仙传 第42集   [▶] [×] │ ← 仅听书/有声书活跃时吸附出现
├────────────────────────────────────┤
│ [继续]  [影视]  [阅读]  [听书] [⌕] │ ← 5 个一级 Tab（Liquid Glass）
└────────────────────────────────────┘
```

- **`影视` Tab 顶部子平台切换**：顶部使用系统分段/胶囊条在 **哔哩哔哩 | YouTube | 红果短剧** 间一键切换（记住上次所选），从首页点击任一平台快捷卡则直接定位到该平台。
- **单手握持友好**：支持全屏边缘右滑返回；列表行支持左右滑动快捷操作（收藏 / 删除历史 / 离线缓存）；关键弹窗（选集、评论、段评、听书定时、画质切换）统一采用原生 `.sheet` + `.presentationDetents([.medium, .large])` + Grabber 指示条，单手下拉即关。

---

## 四、核心页面与 5 平台体验蓝图

### 页面 1：默认启动页 — 聚合「继续看 / 继续读听」首页（0 外网冷启动）
- **冷启动数据源**：仅读本地 `hub.json` + WebDAV 本地同步缓存 + 离线下载队列，**0 个外网站点请求**。
- **三段式信息结构**：
  1. **顶部续播 Hero**：展示最近一次未完成的条目（视频/短剧/小说/有声书统一适配）：
     - 视频/短剧：16:9 封面右侧/顶部自然裁切（`top` 对齐防切人脸）+ 精确进度条 + 主按钮「继续播放」+ 次按钮「详情」。
     - 番茄小说：展示书封 + 「读到 第 N 章 · 标题」+ 主按钮「继续阅读」+ 次按钮「继续听书」。
     - 喜马拉雅：展示方封 + 「听到 第 N 集 · 剩余 X 分」+ 主按钮「继续收听」。
  2. **继续看 / 继续读听横向泳道**：按最近访问时间混排展示最近 20 条记录，带轻量类型角标（`B站`、`YouTube`、`红果`、`番茄`、`喜马拉雅`）和底部细进度条；长按/右键支持「标记已看完 / 从继续看移除」。
  3. **5 平台入口与离线快取区**：5 个平台快捷入口 + 「我的离线缓存（断网直开）」横向栏（仅在存在离线视频或离线书籍时显示，零空占）。
- **首次冷启无历史态**：Hero 呈现清爽欢迎卡与 3 个直达引导操作（「登录 B 站 / YouTube 账号」「配置 WebDAV 跨端同步」「立即浏览平台」），绝不弹窗拦截启动（`onboarding.md`）。

---

### 页面 2：5 平台浏览页与创作者主页
顶部采用轻量横向频道胶囊条（如 B 站：`推荐 | 动态 | 热门 | 番剧 | 我的`；YouTube：`推荐 | 订阅 | 历史`；红果：`推荐 | 真人剧 | 漫剧 | 榜单 | 追剧`；番茄：`书架 | 推荐 | 排行 | 分类`；喜马拉雅：`在听 | 订阅 | 推荐 | 分类`）：
- **下拉刷新 & 增量加载**：所有列表使用 `LazyVGrid` / `LazyHStack` 虚拟化复用，封面解码严格绑定视口尺寸；快速滚动时挂起离屏低优先级缩略图解码。
- **上下文菜单（长按 / 右键）**：统一提供「收藏 / 追剧 / 加入书架」「离线下载」「在新窗口打开（macOS）」「查看创作者 / UP 主主页」。
- **创作者主页（B 站 UP 主 / YouTube 频道）**：顶部头像 + 简介 + 关注/订阅胶囊 + 粉丝/作品数，下方按自适应网格铺开作品列表。

---

### 页面 3：媒体详情页（视频 / 短剧 / 小说 / 专辑）
- **宽屏（macOS / iPad Regular）**：上方左侧固定比例海报 + 右侧片名、元数据胶囊（评分 · 年份 · 总集/总章数 · 平台）+ 简介 + 操作栏（`▶ 播放/阅读`、`★ 收藏/书架`、`↓ 离线缓存`）；下方全宽分栏展示选集网格 / 章节目录 / 评论。
- **紧凑屏（iPhone / iPad Compact）**：顶部渐隐封面与信息区，主操作按钮置中偏下便于单手点击，下方为原生分段切换（`选集 / 目录` | `相关推荐` | `评论`）。
- **平台特色入口**：
  - **哔哩哔哩**：支持分 P / 合集多选批量离线下载（清晰度可选最高可用 / 4K / 1080p）、一键三连（长按点赞触发轻触觉反馈）、完整楼中楼评论树。
  - **红果短剧**：严格区分 **同部剧换季/同原著改编（默认直接展示）** 与 **同类猜你喜欢（折叠收起）**；当存在番茄原著关联时，提供醒目胶囊 **`📖 阅读番茄原著《xxx》`**，点击直跳原生番茄阅读器对应书籍。
  - **番茄小说**：顶部展示字数、连载/完结状态、评分与简介，提供 **`开始阅读`**、**`听书`**、**`加入书架`**、**`离线缓存（后 50 章 / 后 100 章 / 全本）`** 四个高频直达操作。
  - **喜马拉雅**：提供 **`继续收听`**、**`订阅专辑`**、**`专辑设置（跳过片头/片尾秒数 + 记忆倍速）`**、分批选集区与音频文稿标识。

---

### 页面 4：全屏视频播放器（B 站 / YouTube）

```text
┌─────────────────────────────────────────────────────────────────────────┐
│ ←  片名 · 第 04 集                  [4K] [DV] [空间音频] [AirPlay] [⧉]   │ ← 3s 无操作渐隐
│                                                                         │
│                                                                         │
│                     AVPlayerLayer 硬解视频直出                           │
│                  （可选单层 Canvas/CALayer 弹幕，默认关闭）               │
│                                                                         │
│                 [YouTube 默认中英双语字幕 / 外挂字幕安全区]               │
├─────────────────────────────────────────────────────────────────────────┤
│ 00:18:42  ━━━●━━━|━━━━━━━━━━|━━━━━━━━━━━━━━━|━━━━━━━━━  00:52:10        │ ← YouTube 章节分段刻度
│ [❚❚] [下一集]     [画质: 4K] [字幕: 中英双语] [音轨: 原声] [弹幕: 关] [1x]│
└─────────────────────────────────────────────────────────────────────────┘
```

- **核心播控与画质**：
  - 全程 `AVPlayerLayer` 硬件解码，保留原片纵横比（`playing-video.md › Best practices`），双指捏合切换适应/填充。
  - **YouTube 专属**：进度条自动渲染章节分段刻度，拖动时气泡实时预览当前章节名；默认开启 **中英双语字幕**（无官方中字时自动译中）；支持原声多语言音轨（`audioTracks`）一键切换。
  - **哔哩哔哩专属**：记忆 4K / 杜比视界 / 杜比全景声清晰度偏好；分 P / 合集自动连播；播放器内一键三连与右侧/底部评论抽屉。
  - **单层零分配弹幕**：默认关闭；开启时使用单层 `Canvas` / `CALayer` 渲染，支持字号、透明度、滚动速度、同屏区域（`30%` / `50%`）、屏蔽顶底/彩色弹幕。
  - **长视频定时关闭**：`15 / 30 / 60 分钟` 或 `播完本集停`，与全局倍速记忆（`0.5x–3.0x`）统一收在播放器更多菜单。
- **全平台输入手势与快捷键**：
  - **iOS / iPadOS 手势**：左半屏上下滑调亮度、右半屏上下滑调音量、横滑精准快进退（带时间增量浮标）、长按画面 `2x`（上滑切 `3x`，松手恢复）、双击暂停/播放；支持 **自动进入系统 PiP 画中画**（退后台或上滑回桌面无缝缩窗）。
  - **macOS / iPad 物理键盘**：`Space` 播放/暂停、`←`/`→` 快退/快进（默认 `5s`，设置可调 `10s`）、长按 `→` 临时 `2x`、`↑`/`↓` 音量、`F` 全屏、`D` 弹幕、`C` 字幕、`⌥⌘F` 悬浮置顶小窗（均可在设置内自定义快捷键）。

---

### 页面 5：红果短剧三端专属播放器

```text
macOS / iPadOS 横屏（默认左右分栏）                    一键收起：纯黑居中（或 iPhone 竖屏）
┌───────────────────────────┬────────────────────┐  ┌─────────────┬───────────────────┬─────────────┐
│                           │ [选集] 简介  弹幕   │  │             │                   │             │
│       9:16 竖屏视频        ├────────────────────┤  │   #000000   │    9:16 竖屏视频   │   #000000   │
│   AVPlayerLayer 无裁切     │  1   2   3  [4▶]   │  │   OLED 纯黑 │   完整居中无遮挡   │   OLED 纯黑 │
│                           │  5   6   7   8     │  │             │                   │             │
│                           │ ────────────────── │  │             │                   │             │
│                           │ 📖 番茄原著《xxx》  │  │             │                   │             │
│                           │   [直跳原生阅读器]  │  │             │                   │             │
│ 01:12 ━━━●───── 02:30     │ [→ 纯黑居中 ⇧⌘B]   │  │             │ 01:12 ━━━●── 02:30 │             │
└───────────────────────────┴────────────────────┘  └─────────────┴───────────────────┴─────────────┘
```

- **iPhone（紧凑竖屏）**：全屏 9:16 沉浸播放，上下轻扫切集，底部右侧极简悬浮操作（选集 / 简介与番茄原著 / 收藏 / 弹幕开关），点击「选集」或「原著」弹出半高原生 Sheet，不遮死上半屏画面。
- **macOS / iPadOS（横屏大屏）**：默认左 9:16 视频 + 右 `360pt` 面板（`选集` / `同剧季与番茄原著` / `弹幕与评论`），按 `⇧⌘B` 或点切换按钮一键平滑收起为 **纯黑居中模式**。
- **跨模式直跳番茄原著**：在详情页或播放侧栏点击同原著卡片，立即释放视频解码器并无缝推进到 **原生番茄阅读器**。
- **自动连播下一季**：末集最后 5 秒出现轻量浮标「即将连播第 N+1 季（取消）」，自动续播无需手动找剧。

---

### 页面 6：番茄小说原生阅读器（全项可配 · 单双栏 · 段评 · 双引擎听书）

```text
iPadOS Regular / macOS 宽屏（自动双栏对开页）                 iPhone 竖屏（单栏 + 段评气泡）
┌────────────────────────────┬────────────────────────────┐  ┌──────────────────────────────────┐
│ 第一百二十八章 风起云涌      │                            │  │ 第一百二十八章 风起云涌            │
│                            │  韩立微微颔首，将玉简收入袖  │  │                                  │
│  夜色沉沉，青石巷尽头的灯   │  中，转身望向远方雾霭。 (12)│  │  夜色沉沉，青石巷尽头的灯笼在微  │
│  笼在微风里轻轻摇晃。  (8)  │                            │  │  风里轻轻摇晃。             [8]  │ ← 行尾段评气泡
│                            │  “既如此，便由在下走这一    │  │                                  │   （可一键隐藏）
│  他停下脚步，目光落在门楣   │  遭。”                      │  │  他停下脚步，目光落在门楣上斑驳  │
│  上斑驳的铜环。            │                            │  │  的铜环。                        │
│                            │                            │  │                                  │
├────────────────────────────┴────────────────────────────┤  ├──────────────────────────────────┤
│ 第 128 / 642 章                          42.6%  08:15   │  │ 第 128/642 章       42.6%  08:15 │
└─────────────────────────────────────────────────────────┘  └──────────────────────────────────┘
   轻点中央唤出上下毛玻璃工具栏：[目录] [章评] [段评显隐] [🎧 双引擎听书] [自动阅读] [Aa 排版设置]
```

- **排印引擎与零功耗**：
  - 使用 CoreText 预分页（水平翻页）或虚拟化段落列表（上下连续滚动）；静止阅读态 **0 后台渲染循环**，ProMotion 屏幕自动降至最低刷新率。
  - **iPad / Mac 自动双栏排版**：容器宽度 `≥ 820pt` 时默认启用两页对开双栏（设置中支持手动锁定「单栏 / 自动双栏」），中文标点挤压与行首避头尾自动对齐。
- **全项可自行设置（`Aa` 排版抽屉实时预览，无需离开当前页）**：
  1. **翻页方式**：`左右平移` / `覆盖翻页` / `无动画极速` / `上下连续滚动`。
  2. **自动阅读**：一键开关 + 速度滑块（按 **字/分** 调节，如 `200 – 900 字/分`），轻触屏幕暂停、再次轻触继续。
  3. **纸张与主题**：5 套预设主题（`素纸白` / `暖羊皮` / `护眼青` / `深炭灰` / `纯黑 OLED`），支持「夜间自动切深炭/纯黑」。
  4. **精细排印**：字体（苹方 / 宋体 / 楷体 / 圆体）、字号（`14–32pt`）、行距（`1.2x–2.2x`）、段距（`4–28pt`）、左右边距（`12–48pt`）。
- **段评与章评互动**：
  - **段评**：基于 Go Core `ParagraphCommentCounts` 在每段末尾渲染极轻巧的胶囊计数徽章（如 `8`），点击直接从底部/右侧弹出该段热评与回复（`ParagraphComments`），工具栏提供 **一键隐藏/显示所有段评气泡**（纯净阅读无打扰）。
  - **章评**：每章末尾卡片与顶部工具栏直达本章章评（`ChapterComments`），支持点赞与展开回复。
- **双引擎听书（实时高亮朗读段落 + 后台/锁屏/灵动岛同步）**：
  - **引擎 1 — Apple 原生离线语音（`AVSpeechSynthesizer`）**：零网络依赖、断网离线可用，支持选择系统高品质中文语音（如 Tingting Enhanced / Siri 语音）、语速与音调调节。
  - **引擎 2 — OpenAI 兼容 TTS（对接 `internal/fq/tts`）**：支持自定义 Base URL / API Key / Model / Voice（兼容 OpenAI、Fish Speech、Kokoro、ChatTTS 等），段落级预合成 + LRU 本地缓存，网络失败自动优雅回落至系统语音。
  - **朗读体验**：正文自动高亮当前朗读段落并随句翻页；支持睡眠定时（`15/30/60 分` / `读完本章停`）；切回其他页面后自动转入底部迷你条 / macOS `MenuBarExtra` / iOS 灵动岛持续朗读。
- **离线缓存与断网阅读**：
  - 支持单本书一键缓存 **后 50 章 / 后 100 章 / 全本**（仅 Wi-Fi 开关保护），离线章节在目录中带轻勾选标；无网时打开即可秒开正文与系统语音听书。

---

### 页面 7：喜马拉雅音频中心 & 跨模式音频生态
- **全屏音频播放器（Apple Music / Podcasts 质感）**：
  - 居中高清 1:1 专辑封面（播放态轻放大 `1.04x` + 极轻环境阴影，暂停收回 `0.94x`；遵循 Reduce Motion 自动禁缩放）。
  - 下方大触控播控区：`↺ 15s`、`上一集`、`▶ / ❚❚`、`下一集`、`↻ 30s`，底部功能行：`倍速 (0.75x–3.0x)`、`定时关闭 (15/30/60 分 / 播完本集停)`、`跳过片头/片尾`、`文稿/字幕抽屉`、`AirPlay 2 音频路由`、`选集列表`。
  - **文稿/字幕抽屉**：支持同步高亮当前播讲片段，点击任意句子直跳对应时间点。
  - **专辑级记忆**：每张专辑独立记忆跳过片头/片尾秒数与倍速偏好，换专辑自动恢复。
- **跨模式底部迷你条（iOS / iPadOS）与 `MenuBarExtra`（macOS）**：
  - 离开喜马拉雅或番茄听书后持续后台播放；在任意页面点击播放视频（B 站 / YouTube / 红果）时，**自动暂停当前音频并释放独占音频会话**（`playing-video.md › Best practices`：杜绝双路混音）。
- **极速版账号保活**：Go Core 纯 Go 扫码登录与无感保活，状态展示在「设置 › 账号」。

---

### 页面 8：离线缓存中心与原生设置
- **离线缓存管理页**：
  - 顶部空间占用条（分段展示 **B 站离线视频** / **番茄离线书籍** / **图片与 TTS 缓存** 各自占用 MB/GB）+ 一键「清理缓存」。
  - 下载队列实时展示进度条、速度、暂停/断点续传/删除；B 站已完成条目支持断网直播，**macOS 提供右键/按钮「在 Finder 中显示 / 导出 MP4」**。
  - 默认开启「仅 Wi-Fi 下载」，蜂窝网络点击下载弹出清晰提示确认。
- **原生设置架构**：
  - **macOS**：严格使用 SwiftUI `Settings { TabView { ... } }` 独立设置窗口（`⌘,` 打开，固定顶部工具栏 5 窗格：`通用与同步`、`播放与音频`、`阅读与听书`、`账号与网络`、`存储与关于`），禁用最小化/最大化按钮并记忆上次打开窗格（`settings.md › Desktop (macOS)`）。
  - **iOS / iPadOS**：标准原生 `Form` 分组列表，分区结构与 macOS 一致：
    1. **账号管理**：B 站（多账号切换）、YouTube（OAuth2 扫码/多账号）、红果、番茄（可选导入 Cookie）、喜马拉雅——全部纯 Go 扫码/令牌，**0 WebView**。
    2. **WebDAV 加密同步**：服务器地址、账号口令（存于 Go Core `0600` 私有目录，零 Keychain 弹窗）、加密口令、上次同步状态、一键「立即同步」（策略：启动静默拉取 + 切后台/退出增量推送 + 冲突按最新时间戳合并）。
    3. **播放与弹幕**：全局默认倍速、YouTube 默认中英双语、弹幕默认关闭与样式预设、长视频定时、快捷键自定义（macOS/iPad）。
    4. **阅读与听书**：默认翻页方式、纸张主题、OpenAI 兼容 TTS 服务配置（Endpoint / Key / Model / Voice）。
    5. **下载与网络**：仅 Wi-Fi 下载、B 站默认下载清晰度、macOS 自定义下载目录、YouTube 独立代理（默认跟随系统代理，可手填 HTTP/SOCKS5 且仅作用于 YouTube）。
    6. **关于与诊断**：版本号、当前 Go Core 内存占用与本地诊断日志导出（**无上游自动更新入口**）。

---

## 五、Apple 原生生态深度集成规范

### 1. AirPods 生态与动态音频会话路由（`AudioSessionCoordinator`）
| 场景 | `AVAudioSession` Category & Mode | Route Sharing Policy | 核心体验 |
| --- | --- | --- | --- |
| **视频播放（B 站 / YouTube / 红果）** | `.playback` + `.moviePlayback` | `.longFormVideo` | 自动激活多声道 **空间音频与头部追踪**；AirPods Pro / Max 跨 Mac / iPad / iPhone 自动切换 |
| **音频 / 听书（喜马拉雅 / 番茄双引擎听书）** | `.playback` + `.spokenAudio` | `.longFormAudio` | 高德/苹果地图导航语音或 Siri 播报时自动暂停/压低并优雅恢复（`AVAudioSession.interruptionNotification` 检查 `.shouldResume`） |
| **纯浏览 / 静态阅读** | 释放活跃会话（`.notifyOthersOnDeactivation`） | — | 不打断用户正在播放的 Apple Music / 播客，零音频引擎驻留功耗；激活失败自动回滚状态，可裁剪后台主动切回 `.idle` |

- **全链路耳机控制**：
  - 监听 `AVAudioSession.routeChangeNotification`：摘下 AirPods / 拔出耳机自动暂停，重新佩戴按系统习惯续播。
  - 完整注册 `MPRemoteCommandCenter` + `MPNowPlayingInfoCenter`：AirPods 捏按支持暂停/播放、连捏两下切下一集/快进 15s、连捏三下切上一集/快退 15s，锁屏与控制中心同步封面与精确进度。
  - 所有视频/音频播放器均内置原生 **AirPlay 2** 选择器（`AVRoutePickerView`）。

### 2. Handoff 跨设备无缝接力（免付费证书，原生可用）
- 注册 3 个 `NSUserActivityTypes`（仅需同 Apple ID + 蓝牙/Wi-Fi，**免费 Apple ID 完全支持**）：
  - `dev.margbug.mydouyin.watch`（视频/短剧：`source`, `id`, `episodeIndex`, `positionSec`）
  - `dev.margbug.mydouyin.read`（番茄小说：`bookId`, `itemId`, `paragraphIndex`）
  - `dev.margbug.mydouyin.listen`（喜马拉雅/听书：`source`, `id`, `episodeIndex`, `positionSec`）
- Mac Dock、iPad App Switcher 与 iPhone 底部切换条自动弹出接力图标，点一下直达对方当前秒数/段落，并配合 WebDAV 同步保持多端进度一致。

### 3. 灵动岛与锁屏 Live Activities（零 App Groups · 免费签名专项）
严格遵循 `live-activities.md` 全部 4 种形态与免费 Apple ID 限制：

| 形态 | 适用场景 1：喜马拉雅 / 番茄听书 | 适用场景 2：B 站 / 番茄离线下载 |
| --- | --- | --- |
| **Compact（标准双侧）** | 左侧：缩略封面（同心圆角）或耳机图标；右侧：动态音频波形 + 剩余时间（`.monospacedDigit()`） | 左侧：下载箭头图标；右侧：百分比（如 `68%`） |
| **Minimal（多活动并存 / 横屏 28pt 窄态）** | 严格适配 **`28pt` 直径圆**（`isDynamicIslandLimitedInWidth`）：仅显示平台色音频波形或环形进度 | 严格适配 `28pt` 直径圆：微型环形进度环 |
| **Expanded（长按展开）** | 封面 + 标题/章节 + 进度条 + 唯一核心交互按钮（播放/暂停，通过 URL Scheme `mydouyin://audio/toggle` 回调主 App，遵循 `live-activities.md › Offering interactivity` 减少误触） | 当前任务标题 + 进度条 + 速度/已下数量 + 点击直达离线页（`mydouyin://downloads`） |
| **Lock Screen / StandBy** | 同心圆角卡片，适配浅色/深色与 Always-On 低亮度高对比度，点击直达对应播放/阅读页 | 同心圆角进度卡片，完成时优雅展示「下载完成」并在 10 秒后自动结束活动 |

- **零 App Groups 架构**：主 App 通过 `ActivityKit` 的 `Activity.request / update / end` 直接推送 `ContentState`，Widget Extension 仅做纯声明式渲染 + `Link(destination: URL)` 深链回调主 App，**不申请任何 App Groups Entitlement**，免费 Apple ID 7 天签与 SideStore / AltStore 100% 稳定运行。
- **App ID 配额保护**：`apple/project.yml` 提供 `ENABLE_LIVE_ACTIVITY` 开关（免费 Apple ID 每 7 天上限 10 个 App ID，配额紧张时可一键关闭 Extension 仅编主 App，只占 1 个 App ID）。

---

## 六、`MyDouyinKit` 共享架构与工程组织（Phase 2B 蓝图）

```text
apple/
├── project.yml                         # XcodeGen 定义：macOS / iOS(+iPadOS) / 可选 MyDouyinLiveActivity
├── MyDouyinCore.xcframework            # scripts/build-apple-core.sh 产物（ios-arm64 / sim / macos-arm64）
├── MyDouyinKit/                        # 纯 Swift 6 Package（0 WebKit，0 UIKit/AppKit 业务逻辑耦合）
│   ├── CoreBridge/                     # CoreRuntime（独立 cgoQueue 启停/Trim/Suspend/Resume，13 个 C 符号）、CoreClient（async/await HTTP+WS）
│   ├── Models/                         # WireModels（对齐 internal/core JSON 契约）
│   ├── Stores/                         # @Observable：AppModel、BrowseStore、ReaderStore、AudioStore、DownloadStore
│   ├── Media/                          # VideoEngine（AVPlayerLayer）、AudioSessionCoordinator、NowPlaying、DanmakuEngine、SubtitleEngine
│   ├── Reader/                         # CoreTextPaginator、DualEngineTTS（AVSpeech + OpenAI）、ReaderSettings
│   ├── Cache/                          # ImagePipeline（下采样 + 内存池裁剪）、OfflineBookCache
│   └── Ecosystem/                      # HandoffManager、LiveActivityBridge（零 App Groups）
├── MyDouyinApp/                        # 纯 SwiftUI Multiplatform 视图
│   ├── Shell/                          # MacShellView（NavigationSplitView + Settings + MenuBarExtra）、IPadShellView（sidebarAdaptable）、IOSShellView（5-Tab）
│   ├── Home/                           # HubHomeView（0 外网冷启动续播首页）
│   ├── Browse/                         # ModeBrowseView、MediaCardView、CreatorView、SearchView
│   ├── Detail/                         # MediaDetailView（含红果→番茄原著直跳、B站/番茄离线入口）
│   ├── Player/                         # VideoPlayerView（含悬浮窗/PiP/章节/双语字幕）、HongguoSplitPlayerView
│   ├── Reader/                         # FanqieReaderView（单双栏/4种翻页/段评气泡/章评/听书条/Aa面板）
│   ├── Audio/                          # XimalayaPlayerView、MiniAudioBar、MenuBarAudioPopover
│   └── Settings/                       # NativeSettingsView、DownloadsView、AuthQRView、WebDAVSettingsView
└── MyDouyinLiveActivity/               # 可选 WidgetKit Extension（零 App Groups）
```

---

## 七、Phase 2B & Phase 3 实机量化验收门禁

代码实现后，将在本机 Apple Silicon Mac、iPhone 与 iPad 上借助 **Xcode Instruments（Allocations / Energy Log / Time Profiler）** 逐项验证：

1. **纯度与签名门禁**：
   - 全局检查 `apple/` 确认 **0 `WebKit` / `WKWebView` 导入**，App 二进制 `otool -L` 无 `WebKit.framework`。
   - `scripts/build-apple-core.sh` 与 `scripts/build-ios-ipa.sh` 生成仅含 `arm64` 的 `MyDouyinCore.xcframework` 与可直喂 SideStore / AltStore 的 `.ipa`；零 App Groups 灵动岛真机安装与更新成功。
2. **内存与能耗门禁**：
   - 首页冷启动 0 外网请求，首屏可交互 `< 400ms`。
   - 浏览与 4K 硬解播放稳定态：iOS/iPadOS Go Core 驻留 `< 96 MiB`、整进程内存受控无泄漏；macOS Go Core `< 192 MiB`。
   - 番茄静态阅读态 Instruments Energy Log 显示 **Very Low / 0% GPU 持续占用**（ProMotion 自然降帧）；退后台 10 秒后内存明显回落。
3. **跨端功能与生态闭环**：
   - **5 平台全链路**：B 站（4K/多P下载/三连/评论）、YouTube（0 WebView 1080p–4K 播放/章节/中英双语字幕/多音轨）、红果（左右分栏↔纯黑居中/连下一季/直跳番茄原著）、番茄（4 翻页模式/5 主题/单双栏/段评章评/双引擎听书/离线全本）、喜马拉雅（定时/文稿/专辑跳过与倍速/迷你条/macOS 菜单栏常驻）。
   - **生态联调**：AirPods 空间音频与语音压低恢复、Mac/iPad/iPhone Handoff 一键接力、四端（含 Android TV）WebDAV 加密同步一致。
