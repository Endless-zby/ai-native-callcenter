# 项目目录结构

> 本文按**目录**说明当前 fork 的代码、文档、部署和工具布局。
> 源码文件不逐文件展开；每个目录列出职责和关键入口。新增、删除或移动目录时，
> 同一个提交里同步更新本文。

## 总览

```text
ai-native-callcenter/
├── README.md / README.zh-CN.md          项目介绍
├── DEPLOYMENT.md                        新机器部署与启动手册
├── PROJECT_STRUCTURE.md                 本文：目录结构
├── CUSTOM-DEPLOY.md                     本 fork 生产环境与分支约定
├── CUSTOM-WORKFLOW.md                   本 fork 开发/上线流程
├── AGENTS.md / CLAUDE.md                Agent 开发规约
├── CONTRIBUTING.md                      贡献规范
├── CHANGELOG.md                         变更记录
├── LICENSE / NOTICE                     Apache-2.0
├── Makefile                             常用构建/测试/Compose 命令
├── Dockerfile                           应用镜像（Go + 内嵌 Web）
├── go.mod / go.sum                      Go 依赖
├── oapi-codegen.yaml                    OpenAPI Go 代码生成配置
├── sqlc.yaml                            sqlc 生成配置
├── redocly.yaml                         OpenAPI lint 配置
├── .env.example                         应用全部 AICC_* 配置登记表
│
├── .github/
│   └── workflows/                       CI、API、E2E、镜像、安装器、发布
│
├── cmd/                                 可执行程序入口
│   ├── aicc/                            主服务 + CLI
│   ├── aicc-calleesim/                  独立被叫模拟器
│   ├── aicc-e2e/                        E2E 测试入口
│   ├── aicc-loadgen/                    压测入口
│   ├── aicc-mockbackend/                模拟业务 HTTP 后端
│   └── aicc-mockprovider/               模拟语音 provider
│
├── internal/                            Go 后端业务代码
│
├── web/                                 React 管理/坐席前端
│
├── freeswitch/                          FreeSWITCH 交换机镜像与配置
│
├── deploy/                              部署、编排、生产工具
│
├── docs/                                设计、协议、运维文档
│
├── scripts/                             生成、发布、部署、测试脚本
│
└── tools/
    └── log-viewer/                      独立日志查看器
```

---

# 1. `docs/`：设计、协议与运维文档

```text
docs/
├── design/                              架构与设计文档
│   ├── 00-overview.md                   总体架构
│   ├── 01-telephony.md                  电话/队列/坐席链路
│   ├── 02-ai-voice.md                   AI 语音、flow 引擎
│   ├── 03-data.md                       数据库模型
│   ├── 04-api-sse.md                    REST API 与 SSE
│   ├── 05-frontend.md                   前端设计
│   ├── 06-capacity.md                   容量模型
│   ├── 07-naming.md                     强制命名规范
│   ├── 08-transcription.md              转写
│   ├── 09-webhooks.md                   Webhook
│   ├── 10-campaigns.md                  外呼活动
│   ├── 11-backchannels.md               背声道/插话
│   ├── 12-diagnostics-plan.md           诊断能力规划
│   ├── doubao-findings.md               豆包实测结论
│   ├── gemini-findings.md               Gemini 实测结论
│   ├── grok-findings.md                 Grok 实测结论
│   ├── qwen-findings.md                 Qwen 实测结论
│   ├── m0-findings.md / m5-findings.md  阶段性实测结论
│   ├── model-account-findings.md        模型账户池实测结论
│   └── mockups/                         本地 UI 设计稿（未跟踪）
├── auth/
│   └── scopemap.py                      操作 ↔ scope 映射生成器
├── examples/
│   ├── flows/                           示例 flow JSON
│   └── scenarios/                       示例模拟场景
├── assets/                              README 用图片/GIF
├── embed.go                             内嵌 openapi.json
├── openapi.json                         HTTP API 唯一契约
├── events.md                            SSE/领域事件
├── flow-authoring.md                    flow 编写与发布
├── provider-extension.md                新增语音 provider
├── dev-stack.md                         本地开发栈
├── load-tests.md                        压测
├── logging.md                           日志模型
├── logging-development-plan.md          日志开发计划
├── logging-validation.md                日志验证
├── fs-upgrade-failover.md               FS 升级切换 runbook
├── production-upgrade.md                生产升级
├── install-verification.md              安装验证
├── call-chain-monitor.md                通话链路监听任务
├── server-usage.md                      服务器资源使用看板
├── scheduled-task-notifications.md      定时任务通知
├── web-sip-phone-protocol.md            浏览器话机协议
└── phase1-decisions.md                  需求/决策记录
```

---

# 2. `deploy/`：部署与运维

```text
deploy/
├── docker-compose.yml                   基础 Compose
├── compose.linux.yml                    Linux host 网络覆盖层
├── compose.macos.yml                    macOS 共享 namespace 覆盖层
├── compose.release.yml.in               发布镜像覆盖模板
├── install.sh                           一键安装器
├── install_test.sh                      安装器测试
├── one-line-installer.md                一键安装说明
├── README.md                            上游部署总说明
├── production-checklist.md              生产检查清单
├── carrier.md                           运营商中继接入
├── chrome-policy.md                     Chrome/浏览器话机策略
├── aicc                                 宿主机维护命令
├── dev/                                 本地开发栈
│   └── freeswitch/                      开发 FS 的 dialplan、SIP profile
├── e2e/                                 端到端测试环境
├── freeswitch/                          站点自有 dialplan/directory
├── freeswitch-5072/                     派生主 FS 镜像，固定 5072
├── postgres/
│   └── initdb/                          PostgreSQL 首次初始化脚本
├── sql/
│   └── lua_role.sql                     FreeSWITCH Lua 数据库角色
├── upgrade-alert/                       升级提醒 FS + 监控 + SMS
│   ├── Dockerfile
│   ├── docker-compose.yml
│   ├── docker-entrypoint.sh
│   ├── build.sh
│   ├── conf/dialplan/                   aicc/default/public 提醒拨号
│   ├── scripts/aicc_alert.lua           按被叫号码选提示音
│   ├── sounds/                          固定提示音/默认提示音来源
│   ├── to-alert.sh                      主 FS → 提醒 FS
│   ├── to-main.sh                       提醒 FS → 主 FS
│   ├── fs-watch.sh                      三组件监控
│   ├── fs-watch.service / .timer        30 秒 systemd 定时器
│   ├── fs-watch.env.example             监控配置模板
│   ├── sms-send.py                      短信发送
│   ├── sms.env.example                  短信凭据模板
│   └── README.md                        提醒/监控完整说明
├── flows/                               本地业务话术存档（未跟踪）
└── .env.example                         部署环境变量模板
```

---

# 3. `freeswitch/`：交换机

```text
freeswitch/
├── Dockerfile                           从源码构建 FS 镜像
├── build.sh                             构建辅助
├── docker-entrypoint.sh                 启动时注入 DSN/地址/密码
├── modules.conf                         模块清单
├── conf/                                完整 FreeSWITCH 配置树
├── scripts/                             业务 Lua（拨号、入站、队列等）
├── sounds/                              随镜像内置的提示音
├── tests/                               交换机测试/验证
├── CONF-DEVIATIONS.md                   与上游配置的差异
├── DOCKERHUB.md                         镜像契约
└── README.md                            交换机说明
```

---

# 4. `internal/`：Go 后端

## 4.1 API、配置、存储

```text
internal/
├── api/                                 OpenAPI 生成的 Go 类型/接口（不要手改）
├── httpapi/                             路由、handler、认证、审计
├── auth/                                登录、session、API key、scope
├── config/                              AICC_* 环境变量读取与校验
├── catalog/                             分机、队列、DID、号码目录
├── store/                               PostgreSQL 访问层
│   ├── sql/                             sqlc 源 SQL
│   ├── queries/                         sqlc 生成代码
│   └── migrations/                      goose 迁移
├── events/                              领域事件与 SSE Hub
├── obs/                                 metrics/指标命名
├── alertprompts/                        升级提醒提示音本地文件管理
└── modelconfig/                         模型账户池、限额、路由
```

## 4.2 人工电话链路

```text
internal/
├── esl/                                 FreeSWITCH ESL 连接/命令
├── telephony/                           ESL 事件归一化、Call/Party、Coordinator
├── agents/                              坐席 presence、签入签出、话后处理
├── dialplan/                            静态拨号方案读取/展示
├── sipsession/                          浏览器话机 SIP 凭据
├── outbound/                            外呼发起、点击拨号
└── switchsyntax/                        FreeSWITCH 字符串安全校验
```

## 4.3 AI 语音链路

```text
internal/
├── voice/                               内置 SIP UAS、RTP 终结
├── aicall/                              AI 通话会话、turn/playback、结束
├── provider/                            语音 provider 接口/profile
│   ├── doubao/                          豆包独立协议客户端
│   ├── wsconn/                          provider WebSocket 传输
│   ├── pacer/                           发送节奏
│   └── ratemeter/                       TPM/RPM 限流
├── media/                               音频格式、G.711、重采样、buffer pool
├── flow/                                flow DSL/阶段/工具
├── flowsim/                             flow 确定性模拟
├── textllm/                             文本模型
├── transcribe/                          批量转写
├── transcript/                          实时转写状态
├── postcall/                            通话结束后处理
├── wrapupdraft/                         AI 话后记录草稿
└── echoprobe/                           回声探测/抑制
```

## 4.4 外呼活动

```text
internal/
├── campaign/                            外呼活动/联系人/attempt/lead
├── dialer/                              拨号准入、频率、每日上限、并发
├── callidgate/                          CI gate：callId 类型
├── uuidgate/                            CI gate：UUIDv7
├── phonenum/                            电话号码规范化
└── egress/                              出站 HTTP/网络目标策略
```

## 4.5 回调、通知、Webhook、录音

```text
internal/
├── callbackreconcile/                   回调记录补齐/对账
├── callchainmonitor/                    通话链路监听任务
├── serverusage/                         服务器资源采集/看板
├── scheduledtask/                       坐席监听定时任务
├── tasknotify/                          定时任务通知（SMS/Webhook/DSH）
├── webhook/                             CDR Webhook 投递
├── recording/                           FS/S3 录音
└── streamin/                            音频流接入/ASR tap
```

## 4.6 测试、模拟、开发辅助

```text
internal/
├── e2e/                                 E2E 场景辅助
├── calleesim/                           模拟被叫电话
├── loadgen/                             压测负载
├── mockprovider/                        模拟语音 provider
├── mockbackend/                         模拟业务后端
├── testdb/                              测试数据库辅助
├── dayrange/                            时间段解析
└── */*_test.go, */testdata/             单元测试与测试数据
```

---

# 5. `web/`：前端

```text
web/
├── src/
│   ├── routes/                          TanStack Router 页面
│   ├── components/                      通用组件
│   │   └── ui/                          基础 UI
│   ├── lib/                             API 客户端、hooks、工具
│   ├── generated/                       OpenAPI 生成类型（不要手改）
│   ├── locales/
│   │   ├── en/                          英文
│   │   └── zh/                          中文
│   └── test/                            前端测试与 fixtures
├── dist/                                构建产物（嵌入 Go）
├── .tanstack/                           路由生成缓存
├── scripts/                             前端构建辅助
└── CLAUDE.md                            前端设计系统
```

---

# 6. `cmd/`：可执行入口

```text
cmd/
├── aicc/                                主服务 + CLI
├── aicc-calleesim/                      独立被叫模拟器
├── aicc-e2e/                            E2E 入口
├── aicc-loadgen/                        压测入口
├── aicc-mockbackend/                    模拟业务后端
└── aicc-mockprovider/                   模拟语音 provider
```

---

# 7. `scripts/`：工具链

```text
scripts/
├── api-generate.sh                      OpenAPI 生成
├── gen-scopes.mjs                       scope 生成
├── gen-opsecurity.mjs                   操作权限生成
├── check-web-lockfile.sh                前端 lockfile 检查
├── deploy-prod.sh                       本地触发生产部署
├── upgrade-prod.sh                      生产主机升级
├── release-bundle.sh                    发布包
├── release-notes.sh                     发布说明
├── installer-smoke.sh                   安装器冒烟
└── test-stress.sh                       压力/并发测试
```

---

# 8. `tools/`

```text
tools/
└── log-viewer/                          独立静态日志查看器 + Python 只读 companion
```

---

# 9. `.github/`

```text
.github/
└── workflows/                           CI、API、E2E、镜像、安装器、发布、前端布局
```

---

# 10. 生成物和本地目录

这些不是主要源码：

```text
web/dist/                                前端构建产物
web/src/generated/                       OpenAPI 生成代码
internal/api/api.gen.go                  生成的 API 类型
internal/api/opsecurity.gen.go           生成的操作权限表
internal/store/queries/                  sqlc 生成代码
docs/design/mockups/                     本地设计稿（未跟踪）
deploy/flows/                            本地业务话术（未跟踪）
.tmp-sipbye/                             本地临时测试产物
aicc                                    本地构建的 CLI 二进制（不随源码提交）
```

---

# 11. 推荐阅读顺序

```text
README.md
  → DEPLOYMENT.md
  → deploy/README.md
  → docs/design/00-overview.md
  → docs/design/01-telephony.md
  → docs/design/02-ai-voice.md
  → docs/design/03-data.md
  → docs/design/04-api-sse.md
  → web/CLAUDE.md
  → 具体业务目录
```

## 一句话记忆

```text
docs/        为什么这样设计
deploy/      怎么部署、切换和监控
freeswitch/  交换机运行时
internal/    后端业务
web/         管理/坐席界面
cmd/         可执行入口
scripts/     生成/发布/部署工具
tools/       独立运维工具
```
