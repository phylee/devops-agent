# 开发指南

在 macOS 上安装 Xcode Command Line Tools、Go 1.25 或更高版本和 Bun。在仓库根目录执行 `make install`，随后运行 `make dev`。开发实例与安装版共用数据库和配置，请先退出安装版。

## 代码入口

| 改动范围 | 位置 |
|---|---|
| 桌面启动、窗口和静态资源 | 根目录的 `main.go`、`window_darwin.*`、`assets_*.go` |
| Wails 绑定 | `app.go` 定义 App，`api_*.go` 按业务组织方法，前端仍从 `window.go.main.App` 调用 |
| 前端入口与页面切换 | `frontend/src/app.ts`，跨页面操作在 `state/navigation.ts` 注册 |
| 前端业务页面 | `frontend/src/pages/` 下的 chat、build、pipeline、deploy、observe、settings、mcp、skills |
| 共享 UI 和样式 | `frontend/src/components/`、`frontend/src/styles/style.css` 及其导入的样式表 |
| 异步请求和状态 | `frontend/src/api/` 封装 Wails 调用，`state/` 管理项目、页面标识和构建轮询 |
| 任务与模型 | `internal/agent/task*.go`、`actions.go`、`tool_*.go`，模型配置、发现与对话在 `internal/model/` |
| 本地文件读写与撤销 | `internal/workspace/` 负责项目检查和受限文件操作，`internal/agent/file_changes.go` 负责变更记录与撤销 |
| 平台配置和凭据 | `internal/agent/platform_*.go` 负责配置协调，`internal/credential/` 负责私有文件、凭据和脱敏，`internal/httpclient/` 负责请求和请求头 |
| 工具与技能 | `internal/mcp/` 负责握手、发现和调用，`internal/skill/` 负责解析、预览和上下文生成 |
| 构建 | `internal/ci/` 负责 GitHub Actions、Jenkins、队列跟踪、日志和构建来源校验。重试授权与去重在 `internal/agent/ci_logs.go` |
| 流水线 | `internal/pipeline/` 的 Catalog 负责配置和版本校验，Provider 提供连接测试、触发和历史查询。CI 凭据在执行时从项目读取 |
| 发布 | `internal/deploy/` 处理集群连接、清单、工作负载和发布状态判定。`internal/agent/kube_*.go` 和 `release*.go` 负责审批、快照、发布与回滚协调 |
| 观测与排查 | `internal/observe/` 的 Source 提供指标、日志、变更和发现能力。跨数据源排查、发布关联及模型调用在 `internal/agent/` |

`internal/agent` 负责数据库、任务生命周期、授权和跨模块协调。`types.go` 用类型别名保留桌面接口。各业务包不依赖 `agent`。新增桌面操作时，在对应的 `api_*.go` 中添加 App 方法。修改 Go 代码后需重启开发进程。

## Coding Agent

`internal/coding/runtime.go` 定义 Runtime、Session、Turn 和事件。任务层负责生命周期和持久化，`internal/coding/codex/` 用 JSONL 与本地 Codex App Server 通信。流式文本和审批只在内存中保留。原生线程 ID 在发起本轮前保存，恢复失败时不会静默创建新线程。

常规测试使用协议样例。安装 Codex CLI 后可以按需运行以下集成测试。

- `DEVOPS_CODEX_LOCAL=1 go test -count=1 ./internal/coding/codex -run TestLocalServer` 使用临时配置、本地模拟模型与真实 CLI 验证两轮对话和取消。
- `DEVOPS_CODEX_TEST=1 go test -count=1 -v ./internal/coding/codex -run TestInstalledCodex` 检查本机账户和模型列表。
- `DEVOPS_CODEX_TURN=1 go test -count=1 ./internal/coding/codex -run TestRealConversation` 使用当前账户在临时目录发送两轮测试消息，会消耗模型额度。

### Agent 设置与诊断

`internal/agent/agent_settings.go` 负责 Agent 注册、默认值、配置版本校验和私有文件写入。运行中的轮次保留已打开的实例。新建对话在创建时选用默认 Agent 和模型，恢复时按原任务记录执行。工作台只获取名称、启用状态和默认模型，编辑页单独读取程序路径与参数。

`DEVOPS_DIAGNOSTICS=1 go test -v -count=1 ./internal/agent -run TestInstalledAgentDiagnostics` 调用设置页对应的三个预设连接检查，使用当前用户的安装路径与配置。测试不发起推理请求。

### ACP 适配器验证

`internal/coding/acp/` 实现 ACP v1 JSON-RPC stdio。客户端仅接受单次审批，未声明客户端文件和终端能力。每轮使用独立进程，优先恢复原会话，加载时过滤历史重放。

- `go test -race ./internal/coding/acp` 使用测试子进程检查恢复、模型选择、工具事件、权限和取消。
- `DEVOPS_ACP_TEST=1 go test -v -count=1 ./internal/coding/acp -run TestInstalledAgents` 启动两种已安装适配器并在临时目录创建会话。
- 同时设置 `DEVOPS_ACP_TURN=1` 会在两个外部 Agent 上各发送两条固定短消息并验证会话恢复，使用本机配置的供应商，可能产生费用。

## 测试和构建

- `make test-ui` 运行 `frontend/tests` 中的 Bun 测试。测试使用独立的 `harness.ts` 入口加载实际页面模块，生产包不包含测试入口。
- `make test-go` 运行全部 Go 测试。`engine_test.go` 提供共享测试引擎和模型服务，各领域测试按文件名归类。测试使用临时目录和本地模拟服务，需要允许回环监听。
- `make test` 运行以上两组测试。`make test-race` 单独运行 Go 竞态检测。
- `make lint` 执行 TypeScript 类型检查和 Go vet。`make check` 运行静态检查、前端测试、Go 竞态测试和当前架构的桌面构建。
- `make build` 生成本机可执行文件 `build/devops-agent`。`make package` 调用原有的通用应用打包脚本，签名和公证选项见 [README](../README.md#从源码构建)。

Go 正式构建会嵌入 `frontend/dist`。需要编译桌面包的 Make 目标会先构建前端。新增样式文件后，在 `frontend/src/styles/style.css` 中按层叠顺序导入。
