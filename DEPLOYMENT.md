# 新机器部署与启动手册

> 适用对象：本 fork（`custom` 分支）的测试机、生产机和灾备机。
>
> 本文是**启动参数、目录挂载、端口和启动顺序的唯一清单**。以后只要修改
> `deploy/docker-compose.yml`、`deploy/compose.*.yml`、`deploy/.env.example`、
> `DEPLOYMENT.md` 相关的启动参数或挂载，必须同一个提交里同步更新本文。
>
> 日常改代码上线流程见 [CUSTOM-WORKFLOW.md](CUSTOM-WORKFLOW.md)；上游安装器的
> 完整说明见 [deploy/README.md](deploy/README.md)。本文讲的是**一台新机器从零启动**。

---

## 1. 先看结论

本 fork 的生产/测试拓扑：

```text
Ubuntu 24.04
  └── /opt/aicc                 源码和 deploy 目录（git clone）
       └── deploy/.env          主机配置和密钥（root 0600，不进 git）
            ├── PostgreSQL 18   命名卷 aicc_postgres-data
            ├── aicc            Go 应用 + 内嵌 Web，host 网络
            ├── freeswitch       主交换机，host 网络，内部 5072 / 外部 5080
            └── lua-role         一次性初始化数据库角色

  /data/aicc/alert-prompts       升级提醒提示音，host 本地目录
       └── 升级提醒 FS 只读挂载；aicc 容器读写挂载
```

启动后：

| 项目 | 默认值 | 用途 |
|---|---|---|
| Web | `http://<主机IP>:8080` | 管理/坐席界面、REST API、SSE |
| 内部 SIP | `5072/udp+tcp` | 内部分机、PBX、软电话注册和呼叫 |
| 外部 SIP | `5080/udp+tcp` | 运营商中继、外部平台呼入/呼出 |
| SIP WebSocket | `5066/tcp` | 浏览器话机的明文 SIP 信令通道 |
| SIP WSS | `7443/tcp` | 浏览器话机的 TLS SIP 信令通道 |
| ESL | `127.0.0.1:18021` | AICC 控制 FreeSWITCH 的事件/命令通道 |
| PostgreSQL | `127.0.0.1:15432` | 应用和 FreeSWITCH 使用的数据库 |
| 主 FS RTP | `20000-25999/udp` | FreeSWITCH 的语音媒体 |
| Bot RTP | `26000-29999/udp` | AI Bot 的语音媒体 |
| Bot SIP | `6060/tcp` | FreeSWITCH 连接 AI Bot 的 SIP 通道 |
| 升级提醒 FS | 与主 FS 相同 | 同一时间只能运行一个交换机 |

### 1.1 每个端口具体做什么

| 端口 | 协议 | 谁使用 | 说明 | 是否应对公网开放 |
|---|---|---|---|---|
| `8080` | TCP | 浏览器、运维、集成系统 | Web 页面、REST API、SSE 事件流 | 通过 HTTPS 反向代理/防火墙开放 |
| `5072` | UDP/TCP | 内部 SIP 话机、PBX、软电话 | FreeSWITCH internal profile；本 fork 用它替代 5060，避开边缘 SIP ALG | 内网；如需外部话机，由边缘 SBC 映射 |
| `5080` | UDP/TCP | 运营商中继、外部平台 | FreeSWITCH external profile；外部呼叫进出 | 仅对运营商/SBC 开放 |
| `5066` | TCP | 浏览器话机扩展 | `ws://` SIP over WebSocket；只传 SIP 信令，不传语音 | 页面为 HTTP 时使用；不建议裸露公网 |
| `7443` | TCP | 浏览器话机扩展 | `wss://` SIP over WebSocket + TLS；HTTPS 页面必须用它 | 使用 HTTPS 话机时开放，需可信证书 |
| `20000-25999` | UDP | FreeSWITCH 与 SIP 对端 | 主交换机 RTP/RTCP 媒体端口 | 对需要通话的 SIP 对端开放 |
| `26000-29999` | UDP | AICC Bot 与 FreeSWITCH | AI 语音链路的 RTP/RTCP 媒体端口 | 仅交换机所在主机/内网访问 |
| `6060` | TCP | FreeSWITCH → AICC Bot | Bot 内置 SIP UAS；`aicc_bot` gateway 的目标 | 仅内网/本机访问 |
| `18021` | TCP | AICC 应用、`fs_cli` | FreeSWITCH ESL；发送命令、订阅呼叫事件 | **只允许 loopback，绝不能公网开放** |
| `15432` | TCP | AICC、`lua-role`、运维 | PostgreSQL；宿主机映射到容器 5432 | **只允许 loopback** |
| `9090` | TCP | 监控脚本、`aicc doctor` | 应用 metrics、`/healthz`、`/readyz` | **只允许 loopback** |
| `8090` | TCP | FreeSWITCH 音频流接入 | 转写/音频流 ingest | **只允许 loopback** |

> 5072 是本 fork 的派生交换机端口，不是 FreeSWITCH 默认的 5060。新机器必须使用
> 派生镜像 `aicc-freeswitch:5072`，否则公网 SIP ALG 会改坏媒体。

> `5066`/`7443` 只承载浏览器话机的 SIP 信令。语音仍走 WebRTC 的 RTP/DTLS-SRTP，
> 不要把它们当成媒体端口。

> `18021` 是控制通道，不是 SIP，也不是 HTTP。它能执行 FreeSWITCH 命令，
> 只能绑定在 `127.0.0.1`。

---

## 2. 新机器准备

### 2.1 操作系统和软件

已验证环境：

```text
Ubuntu 24.04 LTS
Docker Engine 24+
Docker Compose 2.24.4+
```

资源建议不低于单机演示安装的要求：

```text
4 vCPU
4 GiB 内存
20 GiB 以上可用磁盘
```

安装 Docker 后确认：

```bash
docker --version
docker compose version
```

### 2.2 主机地址和网络

需要准备两个地址：

| 变量 | 含义 | 例子 |
|---|---|---|
| `FS_EXTERNAL_IP` | 话机/运营商实际访问的地址；写入 SDP 和 Contact，不能是随便一个 NAT 公网地址 | `10.1.91.58` |
| `FS_LOCAL_IP` | Linux 主机 LAN 地址；交换机绑定 SIP/RTP 和访问 Bot 使用 | `10.1.91.58` |

要求：

```text
FS_EXTERNAL_IP 必须是本机地址，或本机 SBC 的 loopback 地址
FS_LOCAL_IP 必须是本机 LAN 地址，不能是 127.0.0.1
```

不要把公网 NAT 地址直接填给交换机；公网侧由边缘机/SBC 做映射。

### 2.3 目录和权限

创建升级提醒提示音目录。AICC 镜像使用 `nonroot` 用户，UID 是 `65532`；提醒 FS
只读该目录，需要 `freeswitch` 用户可读：

```bash
sudo install -d -m 755 /data/aicc /data/aicc/alert-prompts
sudo chown 65532:65532 /data/aicc /data/aicc/alert-prompts
```

如果需要默认提示音，可从仓库复制：

```bash
cd /opt/aicc
sudo cp deploy/upgrade-alert/sounds/upgrade-alert.wav \
  /data/aicc/alert-prompts/default.wav
sudo chmod 644 /data/aicc/alert-prompts/default.wav
```

如果没有 `default.wav`，提醒 FS 会使用镜像内的系统兜底提示音。

> 目录如果被 Docker 以 root 身份自动创建，AICC 的 nonroot 用户无法上传提示音；
> 新机器务必先执行上面的 `install -d` 和 `chown`。

### 2.4 防火墙/端口

按暴露范围划分：

#### 公网/边缘开放

```text
8080/tcp          Web/API（建议放在 HTTPS 反向代理后）
5080/udp+tcp      外部 SIP，只对运营商/SBC
20000-25999/udp   主 FS 媒体，对 SIP 对端
7443/tcp          WSS，仅在浏览器话机通过 HTTPS 访问时需要
```

#### 内网开放

```text
5072/udp+tcp      内部 SIP
5066/tcp          浏览器明文 WebSocket（页面为 HTTP 时）
6060/tcp          AICC Bot SIP，仅交换机所在主机
26000-29999/udp   AICC Bot RTP，仅交换机所在主机
```

#### 只允许本机（loopback）

```text
15432/tcp   PostgreSQL
18021/tcp   FreeSWITCH ESL
9090/tcp    应用 metrics / health / ready
8090/tcp    音频流接入
```

生产环境如需公网访问 SIP，应由边缘 SBC/防火墙映射 `5072`（本 fork 的内部端口）
或 `5080`（外部中继端口），不要再映射 5060。

---

## 3. 目录、挂载和镜像

### 3.1 宿主机目录

```text
/opt/aicc/                         源码（custom 分支）
/opt/aicc/deploy/.env              主机配置和密钥，root 0600，不进 git
/opt/aicc/deploy/flows/            业务话术留档（可选，不参与启动）
/opt/aicc/deploy/backups/          手工/升级备份
/data/aicc/alert-prompts/          升级提醒提示音（host 本地）
```

Docker 命名卷：

```text
aicc_postgres-data   PostgreSQL 数据
aicc_recordings      FreeSWITCH 录音（应用只读）
aicc_fs-db           FreeSWITCH 自身数据库
aicc_fs-log          FreeSWITCH 日志
aicc_app-logs        应用日志
```

> 卷名前缀取决于 Compose 项目名；默认项目名是 `aicc`。

### 3.2 谁挂载了什么

#### aicc 容器

| 宿主机 | 容器内 | 模式 | 用途 |
|---|---|---|---|
| `aicc_recordings` | `/recordings` | ro | 应用读取交换机录音 |
| `aicc_app-logs` | `/var/log/aicc` | rw | 应用文件日志 |
| `/data/aicc/alert-prompts` | `/var/lib/aicc/alert-prompts` | rw | Web 管理升级提醒提示音 |
| `../freeswitch/conf/dialplan` | `/etc/aicc/dialplan` | ro | SIP 页面展示交换机拨号方案 |
| `./freeswitch/dialplan` | `/etc/aicc/dialplan-site/aicc` | ro | 站点自有拨号方案 |

应用额外加入 `freeswitch` 组（GID 999），以便读取录音目录。

#### freeswitch 容器

| 宿主机 | 容器内 | 模式 | 用途 |
|---|---|---|---|
| `aicc_recordings` | `/usr/local/freeswitch/recordings` | rw | 写入录音 |
| `aicc_fs-db` | `/usr/local/freeswitch/db` | rw | 交换机数据库 |
| `aicc_fs-log` | `/usr/local/freeswitch/log` | rw | 交换机日志 |
| `./freeswitch/dialplan` | `.../conf/dialplan/aicc` | ro | 站点拨号方案 |
| `./freeswitch/directory` | `.../conf/directory/default` | ro | 站点目录 |

#### postgres 容器

| 宿主机 | 容器内 | 模式 | 用途 |
|---|---|---|---|
| `aicc_postgres-data` | `/var/lib/postgresql` | rw | 数据目录 |
| `./postgres/initdb` | `/docker-entrypoint-initdb.d` | ro | 首次初始化 `aicc_fs` |

#### 升级提醒 FS

| 宿主机 | 容器内 | 模式 | 用途 |
|---|---|---|---|
| `/data/aicc/alert-prompts` | `/usr/local/freeswitch/sounds/aicc-prompts` | ro | 按被叫号码播放提示音 |

### 3.3 镜像

| 镜像 | 用途 | 来源 |
|---|---|---|
| `aicc:local` | 应用 + Web | 本机 `/opt/aicc` 构建 |
| `aicc-freeswitch:5072` | 主交换机 | `deploy/freeswitch-5072/Dockerfile` 构建 |
| `aicc-freeswitch:upgrade-alert` | 升级提醒交换机 | `deploy/upgrade-alert/build.sh` 构建 |
| `postgres:18` | 数据库 | Docker Hub |

#### 构建 5072 交换机镜像

```bash
cd /opt/aicc
docker build \
  -f deploy/freeswitch-5072/Dockerfile \
  -t aicc-freeswitch:5072 \
  freeswitch
```

该镜像会把 `freeswitch/conf/sip_profiles/external.xml` 覆盖进基础镜像，
其中 external profile 的 `aggressive-nat-detection` 为开启状态。它是构建期
配置，不是 bind mount；修改后必须重新构建并重建 `freeswitch` 容器才生效。

#### 构建升级提醒镜像

```bash
cd /opt/aicc/deploy
FS_ALERT_BASE_IMAGE=aicc-freeswitch:5072 \
  ./upgrade-alert/build.sh
```

升级提醒镜像已加载 `mod_lua`，否则新的按号码提示音脚本不会执行。

---

## 4. 配置文件

### 4.1 两个 `.env` 不要混淆

| 文件 | 用途 |
|---|---|
| `/opt/aicc/deploy/.env` | Compose 启动参数：地址、密码、镜像、端口、provider key、seed |
| `/opt/aicc/.env.example` | 应用全部 `AICC_*` 配置的登记表，仅作参考 |

新机器从模板创建：

```bash
cd /opt/aicc/deploy
cp .env.example .env
chmod 600 .env
```

不要提交 `.env`。

### 4.2 `deploy/.env` 必填/常用项

地图工具（流程中的 `kind: "amap"`）使用高德 Web 服务 Key。若工具配置
`keySecret: "AMAP_KEY"`，在本机 `deploy/.env` 设置
`AICC_TOOL_SECRET_AMAP_KEY`，并将 `restapi.amap.com` 加入
`AICC_TOOL_ALLOWED_HOSTS`（保留已有主机）。Compose 已通过 `env_file` 透传，
修改后仅重建应用容器即可。Key 不写入流程 JSON。各酒店在工具的 `amap`
对象中分别维护 `hotelName`、`city` 和 GCJ-02 `location`；无需数据库迁移。
同一工具支持 `NEARBY`、`PLACE`、`ROUTE`，路线支持 `TRANSIT`、`DRIVING`、
`WALKING`。起终点可用地名、`HOTEL` 或上次返回的 `POI:<id>`；多候选结果
需由住客确认，查询失败不推断线路。结果只保留最多两个路线摘要，
`distanceType` 区分直线和路线距离；预计耗时、票价及运营情况以出行时为准。

| 变量 | 必填 | 说明 |
|---|---|---|
| `FS_EXTERNAL_IP` | 是 | 话机访问的地址；写入 SDP/Contact |
| `FS_LOCAL_IP` | Linux 是 | 本机 LAN 地址 |
| `COMPOSE_FILE` | Linux 是 | `docker-compose.yml:compose.linux.yml` |
| `POSTGRES_PASSWORD` | 是 | PostgreSQL 密码 |
| `LUA_PASSWORD` | 是 | `aicc_lua` 数据库角色密码 |
| `ESL_PASSWORD` | 是 | ESL 密码 |
| `AICC_SEED_PASSWORD` | 演示/初始化是 | 演示账号和分机初始密码 |
| `AICC_PROVIDER` | 按部署 | `qwen` / `openai` / `grok` / `gateway` / `doubao` |
| `ALIYUN_API_KEY` 等 | 按 provider | 对应 provider key |
| `AICC_FS_IMAGE` | 本 fork 是 | 设为 `aicc-freeswitch:5072` |
| `AICC_SEED` | 生产建议空 | 空值表示不导入演示数据；不设置时 compose 默认 demo |
| `AICC_OUTBOUND_ENDPOINT` | 外呼是 | 如 `sofia/gateway/pstn_gateway/%s` |
| `RTP_START` / `RTP_END` | 可选 | 主交换机 RTP 范围，默认 20000-25999 |
| `HTTP_PORT` | 可选 | 默认 8080 |
| `SIP_BIND` | 可选 | 默认 `0.0.0.0` |
| `AICC_IMAGE` | 可选 | 用已发布应用镜像时设置；否则本机构建 |
| `GOPROXY` / `NPM_REGISTRY` / `BASE_IMAGE` | 可选 | 国内构建镜像 |

Linux 最小配置示例（值需替换）：

```dotenv
COMPOSE_FILE=docker-compose.yml:compose.linux.yml
FS_EXTERNAL_IP=10.1.91.58
FS_LOCAL_IP=10.1.91.58
SWITCH_DOMAIN=10.1.91.58
POSTGRES_PASSWORD=change-me
LUA_PASSWORD=change-me
ESL_PASSWORD=change-me
AICC_SEED_PASSWORD=change-me
AICC_PROVIDER=qwen
ALIYUN_API_KEY=...
AICC_FS_IMAGE=aicc-freeswitch:5072
AICC_SEED=
```

注意：

- `.env` 没有行内注释语法，`=` 后面全部是值。
- `.env` 权限 600；Linux 上 `docker compose` 需要 `sudo` 读取。
- `AICC_SEED` 不设置时是 demo；要空数据必须显式写 `AICC_SEED=`。
- provider key 属于 `deploy/.env`，不要只 export 到 shell。

Work order sync has no switch and starts with the server. `AICC_RCLAW_BASE_URL` is required and must be the complete HTTPS URL of the environment's hotel chat endpoint; the server does not start without it. Production uses `https://airouter.ymtcloud.com/hotelAi/dify/hotel/v2/chat-messages` and the test environment uses `https://jjstest.gzlex.com:20002/api/chat-messages`. Every other request value is fixed in the code: agent, user ID, channel, role, source and the dispatch instruction. The endpoint has no authentication and its certificate is verified, so a private CA must be in the server's trust store.

The admin work-order Tasks button reads the hotel task platform's `/task/list` endpoint, derived from the same base URL by replacing `/chat-messages` with `/task/list`. That endpoint requires the deployment's `AICC_RCLAW_TASK_TOKEN`, sent as `Authorization: Bearer`. The token is never logged; without it the task lookup fails without making a request.

Callback reconciliation and work-order reconstruction use the text model from the first enabled qwen account in `model_accounts`: its `endpoint` (a `wss://<host>/api-ws/v1/realtime` URL) becomes the same host's `https://<host>/compatible-mode/v1` Chat Completions base, with the API key from that account and the model fixed to `deepseek-v4.1-flash`. An account with an empty endpoint uses the Qwen default realtime endpoint before the same conversion. `AICC_TEXT_LLM_ENDPOINT`, `AICC_TEXT_LLM_MODEL` and `AICC_TEXT_LLM_TIMEOUT` describe the wrap-up draft only.

The worker sends one request per finished call that has reconciled callbacks and belongs to a hotel, and logs one result per attempt. The room number is the caller's number, so only inbound calls from a room phone are sent; the hotel switch must publish the room extension as ANI, and a call this platform placed is skipped with `NO_ROOM`. A reply that names at least one task with status `created` is `SUCCEEDED` and logs the task numbers and the conversation id. A reply that names no such task is `FAILED` (`TASK_NOT_CREATED`) when it names tasks in another state and `UNKNOWN` otherwise; a transport error, timeout, HTTP error or broken stream is also `UNKNOWN`. `UNKNOWN` is never retried, because the tasks may already exist: check the hotel's task system. A `SUCCEEDED` result whose task count differs from the number of requests in the message is logged as a warning and is not repaired. The endpoint's answer carries no assignee, so AICC does not verify executors. The queue is in memory and is discarded on restart.

### Keenon hotel delivery

Create a hotel under **Hotel delivery settings** with the same platform ID as the bot flow. Each hotel uses a dedicated Keenon application. Authorize the store and AICC's outbound IP in Keenon, then select the store, scene and front desk pickup point in AICC. The client uses Keenon's mainland China API. Room names must match point names exactly, including leading zeroes. Room numbers come only from inbound calls: the hotel switch's ANI is the room extension. An outbound call has no room number and is skipped with `NO_ROOM`.

Only a call with a `DELIVERY` work order is queued for Keenon delivery. Its room and remark come from the `DELIVERY` work orders, not from every callback or from the other categories; a call with no `DELIVERY` work order is skipped with no delivery order sent. There is no extra model review of whether the work order is a delivery.

Set the HTTPS callback URL shown in the hotel editor on the Keenon application's remote order status subscription. Route `POST /api/v1/webhooks/keenon/hotels/{hotelId}` to AICC. The callback is not signed: Keenon's interface document V2.2.0 defines no signature, nonce or timestamp for the callbacks it pushes, and the endpoint no longer requires them, so the hotel id in the URL is the only selector. Treat the URL as a credential: it is the whole of the callback's authentication. Every push is written to the log in full before it is judged (`送物机器人 callback received`), a push whose exact bytes were already recorded changes nothing, and an order number that arrives as a bare number or inside a `data` envelope is accepted. Use a W-series device running hotel app v1.12.0 or later to verify point IDs, order ID correlation and a complete delivery before enabling additional hotels. Keenon's document also does not define the acknowledgment body or any retry, so a rejected push is not re-sent by the vendor: search `送物机器人` in the logs when an order stops advancing.

Hotel delivery starts disabled. The hotel editor displays the plaintext client secret to callers with `config:write`. Enabling delivery verifies the Keenon credentials, authorized store, scene and pickup point. The delivery worker reads completed reconciliation jobs independently of the RClaw worker and only considers calls that ended during the hotel's current enabled period. Disabling delivery stops orders before submission. Signed callbacks continue to update submitted orders. An order marked **Needs verification** may have been accepted by Keenon. Check the vendor console before arranging another delivery.

### 4.3 启动参数分组

| 组 | 主要变量 |
|---|---|
| 地址/域名 | `FS_EXTERNAL_IP`、`FS_LOCAL_IP`、`SWITCH_DOMAIN`、`SIP_DOMAIN`、`SIP_WSS_URL` |
| HTTP/SIP 端口 | `HTTP_BIND`、`HTTP_PORT`、`SIP_BIND` |
| RTP | `RTP_START`、`RTP_END`、`AICC_BOT_RTP_PORT_LOW`、`AICC_BOT_RTP_PORT_HIGH` |
| 数据库/密钥 | `POSTGRES_PASSWORD`、`LUA_PASSWORD`、`ESL_PASSWORD`、`AICC_SEED_PASSWORD` |
| AI | `AICC_PROVIDER`、`AICC_PROVIDER_ENDPOINT`、`AICC_PROVIDER_MODEL`、provider key |
| 录音 | `AICC_RECORDING_BACKEND`、`AICC_S3_*`、`AICC_RECORDING_DIR` |
| 外呼 | `AICC_OUTBOUND_ENDPOINT`、`AICC_OUTBOUND_DIAL_FORM` |
| 日志/链路看板 | `AICC_LOG_DIR`、`AICC_CALL_CHAIN_ENABLED`、`AICC_CALL_CHAIN_LOOKBACK`、`AICC_CALL_CHAIN_INTERVAL`、`AICC_CALL_TRACE_URL` |
| 升级提醒 | `/data/aicc/alert-prompts`（不是环境变量） |
| 演示数据 | `AICC_SEED` |

通话链路看板由独立的后台导入器维护：它读取 `AICC_LOG_DIR` 下的 AICC JSON 日志，以及数据库中的 CDR 和队列事件，写入 `call_chain_*` 表；不接入呼叫路径，也不需要新增端口或挂载。默认开启，首次回看 168 小时，之后每 30 秒增量导入；设为 `AICC_CALL_CHAIN_ENABLED=false` 可停止导入但保留已导入数据。`AICC_LOG_DIR` 为空时仍会导入 CDR 和队列事实。

通话链路详情里的“所有链路端口”是可选面板：它通过 `AICC_CALL_TRACE_URL` 读取现有独立日志查看器的 `/call-trace`，显示保留的 SIP 报文和 FreeSWITCH 的 `AUDIO RTP` 端点（端口、方向、编解码），不新增 RTP 包统计，也不会把原始报文写入 `call_chain_*` 表。未配置或查看器不可用时，该面板显示警告，详情页其余数据不受影响；生产/测试部署把该地址设为查看器的回环代理 `http://127.0.0.1:9081`。

完整应用配置见 [.env.example](.env.example)；Compose 启动配置见
[deploy/.env.example](deploy/.env.example)。

---

## 5. 首次启动

以下步骤适用于**当前 fork 从源码部署**。如果使用上游发布包/一键安装器，见
[deploy/README.md](deploy/README.md)，但本 fork 的 5072 和升级提醒改造需要
按本文补齐。

### 5.1 拉代码

```bash
sudo mkdir -p /opt/aicc
sudo chown "$USER":"$USER" /opt/aicc
git clone git@github.com:Endless-zby/ai-native-callcenter.git /opt/aicc
cd /opt/aicc
git checkout custom
git log --oneline -1
```

生产机只负责构建，不在生产机改源码；流程见 `CUSTOM-WORKFLOW.md`。

### 5.2 创建并填写 `.env`

```bash
cd /opt/aicc/deploy
cp .env.example .env
chmod 600 .env
$EDITOR .env
```

至少填写：

```text
COMPOSE_FILE
FS_EXTERNAL_IP
FS_LOCAL_IP
POSTGRES_PASSWORD
LUA_PASSWORD
ESL_PASSWORD
AICC_SEED_PASSWORD
AICC_PROVIDER + 对应 key
AICC_FS_IMAGE=aicc-freeswitch:5072
```

生产环境建议：

```dotenv
AICC_SEED=
```

### 5.3 构建交换机镜像

```bash
cd /opt/aicc
docker build \
  -f deploy/freeswitch-5072/Dockerfile \
  -t aicc-freeswitch:5072 \
  freeswitch
```

### 5.4 创建提示音目录

```bash
sudo install -d -m 755 /data/aicc /data/aicc/alert-prompts
sudo chown 65532:65532 /data/aicc /data/aicc/alert-prompts
```

可选默认提示音：

```bash
cd /opt/aicc
sudo cp deploy/upgrade-alert/sounds/upgrade-alert.wav \
  /data/aicc/alert-prompts/default.wav
sudo chmod 644 /data/aicc/alert-prompts/default.wav
```

### 5.5 启动 Compose

```bash
cd /opt/aicc/deploy

# 先检查配置展开是否正确
sudo docker compose config >/dev/null

# 构建并启动应用、数据库、交换机
sudo docker compose up -d --build
```

如果 `.env` 没有 `COMPOSE_FILE`，显式指定：

```bash
sudo docker compose \
  -f docker-compose.yml \
  -f compose.linux.yml \
  up -d --build
```

首次启动会：

```text
PostgreSQL 初始化
→ lua-role 创建 aicc_lua 角色
→ 应用执行数据库迁移并 seed
→ FreeSWITCH 启动并读取数据库目录
```

### 5.6 等待并检查

```bash
cd /opt/aicc/deploy

sudo docker compose ps
sudo docker compose logs --tail=100 aicc
curl -fsS http://127.0.0.1:8080/healthz
curl -fsS http://127.0.0.1:8080/readyz
```

建议执行：

```bash
HOST_IP=$(hostname -I | awk '{print $1}')
sudo docker compose exec -T aicc aicc doctor \
  --host-addrs "${HOST_IP},127.0.0.1" --wait 60s
```

`aicc doctor` 中：

```text
FAIL -> 必须处理
WARN -> 记录并确认是否符合部署预期
```

外呼中继未配置时，`outbound_endpoint` 是 WARN，不是启动失败。

### 5.7 首次登录

如果使用 demo：

```bash
sudo grep AICC_SEED_PASSWORD /opt/aicc/deploy/.env
```

登录：

```text
http://<主机IP>:8080
```

账号：

```text
admin
```

如果 `AICC_SEED=` 为空，创建第一个管理员：

```bash
cd /opt/aicc/deploy
sudo docker compose exec -T aicc aicc useradd \
  -username admin \
  -password '替换成强密码' \
  -role ADMIN
```

---

## 6. 升级提醒 FS

升级提醒 FS 和主 FS 共用 5072/5080，**不能同时运行**。

### 6.1 构建

```bash
cd /opt/aicc/deploy
FS_ALERT_BASE_IMAGE=aicc-freeswitch:5072 \
  ./upgrade-alert/build.sh
```

### 6.2 提示音目录

Web 管理路径：

```text
系统 → 升级提醒
```

实际文件：

```text
/data/aicc/alert-prompts/
  default.wav
  8888.wav
  95001.wav
```

选择顺序：

```text
<被叫号码>.wav
→ default.wav
→ 镜像内系统兜底
```

限制：

```text
WAV
单声道
16-bit PCM
8 kHz / 16 kHz / 24 kHz
最大 16 MiB
```

提示音更新后下一通电话生效，不需要重启。

### 6.3 切换

```bash
aicc -update    # 停主 FS，启提醒 FS
aicc -main      # 停提醒 FS，启主 FS
```

如果新机器还没有安装宿主机的 `aicc` 命令，可以直接执行底层脚本：

```bash
cd /opt/aicc/deploy
./upgrade-alert/to-alert.sh
./upgrade-alert/to-main.sh
```

切换前确认：

```bash
cd /opt/aicc/deploy
sudo docker compose ps
```

切换后确认：

```bash
ss -lntup | grep -E ':(5072|5080)\b'
```

提醒 FS 期间：

```text
没有 CDR
没有录音
没有队列
没有 Webhook
```

升级窗口和短信监听细节见
[deploy/upgrade-alert/README.md](deploy/upgrade-alert/README.md) 与
[docs/fs-upgrade-failover.md](docs/fs-upgrade-failover.md)。

---

## 7. 日常启动/停止/更新

### 7.1 启动/停止

```bash
cd /opt/aicc/deploy

sudo docker compose up -d
sudo docker compose stop
sudo docker compose down
```

`down` 不删除命名卷；只有 `down -v` 才会删除数据，生产环境不要随手执行。

### 7.2 只看应用

```bash
sudo docker compose up -d --force-recreate aicc
sudo docker compose logs -f --tail=100 aicc
```

修改 `.env` 后：

```bash
sudo docker compose up -d --force-recreate aicc
```

### 7.3 只看交换机

```bash
sudo docker compose up -d --force-recreate freeswitch
```

修改交换机镜像、Lua、拨号方案后重建交换机；应用不需要跟着重启。

### 7.4 备份

数据库：

```bash
cd /opt/aicc/deploy
sudo docker compose exec -T postgres \
  pg_dump -U aicc aicc > /opt/aicc/deploy/backups/aicc-$(date +%F-%H%M).sql
```

提示音：

```bash
sudo tar czf /opt/aicc/deploy/backups/alert-prompts-$(date +%F).tgz \
  -C /data/aicc alert-prompts
```

录音/交换机数据/应用日志都在 Docker 命名卷中，按需做卷级备份。

### 7.5 查看状态

```bash
cd /opt/aicc/deploy
sudo docker compose ps
sudo docker compose logs --tail=100 aicc
sudo docker compose logs --tail=100 freeswitch
curl -fsS http://127.0.0.1:8080/healthz
```

FS 内部状态：

```bash
sudo docker compose exec -T freeswitch \
  fs_cli -P 18021 -p "$(sudo grep '^ESL_PASSWORD=' .env | cut -d= -f2-)" \
  -x "sofia status"
```

---

## 8. 常见启动问题

| 现象 | 优先检查 |
|---|---|
| `FS_EXTERNAL_IP` 未设置 | 填 `deploy/.env`；该值必须是本机可达地址 |
| 应用起来但话机注册失败 | 交换机是否使用 5072 镜像；`SIP_BIND`/防火墙 |
| 电话有注册但无声 | `FS_EXTERNAL_IP`、RTP 端口、边缘 SBC/ALG |
| Web 打开但提示无权限 | 是否创建了管理员；`AICC_SEED` 是否为空 |
| 升级提醒上传失败 | `/data/aicc/alert-prompts` 是否存在且属主 65532 |
| 升级提醒没有声音 | 检查 `default.wav`、WAV 格式、提醒 FS 是否启动 |
| 主 FS 和提醒 FS 都起不来 | 两者共用 5072/5080，只能运行一个 |
| `aicc doctor` 报 `SWITCH_DOWN` | 看 FS 容器和 ESL；确认 5072/5080 已被正确容器绑定 |
| 数据库连不上 | `.env` 密码、PostgreSQL 容器、`PG_HOST_PORT` |
| 构建拉取失败 | 配置 `GOPROXY`、`NPM_REGISTRY`、`BASE_IMAGE` 和 Docker mirror |

---

## 9. 一键安装器说明

上游发布包可以使用：

```bash
curl -fsSL https://github.com/rasonyang/ai-native-callcenter/releases/latest/download/install.sh | sudo sh
```

安装器会：

```text
检查 Docker/Compose/端口/主机地址
生成 .env 和随机密码
拉取发布镜像
启动并执行 aicc doctor
```

但本 fork 的特殊启动项必须按本文处理：

```text
5072 派生交换机镜像
/data/aicc/alert-prompts 目录和权限
升级提醒镜像和挂载
自定义 provider/中继
```

因此新机器推荐使用本文的源码安装步骤；一键安装器用于标准上游部署时，
要再按第 3、5、6 节补齐挂载和镜像。

---

## 10. 文档维护规则

以下任何一项变更，必须在**同一个提交**更新本文：

```text
Compose service
启动命令
端口
环境变量/默认值
镜像名称或构建方式
volume/bind mount
宿主机目录结构
数据目录权限
启动依赖顺序
升级提醒挂载/切换方式
```

提交前检查：

```text
[ ] 新增/删除的挂载已更新第 3.2 节
[ ] 新增/删除的端口已更新第 1 节和第 2.4 节
[ ] 新增/删除的环境变量已更新第 4.2/4.3 节
[ ] 启动命令变化已更新第 5 节
[ ] 升级/提醒相关变化已更新第 6 节
[ ] 故障排查项已更新第 8 节
[ ] 本文“最后更新”日期已更新
```

最后更新：2026-12-09
