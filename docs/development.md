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
| 构建、流水线和发布 | `build.go`、`github.go`、`jenkins*.go`、`pipeline*.go`、`kube*.go`、`release*.go` |
| 观测、发现和排查 | `observe*.go`、`observation_discovery.go`、`quick_investigation.go` |

`internal/agent` 负责数据库、任务生命周期、授权和跨模块协调。`types.go` 用类型别名保留桌面接口。各业务包不依赖 `agent`。新增桌面操作时，在对应的 `api_*.go` 中添加 App 方法。修改 Go 代码后需重启开发进程。

## 测试和构建

- `make test-ui` 运行 `frontend/tests` 中的 Bun 测试。测试使用独立的 `harness.ts` 入口加载实际页面模块，生产包不包含测试入口。
- `make test-go` 运行全部 Go 测试。`engine_test.go` 提供共享测试引擎和模型服务，各领域测试按文件名归类。测试使用临时目录和本地模拟服务，需要允许回环监听。
- `make test` 运行以上两组测试。`make test-race` 单独运行 Go 竞态检测。
- `make lint` 执行 TypeScript 类型检查和 Go vet。`make check` 运行静态检查、前端测试、Go 竞态测试和当前架构的桌面构建。
- `make build` 生成本机可执行文件 `build/devops-agent`。`make package` 调用原有的通用应用打包脚本，签名和公证选项见 [README](../README.md#从源码构建)。

Go 正式构建会嵌入 `frontend/dist`。需要编译桌面包的 Make 目标会先构建前端。新增样式文件后，在 `frontend/src/styles/style.css` 中按层叠顺序导入。
