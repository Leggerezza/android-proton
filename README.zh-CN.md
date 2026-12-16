# Proton Node

[English](README.md) | 简体中文

一个非官方的 Android 客户端：把 **Proton VPN 的 Stealth 传输**变成本地的 **SOCKS5** 出口
（`127.0.0.1:1080`），交给 [mihomo / FlClash](https://github.com/chen08209/FlClash) 使用。
它自己不建 VpnService、不建 TUN，路由完全由代理客户端负责。

> 与 Proton AG 无任何关联，未获其背书或支持。你需要自己的 Proton 账号，服务器属于 Proton。

## 为什么做它：要的是规则，不是包名

官方 Android 客户端的分流只能按**包名**。如果你想"这个应用走日本、那个域名直连、流媒体走美国、
公司内网固定走某台"，最后只能维护两套规则体系，而其中一套根本表达不了你要的东西。

Proton Node 把隧道交给 Clash，于是 Clash 能表达的规则都能作用在真实的 Proton 出口上：

- 域名 / 域名后缀 / GEOSITE / GEOIP / IP-CIDR / 进程名 / rule-set；
- 每条规则单独指定代理、代理组、`fallback`、`url-test`、`load-balance`、按延迟选优；
- 脚本规则、规则提供者、按策略自定义 DNS、要不要 TUN 由你决定；
- 同一套规则可以原样用在桌面、路由器和手机上，因为它就是一份 Clash 配置。

一句话：**官方给你一个 VPN，这个给你一个能进自己规则引擎的 Proton 出口。**

### 相比官方客户端多了什么

| 能力 | 官方 Android 客户端 | Proton Node |
|---|---|---|
| 出口形态 | 只能 VpnService + TUN，与其它 VPN/代理应用冲突 | 本地 SOCKS5，与 Clash 的 TUN 和规则共存 |
| Stealth | 闭源，只有开关 | 开源实现：WireGuard over TLS 1.3、uTLS Chrome 指纹、轮换 SNI |
| 传输 | 全自动、不可见 | 显式 **Stealth (TCP)** / **WireGuard (UDP)**，UDP 失败自动回退 |
| 选服 | "智能连接"，黑盒 | **L1 TCP → L2 TLS → L3 握手** 阶梯可见；只有握手成功才算通过，并给出 RTT 与结果时效 |
| 诊断 | 有限日志 | 完整诊断：API 错误（如 `409/2500` 公钥冲突）、SNI、l2/l3 统计、fast-start 决策、入口冷却；可导出真正的 `.log` |
| 配置 | 账号同步 | 本地导出/导入 JSON，带 SHA-256 校验，不含令牌 |
| 体积 | 大，含 Play 服务与遥测 | 一个 APK + Go 核心，无推送、无广告、无统计 |
| 分发 | Google Play | 面向 F-Droid，GPL-3.0，可从源码复现 |

### 代价

1. **不校验 Stealth 入口的 TLS 证书**（Proton 轮换入口证书，客户端用了
   `InsecureSkipVerify`）。官方有完整信任链，这里等于信任"到入口的网络路径"。这是最大的折价。
2. **没有 kill switch、没有泄漏保护、没有分应用 VPN**。不走 SOCKS5 的流量就是直连——
   配合谨慎的 Clash 配置很好用，对普通用户则不安全。
3. **没有 NetShield、端口转发、Secure Core 自动路由、Tor 自动链路**，只有服务器标记和筛选。
4. **单人维护**。Proton 改 API 就得跟（`2500` 公钥冲突已经踩过一次），没有灰度、没有崩溃上报、
   没有客服 SLA。
5. **体积更大**：gomobile 核心让 APK 多出约 10 MB。
6. **需要自己配客户端**：没有"一键保护"，SOCKS 端口要自己接进 Clash（设置里的 FlClash 页会生成配置）。
7. **没有账号体系**：不能注册、不能升级套餐、不能管理设备。

### 没有实现的功能

快速连接向导、服务器地图、NetShield、Kill Switch、分应用代理、Always-on VPN、快捷设置磁贴、
桌面小组件、Android TV / Wear OS、除中英文外的界面语言、应用内更新、推送通知。IPv6 对声明支持的
服务器有效，但没有 NAT64/DNS64 兜底。

## 架构

| 路径 | 作用 |
|---|---|
| `core/proton` | Proton API、SRP 登录、证书签发、服务器模型 |
| `core/stealth` | TLS 上的 TunSafe 帧、uTLS ClientHello、SNI 轮换 |
| `core/tunnel` | wireguard-go + gVisor netstack，Stealth 或原生 WireGuard/UDP |
| `core/socks5` | SOCKS5 CONNECT 服务，失败聚合成日志 |
| `core/protonnode` | 引擎：选服（L1/L2/L3）、重连阶梯、健康检查、扫描、gomobile 契约 |
| `app` | Compose 界面：首页、服务器、扫描、设置（二级页）、日志 |
| `docs/` | 架构、协议说明、各阶段证据 |

数据流：`app → gomobile 引擎 → Stealth/UDP 隧道 → SOCKS5 (127.0.0.1:1080) → Clash`。

## 构建

依赖：JDK 21+、Android SDK 36、Go 1.24+（验证于 1.27.4）、NDK r28+。

```bash
cd core && go test ./... -count=1
gomobile bind -target=android/arm64 -androidapi 26 -o ../app/libs/core.aar ./protonnode
./gradlew :app:assembleDebug
```

模拟器：`gomobile bind -target=android/amd64 ... -o app/libs/core-x86_64.aar`，再
`./gradlew :app:assembleDebug -PemulatorAbi=x86_64`。不要把模拟器用的 AAR 打进正式包。

## 许可证

GPL-3.0-or-later，见 [LICENSE](LICENSE)。

## “To fight spam and abuse, please verify you are human” 这道墙

Proton 的风控是第三方客户端最烦人的部分，这里不粉饰，直接记录。

第三方客户端实际遇到的流程：

1. `POST /auth/info`、`POST /auth/v4` 返回 `422 / code 9001`，带
   `Details.HumanVerificationToken` 与 `HumanVerificationMethods: ["captcha"]`；
2. 客户端要在 WebView 里打开 `https://verify.proton.me`，看到的是：

   > **To fight spam and abuse, please verify you are human.**
   > We're performing final checks on your session. Click Continue to complete one more step.

3. 通过后页面通过 `AndroidInterface` 桥回传 token，而 Proton 重试登录时要的是**两个**头：

   ```
   x-pm-human-verification-token: <token>
   x-pm-human-verification-token-type: captcha
   ```

   只发 token（0.3.1 之前本客户端的做法）会被静默判回 9001——这就是“验证成功了却还是登录失败”。

使用中总结的恶心细节：

- **同一个账号在普通浏览器里登录完全不需要这些**：挑战是冲着客户端来的，不是冲着人来的，
  触发条件是请求指纹 + IP 信誉。
- **每次失败都会进冷却**：`Sign in failed … Try again in 27s/56s`，冷却期间重试只会延长。
- **挑战依赖 hCaptcha 的资源 CDN**：屏蔽 `newassets.hcaptcha.com` 的网络里，页面会显示标题然后
  一直转圈——这就是被误认为“客户端白页”的真正原因。
- **页面成功后重定向到 `ch.protonvpn.android.reproducible`**，也就是 Proton 自家客户端的
  scheme；不拦截这个跳转的第三方客户端什么都收不到，看起来就像坏了。

按成功率排序的绕法：

1. 换手机热点（或任何能解析 `newassets.hcaptcha.com` 的网络）完成一次，会话能用好几天；
2. 等冷却结束再试一次，连续重试只会越陷越深；
3. 先用官方客户端在同一账号上登录一次，再回来重试。

记录这些，是因为这就是非官方客户端的真实处境：Proton 的登录路径是为自家应用设计的，
第三方默认被当作可疑对象。

## 后量子状态（以实测为准，不做假设）

另见 [docs/POST-QUANTUM.md](docs/POST-QUANTUM.md) 与 [docs/SECURITY-NOTES.md](docs/SECURITY-NOTES.md)（Proton 官方客户端在证书固定、会话刷新、入口信任模型上的做法对照）。

下面每个结论都对应一次实测，探针在 `core/cmd/pqprobe`：

```
core/cmd/pqprobe -entries 156.146.54.81:443 -snis www.microsoft.com
   156.146.54.81:443 ... group=X25519 (classical)
core/cmd/pqprobe -entries api.protonmail.ch:443 -snis api.protonmail.ch
   api.protonmail.ch:443 ... group=X25519MLKEM768 (PQ hybrid)
```

| 面 | 实际协商的组 | 谁决定 |
|---|---|---|
| **Proton API**（`api.protonmail.ch`） | **X25519MLKEM768（后量子混合）** | 客户端优先提供；严格证书校验 + SPKI 固定 |
| **Stealth 入口**（到 VPN 服务器的 TLS 1.3） | **X25519MLKEM768**（2026-12-16 复测；此前为经典 X25519） | Proton 已升级终止节点 |
| **WireGuard**（UDP 与 Stealth 载荷） | X25519（Noise IK） | **服务端**：不存在后量子的 WireGuard；PSK 由 Proton 配置决定 |

客户端做了什么：

- API 传输固定 `CurvePreferences{X25519MLKEM768, X25519, P256}`——控制面今天就是后量子，
  服务器不支持时干净回退；
- Stealth 握手用 uTLS 的 Chrome 指纹，其 `supported_groups` 已包含 `X25519MLKEM768` 并发送混合
  key share，是**服务端**选了经典组；
- **不静默降级**：上述结果都会进日志：
  ```
  pq: api negotiated X25519MLKEM768 (PQ hybrid)
  pq: entry 84.17.63.17 negotiates X25519 (classical) (server offers no hybrid group; client still offers X25519MLKEM768)
  ```
  入口那一行来自旁路探针（uTLS 不暴露协商组），真实连接仍保持 Chrome 指纹。

没做的，以及原因：

- **隧道本身的后量子**无法只靠客户端实现：WireGuard 的 Noise IK 固定 X25519，Stealth 的 TLS
  终止组由 Proton 选择；
- **不改 PSK**：WireGuard 预共享密钥属于 Proton 的服务端配置；
- **不自行发明密码学**：ML-KEM 来自 Go 标准库的 TLS 1.3 混合组。
