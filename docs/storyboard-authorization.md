# Video 开发交接 · 外部分镜 Agent 草稿授权

合作方在自己的系统完成剧本、分镜、质检和归档。用户选择推送后，合作方把[一批草稿](storyboard-example.json)送到指定画布，返回链接即结束，之后用户在网页操作。即使用户选择批量免审，草稿凭据也不能启动模型、冻结积分或扣款。

## 已核对的边界

依据 Video 本地提交 `1cf6c2f1`，线上版本未验证。下列文件均相对 Video 仓库。

| 位置 | 当前行为 |
| --- | --- |
| `canvas-web/web/src/pages/cli/device-consent.tsx`、`backend/internal/account/episode_workspace.go` | 网页一次同意会提交全部九个扩展权限。设备仍绑定视频 Key。普通设备令牌不能交给合作方当作草稿令牌。 |
| `backend/internal/api/device_authorization.go`、`backend/internal/canvasproject/agent_node_run_store.go` | 设备可进入旧视频任务路径。单卡生成只对图片和音频检查额外的媒体授权。关闭 `media_generation` 或看到 `run_media: []` 均不足以保证零扣费。 |
| `backend/internal/api/canvas_agent_access.go`、`backend/internal/canvasproject/agent_canvas_types.go` | 已能查询项目权限和操作类型。普通 `canvas_edit` 还包含移除、撤销、封面及模板操作，范围超过搭建草稿所需。 |
| `backend/internal/canvasproject/agent_canvas_graph.go`、同目录 `agent_canvas_assets.go` | 写入卡片参数不会发起推理。挂素材支持项目内 `asset_id` 或该项目暂存的 `upload_id`。 |

CLI 侧的[分镜 MCP](../skills/ifytv/references/interfaces.md#分镜草稿推送) 由可信宿主固定项目和设备授权。合作方只接入受限工具，不能同时拿到宿主终端、环境变量、设备状态目录或令牌。此约束仅覆盖该工具入口。若只通过用户本机推送，可以沿用现有批量操作接口。若需要把专用凭据交给合作方平台直接调用，先完成以下 P0。

## P0 · 建议新增服务端强制授权

以下为待开发契约，不能直接按新字段调用现有站点。建议复用设备授权和批量编辑接口，服务端对草稿身份默认拒绝未列明的路由和操作。表中 `{P}` 表示 `/api/v1/cli/projects/{id}`。

| 方法与路径 | 需要实现的行为 |
| --- | --- |
| `POST /api/v1/auth/device/start` | 新增 `profile="storyboard_draft"`、`project_id: UUID`、`allow_attachments: bool=false`。把请求范围绑定到设备挑战。旧客户端的空请求保持原行为，未知授权类型拒绝。 |
| `POST /api/v1/auth/device/decision`、`POST /api/v1/auth/device/token` | 网页按服务端挑战显示账号、目标画布、可见范围、有效期及可选权限。允许缩小范围，禁止扩大。签发时持久化并回显实际 `profile`、`project_id`、权限和有效期。客户端若未得到所需限制即停止，禁止退回普通设备授权。 |
| `GET {P}/access` | 只返回目标项目版本及实际允许的 `operation_types`，`run_media=[]`，分享、管理、彻底删除、整库和工作流权限关闭。禁止读取整张画布快照和其他项目列表。 |
| `GET /api/v1/cli/capabilities` | 分离只读目录与执行权限。仅返回允许查看的模型参数、比例、分辨率、时长及可选音色 ID、名称。选音色不授权合成或克隆。参见 `backend/internal/api/episode_catalog.go`。 |
| `POST {P}/operations` | 保持 `canvas-agent-v1`。默认只允许 `group.create`、`node.create`（`text/image/audio/video`）、`connection.create`。可引用用户指定的已有卡作来源，目标限本批新卡。校验字段、引用、卡锁和视频分段时长（本流程每段 1–15 秒）。禁止改旧卡、删除、撤销编辑、切换旧素材、发布和改变项目权限。 |
| `POST {P}/media/uploads`、`asset.attach` | 额外同意后才可暂存或挂载用户选择的素材。核对项目、上传归属、类型及有效期，挂载目标限本批新卡。禁止借 ID 读取别的画布。 |
| `GET {P}/operations/{operation_id}`、`POST /api/v1/auth/device/revoke` | 限本授权回执。每次读写及重放都复核有效期、撤销、项目授权和用户当前角色。支持网页独立撤销此授权，撤销后禁止读写及重放。 |

**拦截必须早于任务入队、调用上游和计费。** 在设备身份解析后检查授权类型、方法和路径，写入事务内再次检查项目及逐项权限。覆盖旧 `POST /api/v1/tasks`、项目 `runs` 与 `continuations`、单卡 `runs` 与 `analyze`、`media/tasks`、整集 `production-runs` 及其续跑、渲染和发布。直接 HTTP 调用同样受限。项目内任一操作越权，整批回滚。

## P1 · 按需扩展

- **没有链接时新建**。单独批准一次创建，默认使用 `POST /api/v1/cli/projects/personal`。仅用户点名且有权限时使用 `POST /api/v1/cli/projects` 和指定团队空间。按原请求键重试复用同一画布，创建后立即绑定项目，不开放工作区管理或其他画布列表。
- **跨集复用**。网页让用户挑选素材或音色，只开放选中项的只读元数据和本项目引用。沿用项目 `library-assets` 关联能力并单独校验选择范围。禁止全库浏览、下载、改名、删除。推送到另一张画布须独立授权。

## 最小验收

- [ ] 推送授权可创建分组、四类卡、提示词、连线并取得回执。用户在网页刷新后布局和参数保留。未选素材权限时挂载被拒，选中后可挂指定图片及音频。合作方不能读取全画布或修改旧卡。
- [ ] 保留 `expected_revision`、每批 1–64 项与 `Idempotency-Key` UUID。同键同体只产生一次写入，同键异体返回 `409 idempotency_conflict`。断线先查回执并核对 `request_sha256`。新请求版本过期返回 `409 canvas_revision_changed`，不覆盖人工修改。参见 `backend/internal/canvasproject/agent_canvas_operations.go`。
- [ ] 使用草稿令牌直调全部生成通道、跨项目读写、混入删除操作均被拒绝。核对任务数、上游请求数、冻结及扣费增量均为零。撤销或移除项目角色后不可继续操作。普通用户原有授权路径回归通过。
