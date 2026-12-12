# DevOps Agent for macOS

Go + Wails 桌面客户端。打开本地项目目录后，可以与 Agent 连续对话并让它直接修改本地文件，管理 Skill 与 MCP Server，检查 GitHub Actions 或 Jenkins 流水线，并通过 kube-apiserver 发布或回退 Kubernetes 工作负载。

## 安装和运行

打开 `build/DevOps-Agent.dmg`，将 **DevOps Agent** 拖入“应用程序”。包内包含 Apple Silicon 和 Intel 两种架构。当前本地构建采用 ad hoc 签名，跨机器分发需要 Developer ID 与 Apple 公证。

1. 启动客户端，点击“＋ 添加项目”选择本地目录（Git 仓库或普通目录都可以），可以添加多个并随时切换。点击项目名或左侧箭头可以展开/收起，支持同时展开多个；点某个项目下的页面会自动切换活动项目。Git 仓库会显示基线和工作区改动；普通目录没有版本状态，其余文件读写、搜索和对话能力相同。窗口可用左上角绿色按钮或 `Ctrl+Cmd+F` 进入全屏，再按一次退出。
2. 在左下角“设置”添加兼容 OpenAI Chat Completions 的模型，可以保存多个并选一个作为当前模型，不需要先打开仓库。本地 Ollama 的示例地址为 `http://localhost:11434/v1`，远程模型必须使用 HTTPS。每个模型可以单独保存 API Key，留空保留原值；已保存的 Key 以掩码显示，可点“显示”查看或“复制”拷贝。删除模型会一并删除其密钥。模型名称可以点“获取列表”从端点读取后选择（要求端点提供 OpenAI 兼容的 `/models`）。所有项目使用当前选中的模型，配置（含明文密钥）保存在当前用户的 `~/Library/Application Support/DevOps Agent/config/models.json`，文件权限为 `0600`。MCP、CI 和观测连接的 Token 保存在同一目录的 `config/tokens.json`（0600），不写入数据库、任务记录或项目配置。同一页还可以调整“每轮工具调用上限”（默认 24，可设 4–200）：它限制单条消息内最多连续执行多少次工具调用，达到上限后回复“继续”会再给一轮预算。
3. 多个会话可以同时运行，顶部会话栏切换不会停止后台任务，输入草稿按会话保留。同一文件的读写操作加锁；使用原始文件内容的哈希检测变化（模型看到的内容仍会脱敏），文件读取后发生变化时会拒绝旧内容覆盖，要求重新读取。同文件未读取写入也会拦截其他会话的已记录修改。

在“任务工作台”输入需求并发送，会建立一个持续会话。Agent **直接读写所选项目目录中的本地文件**，不创建独立工作树；每次回复按 Markdown 渲染，执行过程（读取、搜索、编辑、MCP 调用等）内联显示并可折叠；每个步骤都可单独展开，查看参数和工具返回的内容；回复下方列出本轮改动的文件。继续发送消息会沿用同一会话的历史，形成连续对话。输入框 Enter 发送，Shift+Enter 换行。执行过程中会实时显示读取、搜索、编辑和 MCP 调用步骤，并自动展开最新一步的参数或返回值。模型可以按需查看目录树、搜索文本、读取文件、列目录、按行或按唯一文本编辑、写入或删除文件；本项目启用的 Skill 和已授权的 MCP 工具随会话提供给模型，由模型决定是否使用。模型优先通过 OpenAI/DeepSeek 兼容的原生 function calling 调用工具；端点不支持 `tools` 参数时自动退回 JSON 动作协议，避免把 DSML/XML 工具标记当成回复内容。`.env`、`.ssh`、密钥等敏感路径会被拒绝；Agent 文件读写、编辑和目录访问不跟随符号链接，包括指向项目内部的链接。文件写入先在同目录创建临时文件，写入并同步成功后原子替换目标，保留原文件权限，失败时不截断原文件。测试和构建由用户在本机自行运行，客户端不执行项目代码。

项目、会话和扩展绑定保存在 `~/Library/Application Support/DevOps Agent/`。SQLite 数据库保存会话消息、状态和执行记录。退出后未完成的一轮会标记为“待恢复”，可从会话继续。会话列表按项目分页，每页 30 条摘要；仅加载当前会话的消息，历史工具正文点击“查看执行过程”时读取。会话支持归档、恢复和永久删除；运行中的会话需先停止。应用启动时清理归档超过 30 天的会话及其事件记录，未归档和待恢复会话不自动清理。

## 扩展管理

**Skills** 支持新建或从本地目录导入含 YAML 头的 `SKILL.md`，并保存附带文件。编辑后先预览，再保存新版本。项目绑定可切换版本、禁用或卸载。创建任务时只把**该项目已启用 Skill** 的名称和描述随任务发给模型，由模型决定是否加载；加载后正文和引用的本地文本附件才进入上下文，版本在会话创建时固定。可用 `requires-tools` 声明依赖，例如列表项 `服务器ID/status`。

**MCP Servers** 支持由本机启动的 stdio 程序及 Streamable HTTP 服务。保存配置后点击“测试并连接”，查看工具参数，再按项目授权。stdio 需要可信的已安装程序，按当前 macOS 用户身份运行。服务端自身的读写权限由其运行身份和凭据决定。生产观测服务使用只读凭据，生产变更走 K8s 发布审批。任务只携带**当前项目已授权**的工具清单，由模型决定是否调用；调用与结果写入所属任务的执行记录。断开远程连接不会关闭远端服务。

## 运维与观测

“运维”页使用独立的观测配置，不再要求登记 GitHub 仓库。可以连接 Grafana、Elasticsearch、Prometheus 和 Loki，全部只读：

- **Grafana**：填写地址和只读 service account token，登记 Prometheus/Loki 数据源 UID；指标/日志走 `/api/ds/query`，发布注解走 `/api/annotations`。
- **Elasticsearch**：同时支持自建和云托管，认证可用 ApiKey、Basic（密钥写成 `user:pass`）或不认证。配置索引模式、时间字段、消息字段和级别字段；查询走 `_search`/`_count`，固定 `size`、`timeout` 和 `_source`，禁止 `script`、`runtime_mappings` 与聚合。
- **Prometheus/Loki**：保留直连兼容，旧版四条 PromQL 配置会在读取时自动合成为检查项。

观测配置按平台拆成独立表单：Grafana 登记数据源，Elasticsearch 登记索引、字段和认证方式，Prometheus/Loki 只填地址与凭据；环境与检查项用卡片增删，保存前可以单独测试连接。

每个环境可以配置多条检查：`metric`（阈值）、`log`（日志聚类）、`change`（发布/注解时间线）、`version`（运行摘要）。PromQL、LogQL 和 ES DSL 都可以手写，支持 `$service`、`$environment`、`$window`、`$labels` 变量。排查时并发采集当前窗口和基线窗口，逐条给出证据状态（成功/空结果/失败）；结论分为健康、异常、证据不足、已恢复，证据不足不会显示成健康。日志会按时间戳、UUID、十六进制、IP 和数字归一化后聚类，保留签名、样例和基线计数。结果保存为排查记录，在运维页的“排查历史”查看结论和证据，点击“转为修复任务”会绑定当前项目的排查记录，并将结论、查询、时间范围、当前值、基线和日志样例作为脱敏证据快照交给模型；快照最多 64,000 字节，过长内容会标记截断，后续对话沿用该快照。跨项目绑定会被拒绝。

## CI 与 Kubernetes 发布接入

在“构建”页的“CI 连接”登记 CI 平台、代码仓库与 Jenkins；在“部署”页点“新增部署环境”逐个登记部署环境，每个环境包含环境名、kubeconfig/context 与工作负载。任一处保存都会保留另一侧及观测配置。观测连接在“运维”页单独保存。**部署不再依赖 CI 工作流**：客户端使用本机 kubeconfig 和指定 context 直接调用 kube-apiserver，更新 Deployment/StatefulSet 或对清单做 server-side apply。CI 用于构建触发、结果查询和日志查看，可选 GitHub Actions 或 Jenkins。

### Kubernetes

- 每个环境保存独立的 kubeconfig/context 和 YAML 相对路径，支持多文档清单；连接使用 kubeconfig 的证书、token 或 exec 插件。
- 环境可保存常用镜像列表。每次部署从环境预设或历史镜像中选择，也可以输入新的完整 `registry/app@sha256:…` 引用；留空时按 YAML 原镜像发布。多容器清单必须指定镜像替换容器名，避免替换 sidecar。旧版指定工作负载的镜像发布配置继续兼容。
- YAML 通过 server-side apply dry-run 预检后执行。默认不强制接管其他管理者的字段，字段所有权冲突会阻止发布，需先解决冲突再重新预览。发布记录保存清单内容快照和哈希，不要求 Git 仓库或干净工作区。预览后清单发生变化，需要重新预览；回退使用历史快照，不受当前文件修改影响。
- 清单发布逐资源保存执行进度；任一资源失败或结果未知会保留为“部分完成”，不能仅凭 Pod 就绪标记成功。核对会读取全部清单资源，检查其实际配置是否与快照一致，再核对工作负载状态；缺少执行记录的旧版未完成发布需人工确认或重新预览。
- 状态核对支持 Deployment、StatefulSet，清单可以同时包含 Service、ConfigMap 等配套资源。其他工作负载类型尚不支持状态核对，会在预检时明确拒绝。
- 部署预览展示环境、集群和镜像，确认后执行；原有审批有效期、配置变化检测、上游晋级和观测检查继续生效。
- “来源 CI 运行”可选，仅关联成功构建的提交，不参与部署执行。

### GitHub Actions

- 配置仓库、工作流文件名和默认分支，在构建页触发执行。工作流需要在 GitHub 配置 `workflow_dispatch`；可传字符串形式的 JSON 参数，脚本完全由 CI 平台管理。构建页展示最近 20 次运行，支持刷新结果和查看作业日志。
- 构建工作流在登记分支上完成测试。构建页可查询运行、失败步骤、日志摘要和制品；最新提交上疑似基础设施故障的失败运行可重试。
- 部署不通过 `workflow_dispatch` 触发，客户端只把 GitHub Actions 用于构建触发、结果与日志查询。

### Jenkins

- **连接。** 选择 Jenkins 后，CI 连接表单不再显示 GitHub 仓库与 Token，保存时也会清空这两个字段。`CI.URL` 是 Jenkins 根地址，可包含上下文路径（如 `https://ci.example.com/jenkins`）。`CI.Job` 是 Job 名称或文件夹路径，例如 `team/service`。多分支 Pipeline 填基础 Job 路径，不包含分支名，并勾选多分支选项；旧配置如 `team/service/main` 需改为 `team/service`。`CI.User` 是 API Token 所属的 Jenkins 用户名，`CI.Token` 是 API Token；填写了 Token 就必须填写用户名，认证使用 Basic（用户名:Token），两者都留空表示匿名访问。仅含 Token 的旧配置仍以 Bearer 发送，再次保存时会被拒绝。
- **作业形态。** 勾选“多分支 Pipeline”后，环境里的 `BuildWorkflow` 填基础路径，实际路径为 `基础路径/Ref`。普通 Pipeline/Freestyle 作业填完整路径；可设置 `CI.BranchParam`（如 `BRANCH`）把 `Ref` 作为构建参数。
- **触发构建。** 构建页点击“触发构建”，在弹窗输入分支名即可提交。普通 Job 需在连接配置中填写与 Jenkins 一致的分支参数名（表单默认 `BRANCH`）；多分支 Pipeline 根据输入分支选择子作业，支持含 `/` 的分支。GitHub 配置仓库、Token 和工作流文件名（需启用 `workflow_dispatch`）。构建历史展示最近 20 条，按开始时间倒序，多分支 Jenkins 汇总各分支；历史中可查看结果、Console 日志并手动刷新，单份日志超过 1 MiB 时提示到 CI 平台查看剩余内容。
- **构建检查。** 构建页可粘贴构建链接（形如 `/job/.../<number>/`，支持 URL 转义的分支名）或填写编号。失败详情从 Console 日志提取首个错误行，并通过可选的 Stage View 接口列出失败阶段。最新提交上疑似基础设施故障的 Pipeline 构建可以重试；Freestyle 作业需要安装 Rebuild 插件。
- **来源校验。** 构建需在 `changeSets` 或 `lastBuiltRevision` 中记录提交 SHA。当前提交按 Jenkins 作业的最新构建判定，不需要 GitHub 仓库或 Token；作业未记录提交时构建页会显示说明。Jenkins 凭据只保存在本地 `config/tokens.json`（0600），不写入项目配置或数据库。

## 本地修改和调试

在仓库根目录运行 `./scripts/dev.sh`。需要 Xcode Command Line Tools、Go 1.25 或以上及 Bun。脚本以 `devassets` 构建标签直接运行当前 Mac 架构的客户端，并启用 Web Inspector，不生成 `.app` 或 `.dmg`。

- 修改 `frontend/src/`：保存后脚本调用 Bun 重建 `frontend/dist`，客户端随即刷新界面。Go 进程和任务状态不重启，重新编译只需一次。
- 修改 `main.go` 或 `internal/agent/`：按 Ctrl+C 退出，再运行同一命令。Go 编译缓存使增量重建和启动在数秒内完成。

`devassets` 构建从磁盘读取 `frontend/dist` 并把 `Cache-Control` 设为 `no-store`，因此改前端不需要重新编译或重新嵌入；正式构建（`scripts/package-mac.sh`）仍把前端嵌入二进制。

开发实例与已安装的客户端共用本地配置和任务数据库。调试前先退出已安装的客户端。

## 从源码构建

需要 macOS、Xcode Command Line Tools、Go 1.25 或以上、Bun。安装后的客户端运行时无需 Go、Bun 或 Wails CLI。

```sh
./scripts/package-mac.sh
```

仅生成应用包可传 `--app-only`。正式分发时，设置 `MAC_SIGN_IDENTITY` 和已在本机配置好的 `MAC_NOTARY_PROFILE` 后运行同一脚本。产物位于 `build/`。

```sh
(cd frontend && bun test src && bun run build)
go test -race ./...
```

测试全部在本机完成：端到端用例使用临时 Git 仓库和模拟模型服务，覆盖直接写入本地文件、连续会话上下文、敏感路径拒绝与凭据隔离；MCP 通过本地 stdio 和回环 HTTP 服务验收；K8s 发布使用模拟 kube-apiserver，验证镜像更新、清单 apply、过期审批、回退以及预览后的集群变化保护。

### 自定义流水线

项目侧栏“部署”下方的“流水线”按项目独立保存一组接口。点击“流水线连接”填写两个完整 URL，可选填两个接口共用的 Bearer Token。地址和 Token 保存在应用工作空间的私有配置文件 `config/pipeline-*.json`（0600）。远程地址要求 HTTPS，本机回环地址可使用 HTTP。

- 触发接口接收 POST JSON，例如 `{"branch":"feature/demo"}`，分支留空时发送 `{}`。HTTP 2xx 表示请求已受理。
- 历史接口接收 GET，按返回顺序展示。可直接返回 `[{"id":42,"name":"发布","branch":"main","status":"running","created_at":"2026-12-12T10:00:00Z"}]`，也可用 data、items、list、runs 或 records 包装数组。响应上限 2 MiB。
