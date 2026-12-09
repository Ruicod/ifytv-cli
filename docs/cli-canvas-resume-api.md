# 接手续做云画布的站点接口

本约定支持 Codex 和 Claude Code 接手网页上已制作过的项目。Agent 读取一份完整的画布结构，按需取得媒体，查已有任务或在同一张画布补缺。三项接口均使用已批准的设备授权，并按目标项目核对权利。读取只授予设备当前身份对这个项目已有的查看权限。续做需要对应项目的编辑和视频生成权限。

## 读取整张画布

`GET /api/v1/cli/projects/{id}/snapshot` 返回当下有权查看的结构。复用画布仓库的项目快照、素材归属和节点生成记录，按项目作只读投影。返回项目 ID、标题、正整数 `revision` 和显式 `can_edit`。每页都含 `groups`、`nodes`、`connections` 三个数组，空页也返回空数组。

```json
{
  "project_id": "003d9550-c1bb-4892-84ff-307fb7a2e5b6",
  "title": "第六集",
  "revision": 37,
  "can_edit": true,
  "groups": [{"id": "sc014", "title": "SC014"}],
  "nodes": [
    {"id": "script-06", "kind": "text", "title": "剧本", "text": "夜。邮差站在门外。"},
    {"id": "video-014", "kind": "video", "group_id": "sc014", "title": "进门镜头", "prompt": "从走廊向门内推进",
     "assets": [{"id": "db554bb8-cc31-4279-8fad-5c0f1e816e99", "kind": "image", "mime_type": "image/png", "role": "input", "name": "角色参考"}],
     "video_settings": {"model": "实际模型ID", "mode": "omni", "duration": 10, "ratio": "16:9"},
     "generation": {"status": "draft"}}
  ],
  "connections": [{"id": "script-to-shot", "source_node_id": "script-06", "target_node_id": "video-014"}]
}
```

分组通过可选 `parent_id` 嵌套。节点可指向 `group_id`，可以带可显示的 `title`、`text` 和 `prompt`。节点 ID 原样保留。连线可带 `source_port`、`target_port`。资产仅投影已授权的 ID、类型、可显示名称、MIME 类型及用途。已有 `mime_type` 时优先用于选择文件扩展名。类型为 `image`、`audio`、`video` 或 `text`，用途为 `input`、`output` 或 `attachment`。选片使用项目的真实选择标记，明确选用时给 `selection: "selected"`，明确的候选给 `"candidate"`。节点标记描述候选卡，同卡有多个片段时，各个 `role: "output"` 素材带自己的 `selection`。按网页保存的选用项或主视频 ID 映射到实际素材。未知选择时省略。目标节点的 `input` 素材数组保留同一类型下的原有参考顺序，含从连线取得的真实输入。可选 `video_settings` 仅投影网页已选择的 `model`、`mode`、`duration`、`ratio`、`resolution`、`face_check` 和 `generate_audio`，缺项省略。

`generation.status` 为 `draft`、`claimed`、`submitted`、`uncertain`、`queued`、`submitting`、`processing`、`succeeded`、`failed` 或 `unknown`。只有确认没有提交且卡可继续时才给 `draft`。用户在网页开始的任务也纳入。生成期间可给实际阶段、百分比和机器错误码。延续网页已提交任务时，由站点的任务回写流程更新原卡，即使原网页已关闭。读取请求只呈现回写状态。模型已完成而素材尚未保存时，可保留处理中并给出保存阶段。仅当此设备身份可以用已有 CLI 查询时才提供 `task_id`。状态不明的旧节点保留为 `unknown`。

若需分页，返回不透明的 `next_cursor`，客户端在相同项目上用 `?cursor=<值>` 追到末页。游标绑定授权账号、项目和同一份版本视图，各页保持相同项目、标题、版本和编辑权限。版本变化无法延续时返回 `409 canvas_snapshot_changed`。所有节点、分组与连线必须完整，允许在不同页返回关联项。响应单页不超过 4 MiB，使用可合并的普通 JSON。投影排除浏览器凭据、插件内部配置、签名 URL 及无权查看的资产。响应不进入共享缓存。旧站点缺路由使用 404，真实项目不存在可返回 `canvas_project_not_found`。项目需要授权时用 `403 cli_grant_required`。

## 按需读取卡片素材

`GET /api/v1/cli/projects/{project_id}/assets/{asset_id}/download`。服务器同时校验项目查看权限、目标资产与项目的关联及资产权限，即使已经知道素材 ID 也重新检查。返回同一路径上的完整 200 响应，提供可信的 `Content-Type`、`Content-Length` 和原始文件的 `X-IFYTV-Asset-SHA256`。常见的图片、音频、视频和纯文本资产按实际 MIME 类型传输。正文是原始媒体字节。凭据和私有素材都沿用同站访问控制。

## 带版本创建或续做视频

`POST /api/v1/cli/projects/{project_id}/continuations` 复用现有视频任务流程。使用既有的 `Idempotency-Key` 和视频规格，附快照版本以及可选目标节点。

```json
{
  "expected_revision": 37,
  "target_node_id": "video-014",
  "spec": {"model":"实际模型ID","mode":"omni","duration":10,"ratio":"16:9","prompt":"从走廊向门内推进"},
  "reference_names": []
}
```

服务器按当前编辑权限定位原项目。对同一账号、项目和幂等键，先查已受理回执，匹配原目标、版本和请求后重放原任务与节点。再在同一项目事务里检查版本和目标卡当前状态，并领取生成占用。版本过期但未受理时返回 `409 canvas_revision_changed`，且没有建单、预扣或落卡。已有活动或未确认的提交、已选片段、已保存成片或有效编辑锁时，返回 `409 canvas_node_not_resumable`，保留现状。没有活动任务或受保护结果的空卡可续做。已确认失败且符合相同保护条件的卡，可用新的尝试在原卡继续。在同一卡更新进度并保存视频，同步给协作者。续做回执要绑定现有 `/videos` 成片保存流程，重复保存复用同一 `node_id`。没有 `target_node_id` 的请求可在该版本上新建一张缺失的视频卡。成功回执与现有视频生成一致，含实际 `id`、`status`、`project_id` 和 `node_id`。

续做上传图像、音频和参考视频使用项目私有的 `POST /api/v1/cli/projects/{project_id}/media/uploads`。仅接收该项目本次授权可使用的暂存引用。该路由的 `file` 表单和响应沿用媒体生产协议，服务端解析私有暂存对象并按模型要求转交。待提交运行恢复时，CLI 可对已验证的同站暂存回执发起授权的单字节 Range GET 来检查是否存在，返回 200 或 206，有权限但已过期时返回 404 或 410。已受理请求的幂等回执独立于暂存文件的生命周期。对于尚未受理的续做，若原暂存对象已过期，先确认没有已受理回执、生成占用或建单，再以 `410 canvas_reference_expired` 明确拒绝。客户端可读最新项目并用新尝试名重新准备同一缺失镜头。

普通单镜生成继续走既有 `/runs`。站点和 CLI 联调时至少覆盖人工做了一半的项目、跨页引用、原任务查询、原卡续做、两台设备并发、原响应丢失复放、只有查看权限、素材跨项目拒绝与授权撤回。

## Agent 画布操作契约

本节是 `canvas-agent-v1` 接口。Video `dev` 已实现下表路由，开发版 CLI 通过 `canvas list`、`canvas access`、`canvas edit`、`canvas edit-status`、`canvas upload`、`canvas quote`、`canvas generate` 和 `canvas run-status` 调用。Video 负责项目授权、图编辑、正式素材和任务执行。CLI 与 Skill 使用这些操作编排作品。服务端对同一版本只做向后兼容的增量扩展。新增的卡片类型、节点能力和模型通过目录发现。场次拆法、提示词、编排顺序等制作规则由 Skill 演进。已有快照、单镜和整集客户端继续使用各自的接口。

| 方法与路径 | 契约 |
| --- | --- |
| `GET /api/v1/cli/projects` | 按 `workspace_id?`、`q?` 和 `cursor?` 查账号与设备有权查看的画布。返回 `items[{project_id,workspace_id,title}]`、`next_cursor?`。已有链接时可直接定位。 |
| `GET /api/v1/cli/projects/{project_id}/access` | 返回 `project_id`、`contract: "canvas-agent-v1"`、`revision:uint64`、`permissions`。`permissions` 分别包含 `read:bool`、`edit:bool`、`attach:bool`、`run_media:array<text\|image\|audio\|video>` 和 `operation_types:array<string>`。仅返回该设备在目标项目的有效权限。未实现的操作从列表省略。可用 `denied[{action,code}]` 给出已知原因。生成能力还需按模型详情和报价校验。 |
| `GET /api/v1/cli/projects/{project_id}/snapshot` | 沿用现有分页和协作修订号。按需增量投影卡片与分组的 `position:{x:number,y:number}`、`size:{width:number,height:number}`、节点模型设定、素材版本、选片和运行状态。按项目授权过滤。 |
| `POST /api/v1/cli/projects/{project_id}/operations` | 原子提交一批分组、卡片或连线操作。请求含 `contract`、`expected_revision:uint64`、`operations:array<object>`，通过 `Idempotency-Key: UUID` 去重。响应含 `project_id`、`operation_id`、`revision`、`results[{op_id,affected_ids}]`、`duplicate:bool`。成功后触发与网页相同的协作更新。 |
| `GET /api/v1/cli/projects/{project_id}/operations/{operation_id}` | 使用原 `Idempotency-Key` 的 UUID 取受理回执。原请求响应丢失时先查此接口。保存回执时记录原请求摘要，同键同内容返还原回执，同键异内容返回 `409 idempotency_conflict`。未确认是否受理时保留原键和原请求。 |
| `POST /api/v1/cli/projects/{project_id}/media/uploads` | 沿用项目暂存上传。回执提供 `upload_id`，随后通过 `asset.attach` 挂到目标卡片并持久化，通过快照读正式 `asset_id`。暂存地址按原有效期处理。 |
| `POST /api/v1/cli/projects/{project_id}/nodes/{node_id}/quote` | 单卡生成预检和报价。提交 `contract`、`expected_revision`、`model_id` 与符合目录输入规格的 `input:object`。输入引用正式资产 ID 或卡片文本。返回 `quote_id`、规范输入摘要、`currency`、`max_units`、`expires_at`。只有可强制执行上限的模型才能用于有预算约束的提交。 |
| `POST /api/v1/cli/projects/{project_id}/nodes/{node_id}/runs`；`GET .../runs/{run_id}`；`GET .../runs?request_id=UUID` | 固定原卡运行，POST 使用 `Idempotency-Key`，绑定上一步报价、版本、模型和输入。返回 `run_id`、`node_id`、可查询的 `task_id?`、`status`、`progress?`、`error_code?` 和 `asset_ids`。失败或响应丢失时查原运行，成功后在同一卡写入结果和任务记录。统一入口复用现有生成 worker 与结算。单镜和整集接口可继续调原有路径。 |

`operations[]` 中每条提供 `op_id`（批内唯一）、`type` 和目标字段。首版支持分组和卡片的 `create`、`update`、`remove`，以及 `connection.create`、`connection.remove`、`asset.attach`、`asset.select`、`operation.undo`。创建项可以使用符合现有规则的稳定 ID，使同批可连线和挂素材。卡片首版使用 `text`、`image`、`audio`、`video`。更新字段白名单包含标题、正文、提示词、分组、位置、尺寸和受支持的模型设置。`asset.attach` 带 `node_id` 和 `upload_id` 或本项目 `asset_id`，后端校验类型、项目归属和素材权限。`asset.select` 选择同一卡的实际候选素材。`operation.undo` 引用已存在的操作及当前修订号，按当前权限和冲突检查做逆操作。先复用 `canvasproject/operations.go` 的事务、修订、租约与通知，再加设备身份的权限过滤和安全回执投影。结构操作和计费生成分别提交，后续媒体执行沿用同一版本的授权语义。

每次调用校验设备有效性、账号与工作区角色、目标项目能力和当前动作权限。项目链接用于定位。只读项目可查看和下载获准素材。编辑、正式附件和计费生成分别判权。新建默认个人画布，团队需用户指定且服务端确认可写。旧授权保留原权限范围。项目权限撤回后，旧设备也不能继续读写。网页会话授权和 CLI Bearer 各沿用自己的入口。

未受理的版本冲突返回 `409 canvas_revision_changed`。客户端重读快照，核对原目标后再提交。编辑锁、正在执行的生成、已有选片、跨项目素材、非法字段或删除所依赖的卡片都在事务中重新检查。按实际情况返回 `canvas_node_locked`、`canvas_asset_not_found`、`canvas_operation_invalid` 或 `cli_grant_required`。不从通用操作接口写入生成状态、结算字段或资产所有权。批次失败不留部分结果。用户要求删除时才构造删除操作，并由服务端按当前权限与引用关系校验。

Video 本地验收使用同一项目的查看、编辑和生成三种授权，覆盖授权撤回、跨项目素材、同批建卡与连线、浏览器协作回写、版本冲突与同键重放。图片、语音和视频仍分别验证报价、任务恢复和原卡更新。验收通过后，Skill 可在保持 Video 协议不变的情况下更新制作流程。

## 画布管理设备接口

以下路由沿用现有设备授权勾选项，不新增勾选项。「读取」指项目的 CLI 授权（`canvas_cli_grants`），其余列为 `cli_device_authorizations` 上的勾选项。设备请求统一走 `requireCanvasDevice`，路由在 `backend/internal/api/canvas_agent_project_manage.go` 注册并追加到 `episodeRoutes`，`{folder_id}` 按规范小写 UUID 匹配。错误沿用 canvas-agent 的问题响应：修订号不符 `409 canvas_revision_changed`，同键异内容 `409 idempotency_conflict`，缺勾选项 `403 forbidden`（复制与文件夹为 `403 canvas_workspace_scope_required`）。

| 方法与路径 | 权限 | 契约 |
| --- | --- | --- |
| `POST /api/v1/cli/projects/{id}/copy` | 新建画布 + 源项目读取 + 目标空间可写成员 | `Idempotency-Key: UUID`，正文 `{workspace_id?,title?}`，缺省复制到源空间、沿用标题。复用 `copyProject`，素材计入目标空间额度。为副本写本设备的 `canvas_cli_grants`，回执记在 `canvas_cli_workspace_receipts`。首次 `201`、重放 `200`：`{project_id,source_project_id,workspace_id,workspace_kind,title,duplicate}`。 |
| `POST /api/v1/cli/projects/{id}/transfer` | 管理 + 目标空间可写成员 | `{contract,expected_revision,workspace_id}`。复用 `transferLockedProject`：计费归属转移，清空文件夹和所有人的置顶，关闭实时会话。回 `{project_id,workspace_id,folder_id,title,revision}`。 |
| `PUT /api/v1/cli/projects/{id}/pin` | 读取 | `{pinned:bool}`，按用户保存，不改修订号。回 `{project_id,pinned}`。 |
| `PUT /api/v1/cli/projects/{id}/folder` | 编辑 | `{contract,expected_revision,folder_id:UUID\|null}`，`null` 回根目录。文件夹不在项目所在空间时 `404 canvas_folder_not_found`。回同 transfer。 |
| `GET /api/v1/cli/folders?workspace_id=UUID` | 新建画布 + 空间成员 | `{folders[{id,workspace_id,name,created_at,updated_at}]}`。 |
| `POST /api/v1/cli/folders` | 新建画布 + 空间可写成员 | `Idempotency-Key: UUID` 即文件夹 ID，正文 `{workspace_id,name}`。同键同空间同名重放 `200`，否则 `409`。回文件夹及 `duplicate`。 |
| `PATCH /api/v1/cli/folders/{folder_id}`；`DELETE …` | 新建画布 + 空间管理员或所有者 | 改名 `{name}`；删除时其中画布回到根目录并各自前进修订号。删除回 `{folder_id,deleted:true}`。 |
| `GET /api/v1/cli/trash?workspace_id=UUID?` | 管理 | 列出本设备有授权、已删除、自己是创建者或空间管理员的画布：`{items[{project_id,workspace_id,title,revision,deleted_at}],truncated}`，按删除时间倒序最多 100 条。 |
| `POST /api/v1/cli/projects/{id}/trash/restore` | 管理 + 可管理该画布 | `{contract,expected_revision}`。使用唯一接受已删除项目的锁路径 `lockEpisodeProjectState(…, trashed=true)`，其他设备路由仍把已删除项目当作不存在。回 `canvas_project` 形状，`trashed:false`。彻底删除不在此列。 |
| `POST /api/v1/cli/projects/{id}/versions` | 编辑 | `Idempotency-Key: UUID` 即版本 ID，正文 `{name?}`，名称最长 160 字节、无控制字符，空时用时间默认名。保存当前快照，不改画布，不需要编辑锁。首次 `201`、同作者同名重放 `200`，否则 `409`。回版本信息（不含快照）及 `duplicate`。 |
| `DELETE /api/v1/cli/projects/{id}/comments/{comment_id}` | 编辑 + 作者本人或空间管理员/所有者 | 连同回复删除。回 `{comment_id,deleted:true}`，不存在 `404 canvas_version_not_found`。 |
| `GET /api/v1/cli/projects/{id}/generations?limit=1..200` | 读取 | `{project_id,generations[],records[]}`：`generations` 为本画布 `canvas_node_generations`（字段同网页 `/canvas/projects/{id}/generations`），`records` 为本账号 `generation_history` 中 `projectId` 等于本画布、未删除未进回收站的记录原文，均按时间倒序。 |

`POST …/operations` 新增两种操作，计入「编辑」：

- `project.cover`：`node_id`、可选 `item_id`。卡片须为图片或视频且该卡（或该候选）当前有可用素材，写入与网页 `cloudCoverChange` 相同的 `/cover` 值 `{type,content:"",nodeId,itemId?}`。不带 `node_id` 时删除 `/cover`，恢复自动封面。
- `project.template`：`template:bool`，置 `/isTemplate` 为 `true` 或删除该字段，不整份替换快照。`isTemplate` 因此加入通用操作可打补丁的顶层字段，网页 `operations` 也可使用。

两者与卡片操作同批提交、同一回执、可 `operation.undo`。它们不涉及卡片，按网页封面补丁的做法不检查卡片编辑锁。

创建批注（设备与网页同一段代码）现在校验 `parent_id` 必须属于同一画布，`mentioned_user_ids` 去重后最多 50 个且都须能打开该画布（空间成员；私有画布限创建者、空间管理员/所有者和画布协作者），否则 `400`。回复通知只查同画布的父批注。
