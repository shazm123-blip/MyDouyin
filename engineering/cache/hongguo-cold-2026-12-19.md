# 红果首批、完整推荐与家庭网络分流

2026-12-19，在 Mac 上以独立游客目录复测。每轮新建临时账号目录和页面缓存，系统 DNS、路由器与上游 CDN 可能仍有缓存。没有变动家庭网络配置，未安装手机应用，电视真机验收继续暂缓。

## 冷启动结果

[24 条逐次记录](hongguo-cold-2026-12-19.csv) 中，首批指核心发出可操作的卡片或 Swift 收到事件，完整指正式接口返回并解码，未测封面和界面绘制。表中时间为中位数，括号内为范围，单位为毫秒。

| 组别 | 次数 | 首批 | 完整推荐 |
|---|---:|---:|---:|
| before 原游客分类补充 | 5 | 1363（1323～1558） | 4928（4531～5995） |
| try 官网补充试跑 | 3 | 179（178～187） | 4472（4337～5631） |
| after 核心冷启动 | 10 | 236（193～358） | 4723（4126～5493） |
| mac 嵌入式核心和 WebSocket | 3 | 226（219～333） | 5327（5106～5904） |
| preload 跨入口预取，计时从联网开始 | 3 | 220（198～331） | 5073（3809～5131） |

- before 五次都触发首批超一秒的测试断言。after 十次均在一秒内拿到三张卡片，正式页合并后 10～14 张，均有翻页游标，快照回读 0.12～0.26 毫秒。完整推荐中位数低约 205 毫秒，样本小且有重叠，无法归因或保证稳定提速。Mac 的三次完整推荐都超过 5 秒。登录用户未测。
- preload 在允许预取的场景模拟提前约 2 秒加载刷剧，随后打开推荐。三次都合并为一个主请求，进入后仍等 1809～3129 毫秒，完整页再次读取为 0.12～0.16 毫秒。表中该组完整时间为实测提前量与剩余等待之和。CSV 空列表示对应探针没有采集。
- 推荐和刷剧使用同一缓存。仅在无筛选、无游标、无显式刷新或恢复且订阅预览的游客首屏，和正式推荐并行请求[红果官网](https://hongguoduanju.com/)的热播短剧。只读取公开页面数据，不执行脚本、不跟随重定向或带登录信息。最多读取 512 KiB，限时 900 毫秒，选取最多三张有集数、可识别且不标付费的卡片。官网结构改变或响应失败时，前台仍可用原筛选页补充，两者共用 2.2 秒预算。允许完整预取的网络多一次官网请求，预取不再追加筛选页请求。登录用户继续走原推荐。若主请求失败，不会把热播卡片保存为完整推荐。
- 已展示的卡片固定在原位，去重时保留正式数据。已命中预览时跳过 tab 的额外预览解析。SDK 仍须先从 tab 取得本次会话参数才能请求 cell/change，完整页保留正式游标。大响应按已知长度分配并检查截断与超限。3 MiB 内存读取三轮基准中，原实现每次分配约 7.03 MB，30 次分配，改后约 3.15 MB，4 次分配。读取中位数 0.297 → 0.100 毫秒。这项优化主要节省内存。
- 额外测试 gzip 开关各四次，完整推荐各有波动，启用时四次 tab 均未观察到 Go 自动解压。保留 SDK 传输约定。未固定 CDN 地址，也未替换正式推荐来源。

## 应用与网关

[45 条请求分段计时](hongguo-routes-2026-12-19.csv)覆盖红果官网、注册、推荐、续页、详情和番茄公开推荐、注册、推荐、续页。一次正常环境，两次仅对测试进程设无效环境代理，两次核对家庭网关，其中 dashboard 轮同步检查控制面板。全部 HTTP 200。每轮核对三张红果官网卡片的详情 ID、标题和非零集数，番茄各收到 9 条公开和 32 条正式结果。计时探针中番茄用同一代理策略注入 OHG 传输以采集响应头，未覆盖正文、音视频或全部第三方书源。

- Mac 系统未启用显式代理，原测试环境没有 HTTP_PROXY 或 HTTPS_PROXY。红果已配置 Direct，番茄默认配置改为内置请求直接连接，保留显式 ProxyFunc 覆盖，第三方源使用独立客户端。无效代理对照表明测试请求未使用该环境代理。
- 当前默认网关和 DNS 为 192.168.0.254，推荐 API 的系统路由经 en9。按 [APNIC 分配记录](https://ftp.apnic.net/stats/apnic/delegated-apnic-latest) 20261219 批次核对，本次所有对端地址的分配国家代码均为 CN。地址登记不能证明实际出口或物理路径。
- 正常环境下两者的推荐 API 同为 221.181.74.252。红果 tab 的 TCP、TLS 各为 4.99、9.89 毫秒，首字节 2352.95 毫秒，服务端 Server-Timing 报告 origin 2327 毫秒。续页复用连接，首字节 1841.08 毫秒，origin 1838 毫秒。番茄对应两次首字节 1888.32、1406.73 毫秒，origin 1865、1402 毫秒。主要等待发生在上游。write_at 与 first_byte_at 均从该次 HTTP 请求开始累计，inner 与 origin 可能嵌套，不能相加。
### OpenClash 现场核对

本次家庭网络下，Mac 上实测的红果、番茄请求高度符合大陆绕过，未观察到经 OpenClash 转发至海外节点。未修改分流规则、DNS 或设备代理。这个结论限定于所测 Mac、域名、时间和网络环境，不能替代手机或电视的实际分流验证，也无法证明运营商公网的每一跳。

1. 无认证接口返回 401。随后通过浏览器中可用的 LuCI 和 MetaCubeXD 控制面板只读查验。Meta 正在运行，运行模式选中“增强”，代理模式选中“规则”，区域绕过选中“大陆”。同一台 Mac 的 YouTube 对照连接通过源端口匹配到 YouTube 规则与香港节点，证明面板能看到该设备的被代理连接。
2. 重跑游客请求时检索活动连接，结束后在已关闭列表分别检索四个域名和实际连接 IP。推荐共用 api5-normal-sinfonlinea.fqnovel.com，官网为 hongguoduanju.com 和 fanqienovel.com，注册为 log-lq.snssdk.com。均未看到匹配的代理链。连接面板是有上限的实时列表，单独看空结果不能证明直连。
3. [两轮网关对照](hongguo-gateway-2026-12-19.csv)只测试本次使用过的 HTTPS 目标。正常 TTL 下四个国内目标均能完成 TLS 证书验证，TCP 建连耗时 5.11～14.59 毫秒。仅把测试套接字的 TTL 设为 1 后，八次均未建连。YouTube 的 Fake-IP 对照在 TTL 为 1 时两次都能建连，分别为 0.41 和 0.42 毫秒。普通连接的耗时列只计 TCP 握手，TLS 验证另计。对照与家庭网关接管 YouTube、转发国内连接相符。
4. 同步核对面板的这一轮，红果 tab 与 cell/change 首字节合计 3664.42 毫秒，响应头报告的 inner 合计 3438 毫秒，占约 94%。番茄两次首字节合计 3077.17 毫秒，inner 合计 2936 毫秒。此处只计这两次请求到首字节，未加游客注册、响应体下载与渲染。这个节点没有报告 origin，CSV 留为短横线。现有证据不足以支持变更 OpenClash 配置。

## 复测

Go 短测通过，相关竞态测试连续三轮通过。Apple 核心三份切片构建成功，Swift 全套 99 项通过，Mac 联网测试额外跑了三次。后续可在本机按下列方法复测，联网探针不写真实账号目录。

```sh
go test -short . ./internal/...
go test -race -short -count=3 -run 'Test(HongguoFirst|HomePreview|ReadSDKBody|DiscoverPreview|FanqieDefaultDirect|OHGTransport)' ./internal/core ./internal/hg ./internal/fq
go test ./internal/hg -run '^$' -bench BenchmarkSDKBody -benchmem -count=3
MYDOUYIN_HG_COLD=1 go test -count=10 -v -run '^TestHongguoColdProbe$' ./internal/core
MYDOUYIN_HG_COLD=1 go test -count=3 -v -run '^TestHongguoPreloadProbe$' ./internal/core
MYDOUYIN_ROUTE=1 go test -count=1 -v -run 'RouteProbe$' ./internal/hg ./internal/fq
HTTP_PROXY=http://127.0.0.1:1 HTTPS_PROXY=http://127.0.0.1:1 NO_PROXY='' MYDOUYIN_ROUTE=1 go test -count=2 -v -run 'RouteProbe$' ./internal/hg ./internal/fq
./scripts/build-apple-core.sh --copy-to apple
swift test --package-path apple/MyDouyinKit
MYDOUYIN_HG_FIRST=1 swift test --package-path apple/MyDouyinKit --filter embeddedBridge
```
