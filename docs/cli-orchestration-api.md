# IFYTV 云画布接口变更单

本单定义服务端目标契约。开发版 CLI 已接入整集计划、查询、报价和恢复。画布原生工作流的服务端要求见下节。既有契约见 [整集媒体](cli-production-api.md) 和 [云画布续做](cli-canvas-resume-api.md)。

## 公共约定

- 类型中的 `!` 为必填，`?` 为可选。`uuid`、`int`、`str`、`bool`、`enum[…]`、`array<T>` 分别为 UUID、整数、字符串、布尔、枚举和数组。`sha256` 是 64 位十六进制。响应中没有数据时数组返回 `[]`。
- 原站点设备 Bearer 负责身份。工作区、项目权限、素材关联、视频/图/配音权限和计费主体由服务端解析。查询每次检查读取权，写入及重放每次确认写权。拒绝请求也不暴露他人资源。旧视频 Key 继续支持已授权的视频功能，设备权限由现有授权页授予。
- 新式改状态或计费请求需要 `Idempotency-Key`。旧 multipart 上传继续允许省略该头，旧 `/videos` 按项目和原任务去重。在身份、项目或工作区、操作命名空间下保存规范请求摘要与响应。随机键由旧 CLI 继续支持。新客户端在首个整集计划或恢复请求前保存其 `request_id`（UUID）和请求摘要。该 UUID 就是 `Idempotency-Key`，与操作名一起索引到回执。相同键和规范内容回同一 run、任务、资产或卡。不同内容回 `409 idempotency_conflict`。规范摘要使用素材内容和有序槽位，忽略暂存 URL 的变化。回执寿命覆盖用户能恢复的项目制作周期，不随上传过期。
- 先授权并查幂等回执，再检查修订号、预算和当前卡状态，再事务内领占用、保存回执和预扣，按可重放 outbox 驱动 worker。供应商侧接受标识或可核对的请求 ID 一并持久化。上游受理未知时进入 `uncertain`，等待查询或人工对账。只有确认没有提交时才允许重新尝试，禁止靠 worker 超时重发新的付费请求。任务回写持有节点租约与 fencing token，只更新其已领取字段。用户改了受保护字段时留存输出为候选并暂停采用。
- 错误统一为 `{"error":{"code":"…","message":"…","retryable":false,"request_id":"…","details":{}}}`，仅返回脱敏业务字段。HTTP 429/503 要提供 `Retry-After`。旧 CLI 可继续只解 `code` 和 HTTP 状态。

## 开发版命令

使用原站点、设备批准和项目权限。下列变量取自计划或真实回执，`PROJECT` 可为 UUID 或同站画布链接。`REVISION` 取自快照或运行回执，保留完整整数。`PLAN` 是本地 UTF-8 的 `EpisodePlan` JSON 文件。为计划与每次恢复分别生成并保存一个 UUID。

```sh
ifytv episode validate --spec "$PLAN" --json
ifytv episode validate --spec "$PLAN" --project "$PROJECT" --authorization-id "$AUTH" --json
ifytv episode plan --project "$PROJECT" --revision "$REVISION" --spec "$PLAN" --request-id "$PLAN_REQUEST" --authorization-id "$AUTH" --json
ifytv episode status --project "$PROJECT" --episode-id "$EPISODE" --authorization-id "$AUTH" --json
ifytv episode status --project "$PROJECT" --run-id "$RUN_ID" --authorization-id "$AUTH" --json
ifytv episode status --project "$PROJECT" --request-id "$RESUME_REQUEST" --operation resume --authorization-id "$AUTH" --json
ifytv episode quote --project "$PROJECT" --run-id "$RUN_ID" --plan-hash "$PLAN_HASH" --step-id "$STEP" --authorization-id "$AUTH" --json
ifytv episode resume --project "$PROJECT" --run-id "$RUN_ID" --revision "$REVISION" --plan-hash "$PLAN_HASH" --request-id "$RESUME_REQUEST" --quote-id "$QUOTE_ID" --currency "$CURRENCY" --budget-units "$BUDGET_UNITS" --step-id "$STEP" --authorization-id "$AUTH" --json
```

查询可省略 `--episode-id` 列出项目内的整集。列表和指定 `--run-id` 的详情均可传上一页的 `--cursor`。按键查受理结果使用原 `--request-id` 和 `--operation plan|resume|render|publish`。报价和恢复可重复传 `--step-id` 指定多个步骤，省略时由服务端解析未完成步骤。恢复可传 `--quote-id`。传入新的预算时必须同时给该报价 ID、站点币种代码和非负整数额度，单位以站点为准。单条运行在 `episode_run`，列表和按键查询在 `episode_runs`，报价在 `episode_quote`。

同一设备重跑时，已知受理的键读取原运行。回执未落盘则先按键查证，默认同键不再提交 POST。`uncertain` 保留原项目、键和请求，继续查证。仅当原操作仍获授权，包括可能的首次付费，才可用 `episode plan` 或 `episode resume` 加 `--replay` 发送原键和原请求体。`not_accepted` 表明键已封闭。核对计划、费用与授权后，才可为新操作生成新键。待核实的云端操作不得回退为旧方式建单。服务端能力不足时保留现有进度和原请求 ID。

## 画布原生整集工作流

`EpisodePlan` 通过 `workflow: "canvas-native-v1"` 选择画布原生工作流，并同时提供 `canvas_phase: "draft" | "production"`。省略两个字段时沿用旧契约。草稿至少包含一个有剧本内容的场景，允许 `steps: []`。站点以当前画布修订号事务保存草稿、六个阶段分组及稳定文本卡片。草稿预检仅检查结构和本项目访问、引用权限，独立于模型目录、报价、余额和生成授权。草稿只接受计划保存和读取，不进入报价或恢复执行。

以相同 `episode_id`、更高 `plan_version` 和当前画布修订号保存 `production` 计划，将草稿续接为可生成版本，沿用各阶段分组及仍对应同一场景、镜头和素材的卡片 ID。可保留不受修改影响的用户选片和既有任务。模型不可用或报价无可验证上界时，保留卡片和已完成结果，记录具体阻塞字段或步骤；按原计划读取修订及状态。

| 分组键 | 在画布上编辑和保留的内容 |
| --- | --- |
| `script` | 文本卡保存各场剧本和台词。用 `scene_id` 将台词及分镜定位到原场景。 |
| `characters` | 图片卡保存角色、场景和道具参考图。沿用用户已选的版本，缺项用画布生图卡执行。 |
| `storyboard` | 每个镜头有独立文本卡，保留画面、机位、动作、台词及生成提示词。 |
| `images` | 分镜图片卡通过普通画布连接引用角色基准和镜头文本。生成中的提示词、模型及结果留在同卡。 |
| `video` | 视频卡用选中的分镜图或用户参考生成镜头，保留进度和最终选片。用户已有的视频卡及已采用素材直接进入时间线。 |
| `post` | 音频卡保存对白、BGM 和音效。画布时间线保存片段、裁剪、转场、音轨、字幕及封面设置。同一成片视频卡显示云合成进度和结果。 |

保存、预检、查询及执行沿用既有 `production-runs` 路由。成功处理原生请求时，`validate` 在响应顶层回显准确的 `workflow` 和 `canvas_phase`。原生 `Run` 在顶层返回相同字段和下例所示的 `canvas_layout`。

```json
{
  "groups": {
    "script": "g-script",
    "characters": "g-characters",
    "storyboard": "g-storyboard",
    "images": "g-images",
    "video": "g-video",
    "post": "g-post"
  },
  "script_node_ids": ["text-sc01"],
  "storyboard_node_ids": {"s01": "text-s01"},
  "publish_node_id": "video-final"
}
```

六个 `groups` 键均必填，值为不同的实际画布分组 ID。`script_node_ids` 至少有一个文本卡 ID。`storyboard_node_ids` 以计划的镜头 ID 为键，指向相应文本卡，未有镜头时返回 `{}`。草稿可省略 `publish_node_id`，开放的草稿使用 `planned` 或 `blocked`，提示 `fix_input` 或 `authorize`。生产计划必须分配真实成片视频卡，包含一个云合成步骤和一个依赖该合成的发布步骤。成片回执 `artifact.node_id` 必须与该卡一致。返回的分组和卡片均可从同项目快照读取。

运行详情分页时，每页都回传同一版本、画布修订号和 `canvas_layout`。原生生产预检只遇到 `model_not_available`、`voice_not_available`、`publish_not_available` 或 `capability_catalog_unavailable` 时，服务端允许保存待补卡片，返回 `status: "blocked"` 和 `plan_issues[]`。独立执行 `episode validate` 仍报告预检失败。严格报价和恢复执行要求运行没有待解决的 `plan_issues`，且客户端已用完整步骤确认渲染、发布和原始卡片 ID。视频、图片、音频和渲染步骤的卡片 ID 与文本卡、分组及原发布卡区分，发布步骤自身绑定 `publish_node_id`。

```sh
ifytv episode status --canvas-native --project "$PROJECT" --run-id "$RUN_ID" --authorization-id "$AUTH" --json
ifytv episode quote --canvas-native --project "$PROJECT" --run-id "$RUN_ID" --plan-hash "$PLAN_HASH" --authorization-id "$AUTH" --json
ifytv episode resume --canvas-native --project "$PROJECT" --run-id "$RUN_ID" --revision "$REVISION" --plan-hash "$PLAN_HASH" --request-id "$RESUME_REQUEST" --quote-id "$QUOTE_ID" --currency "$CURRENCY" --budget-units "$BUDGET_UNITS" --authorization-id "$AUTH" --json
```

- `--canvas-native` 要求读取真实原生回执。报价和执行仅适用于 `production`。恢复请求可带 `workflow: "canvas-native-v1"`，服务端按持久化计划、卡片映射、计划散列及阶段验证该字段，并保护原有请求键和账目。字段缺省时维持旧请求格式，持久化为原生工作流的运行仍须在服务端遵守原生约束。旧版站点返回缺少工作流或卡片映射的响应时，CLI 将本次原生操作视为未确认。
- 快照的可选 `production_runs[]` 为原生运行附加 `workflow` 和 `canvas_phase`，包括零步骤草稿。可选 `links[]` 继续投影步骤、镜头、卡片、当前任务和所选素材。分页完成后可通过这些 ID 与 `groups`、`nodes`、`connections` 交叉核对。没有步骤的草稿保留在 `production_runs[]`，可通过运行详情找回文本和分组映射。
- 优先采用获准使用的画布素材及已选卡片。用户提供的本地文件走现有画布上传入口，在浏览器可用并获授权时上传并落到对应图片、音频或视频卡。等候快照确认同项目的持久素材 ID，再用于 `baseline_asset_ids`、`audio_asset_id`、`reference_bindings[].asset_id` 或时间线。临时上传 ID、URL 和本地路径不作为画布素材引用。本契约不新增 CLI 附件入口。
- 生成走同一站点、同一账号真实可用的画布模型。通过实际目录选图、视频和音频能力并验证输入规格及报价。共用 Dev 网关鉴权时继续验证设备和项目授权，以及模型、真实结算能力和已批准上限。任务和当前采用结果通过正常画布协作回写在原卡，包含图像与音频的状态、错误和素材 ID。已有输入及候选保留给用户选择。未完成或不可用的步骤不生成本地替代品，也不报为画布任务成功。
- 原生 `ProductionStep` 可在目录明确发布相应能力时使用 `kind: "audio"` 生成音乐或音效，`config.role` 为 `music` 或 `sfx`，仍须检查模型规格、费用和产出音频卡。对白继续用绑定台词和音色的 `speech`。已有授权音频优先进入时间线，缺少相应能力时保留音频位置及原因。
- 发布使用画布上持续可编辑的规范时间线和已采用结果。核对字幕内容与时间、封面、转场和音轨设置。浏览器验收应直接播放原成片卡并在刷新后重复播放，也应在实播中确认字幕可见。MP4 中存在字幕轨只证明文件保有字幕。

上述原生约束为待联调的服务端契约。模型报价和原卡生成需实际验证，阶段卡片、图片与音频原卡回写及云端可编辑时间线也需配套实现和验证。

### 画布模型目录联调

修复前 Dev 实测 `GET /api/v1/canvas/channels` 返回文本 4、图片 3、视频 28，包含标准版 `mhseedance-2.0-time`。同一测试设备的 `/api/v1/cli/capabilities` 返回文本、图片和视频模型各 0，配音音色 9。只读原生草稿预检未回显 `canvas-native-v1`，CLI 返回 `canvas_workflow_unavailable`。本地配套补丁以 `ce401cb6` 为基线，含迁移 126。目录列表新增可选 `diagnostics.image`，模型详情保留 `billing_hint`。以项目预检、执行标志和可执行报价确认是否能生成。

| 范围 | 服务端改动与验收 |
| --- | --- |
| 视频 | `episode_catalog.go` 中 `episodeVideoRouteAllowed` 在共享网关鉴权启用时排除了整集视频；`episode_video.go` 已有设备、项目和账号视频 Key 的执行校验与预扣路径。核对该路径能满足共享网关、账号和项目的约束后，再发布有权执行且可报价的模型。回归覆盖无权设备、预扣失败和同键恢复。合法测试设备可发现标准 `mhseedance-2.0-time`，项目预检可接受 `720p`、`16:9`。 |
| 图片 | 本地目录按已启用渠道、账号图像 Key 和上游授权交集筛选，`diagnostics.image` 可区分渠道、Key、模型权限与账务问题。具备实际报价和硬上限的渠道可发布 `episode_image_execution: true`。执行标志为 `false` 或返回 `image_budget_unverifiable` 时保留图片卡、查原任务，等待可执行报价。仍需在 Dev 验证可计费模型的真实报价、重放和原卡回写。 |
| 文本 | 本地目录按 `kind=model`、`produces=text/plain` 返回有权使用的模型和规格。`episode_text_execution: false` 表明指定画布文本模型并回写原卡的能力仍待接入。草稿阶段可以独立保存用户或 Agent 已提供的文字。 |
| 原生回执 | 草稿预检回显 `workflow` 和 `canvas_phase`，零生成步骤下能保存分组、剧本和分镜。生产模式验证每种能力、报价及权限，重试只复用原请求和原卡。一条两分钟测试从新个人画布开始，最终核对真正生成的镜头、字幕和刷新后原卡播放。 |

#### 画布生图固定单价

画布单卡和整集生图共用以下人民币固定单价。服务端价格表按整数分配置，CLI 和 Skill 读取报价。

| 请求分辨率 | 人民币每张 | 每张分值 |
| --- | ---: | ---: |
| `1K` | `¥0.10` | `10` |
| `2K` | `¥0.15` | `15` |
| `4K` | `¥0.20` | `20` |

报价、提交校验与结算使用同一份服务端价格配置。报价绑定实际模型支持的分辨率、张数、币种、价格版本和有效期。按请求张数计算预算上限，只有成功出图才实扣，部分成功按成功张数结算，全部失败实扣为零，未使用的预算占用释放。Video 根据已接入的网关回执核对人民币单价和 `USD_1E8` 账本上限。按原请求键恢复使用原报价和账务回执。模型不支持选择的分辨率时返回参数错误。

## 共用结构与合法流转

| 结构 | 字段与约束 |
| --- | --- |
| `EpisodePlan` | `episode_id:uuid!`、`plan_version:int!`（正数）、`ratio:enum[9:16,16:9]!`、`scenes:array<Scene>!`、`entities:array<Entity>!`、`shots:array<Shot>!`、`steps:array<ProductionStep>!`。原生工作流附 `workflow`、`canvas_phase`。`Scene` 为 `scene_id:str!`、`order:int!`、`script:str!`。`Entity` 为 `entity_id:str!`、`kind:enum[character,location,prop]!`、`version:int!`、`baseline_asset_ids:array<uuid>!`、`voice_id:str?`、`description:str!`。`Shot` 为 `shot_id:str!`、`scene_id:str!`、`order:int!`、`duration_ms:int!`、`description:str!`、`target_node_id:str?`、`reference_bindings:array<Binding>!`、`lines:array<Line>!`、`generation_spec:object?`。编号唯一，依赖无环。`Line` 为 `line_id:str!`、`character_id:str!`、`text:str!`、`start_ms:int!`、`end_ms:int!`、`voice_id:str?`、`audio_asset_id:uuid?`。 |
| `ProductionStep` | `step_id:str!`、`kind:enum[image,speech,video,render,publish]!`（原生生产计划另可用 `audio`，当前站点预检对其一律返回 `model_not_available`）、`depends_on:array<str>!`、`entity_id:str?`、`shot_id:str?`、`line_id:str?`、`config:object!`、`output_slots:array<str>!`。生图 `config` 固定模型、画幅、提示词和引用；语音绑定实际音色和对白 ID；视频绑定镜头与模型设置、`dialogue_mode:enum[native,reference_audio,external_track]`；需要口型处理时明确要求支持该能力。渲染与发布显式依赖已采用结果。服务端按该能力版本校验 `config`，拒绝无效依赖和重复写卡。 |
| `Binding` | `entity_id:str!`、`version:int!`、`kind:enum[image,speech,video]!`、`slot:int!`（同类型内从 1 开始）、`asset_id:uuid?`、`from_step_id:str?` 和 `output_slot:str?`。资产 ID 与步骤输出二选一，选步骤时两个字段均必填。解析后核对真实资产、校验和、权限和输入顺序。多个引用同一角色时复用已接受版本。 |
| `Run` | `run_id:uuid!`、`episode_id:uuid!`、`plan_version:int!`、`plan_hash:sha256!`、`project_id:uuid!`、`revision:int!`、`status:str!`、`next_action:object!`、`steps:array<Step>!`、`billing:object!`、`artifact:object?`、`next_cursor:str?`。尚无步骤或账目时分别返回 `steps: []` 和 `billing: {}`。`succeeded` 必须带 `artifact`，包含 `node_id:str!`、`asset_id:uuid!`，可附 `sha256`、`duration_ms`。步骤有 `step_id`、`kind`、`shot_id?`、`node_id?`、`task_id?`、`attempt:int`、`status`、`output_asset_ids[]`、`error?`。`next_action.type` 为 `execute`、`poll`、`reconcile`、`authorize`、`fix_input`、`review` 或 `done`，可附 `step_ids[]`、`poll_after_seconds`。 |
| `Job` | `task_id:uuid`、`status`、`kind:enum[image,speech,video,render,quality]`、`phase?`、`progress?:int`（0–100）、`error_code?`、`node_id?`、`assets[]`、`billing_status?`。成功仅在成品持久化后公布。 |
| 整集状态机 | `planned → running` 或 `blocked`。`running → blocked`、`succeeded`、`failed` 或 `canceled`。`blocked → running` 或 `canceled`，需排除阻塞或批准后恢复。整集终态不可逆，同次运行重读返回原结果。只有整集媒体持久化且画布发布回执完成才是 `succeeded`。发布失败保留原渲染，运行进入 `blocked`。修订后新版本仅复用规范输入摘要相同且输出仍可访问的成功步骤。取消先停止安排新步骤，已受理项保留任务与计费对账，可继续在取消运行中查询。 |
| 步骤与任务状态机 | `queued → submitting → running → saving → succeeded`。发生确证错误时允许活动阶段到 `failed`。`submitting/running → uncertain` 时只对账，再回 `running` 或走 `saving/failed`。只有可证明未提交的 `queued/submitting` 可转 `canceled`。上游实际取消时允许 `running → canceled`。生产步骤还可为 `waiting_dependencies`、`blocked` 或 `reused`，这些状态不创建 Job。复用保留原任务与资产。等待超时只出现在客户端响应。 |
| 上传状态机 | `staged → attached` 或 `expired`，附件绑定任务或生产记录后，临时 URL 到期不改变已接收任务。 |
| 计费状态机 | `reserved → charged/released/uncertain`，`uncertain → charged/released`，已扣后的退款记 `refunded` 并给原流水。预算校验以整数最小单位与币种处理，含已结算、预扣和未明确金额。当上界无法证明时拒绝硬预算内的新建。 |

## P0 全自动链路

| 方法与路径 | 用途与请求字段 | 响应字段 | 状态机与幂等 | 主要错误码 | 旧接口兼容 |
| --- | --- | --- | --- | --- | --- |
| `GET /api/v1/cli/workspaces` | 读取设备身份可写工作区。无请求体。 | `workspaces[{id:uuid,name:str,kind:enum[personal,team],can_create_project:bool}]`、`default_workspace_id?`。 | 只读。 | `device_unauthorized`、`canvas_workspace_scope_required`。 | 保留旧客户端的团队过滤行为。 |
| `POST /api/v1/cli/projects/personal`；`POST /api/v1/cli/projects` | 按身份建个人画布，或在明确提供的团队建画布。`title:str!`，团队另有 `workspace_id:uuid!`，个人不传。 | `project_id`、`workspace_id`、`workspace_kind`；增量可带 `revision`。首次 201，重放 200。 | 项目创建事务只执行一次。键作用域按账号、工作区和创建动作。 | `workspace_not_writable`、`workspace_quota_exceeded`、`idempotency_conflict`。 | 保留已有路径和 JSON，原 CLI 继续可用。 |
| `GET /api/v1/canvas/channels` | 网页画布已发布的模型目录。`ifytv canvas models` 向所选站点发无凭据 GET。 | 现有站点响应 `channels[{id,capability,models:[{model,display_name,params}]}]`（另有网页渠道配置）。CLI 输出 `canvas_model_catalog:{source:"site_publication",channels:[...]}`，仅保留渠道标识、能力和模型字段。 | 只读。设备执行资格以 `/api/v1/cli/capabilities` 和项目预检为准。 | CLI 对无效目录结构返回错误。 | 复用现有网页接口。`ifytv models` 继续使用 `/api/v1/models`。 |
| `GET /api/v1/cli/capabilities?kind=&q=&accepts=&produces=&cursor=&limit=`；`GET /api/v1/cli/capabilities/{kind}/{id}` | 按设备查可用模型、镜头节点、工作流模板和音色。搜索 `kind:enum[model,node,template,voice]?`，`q:str?`，`accepts/produces:str?`，`limit:int?`（1–100），`cursor:str?`；详情路径必填 kind/id。 | 搜索 `items[{id,kind,title,input_types,output_types,available,billing_hint}],next_cursor?,catalog_version`。详情回显 `id`、`kind`，并提供 `input_schema`、`output_schema`、`limits`（时长、画幅、参考槽位、语言）、`features`、`schema_version`。只公布此身份可见的能力。 | 只读，游标绑定权限和目录版本。 | `invalid_filter`、`capability_not_found`、`catalog_changed`。 | 保留 `/api/v1/models` 和 `/api/v1/cli/media/capabilities` 的旧投影。先通过新列表筛选，再用详情严格验参。音频参考、口型处理和配音能力分别声明。 |
| `GET /api/v1/cli/projects/{project_id}/snapshot` | 读完整一致画布。`cursor:str?`。 | 兼容现有 `revision`、`can_edit`、`groups`、`nodes`、`connections` 与 `next_cursor`。增量 `production_runs[]` 与 `links[]` 投影各 `shot_id`、`step_id`、`node_id` 以及选片、资产与可查任务 ID。 | 只读，游标绑定同一版本、用户和项目。 | `cli_grant_required`、`canvas_project_not_found`、`canvas_snapshot_changed`。 | 原快照解析格式和状态保持原样，旧 CLI 忽略新字段。不返回 UI 私有插件配置或签名地址。 |
| `POST /api/v1/cli/projects/{project_id}/media/uploads`；`GET /api/v1/cli/projects/{project_id}/media/uploads/{upload_id}`；`GET /api/v1/cli/projects/{project_id}/assets/{asset_id}/download` | 上传 multipart `file:bytes!`，可带 `sha256`、`role:enum[baseline,reference,shot,dialogue,final]?`。检查项目关联后取暂存对象或正式素材字节。 | 上传 `url`、`media_type`、`size`；新增 `upload_id`、`sha256`、`expires_at`。暂存 GET 支持 Range 探测。正式素材返回完整同站 200、长度、MIME 和 `X-IFYTV-Asset-SHA256`。 | 按上传状态机。上传键或项目内内容摘要去重，同权且同内容才复用。GET 只读。 | `invalid_reference`、`media_type_unsupported`、`payload_too_large`、`canvas_asset_not_found`、`canvas_reference_expired`、`cli_grant_required`。 | 保留 multipart `file` 和原 URL 命名，原客户端不传摘要也能用。旧读取不改变 Range 规则。 |
| `POST /api/v1/cli/projects/{project_id}/media/tasks`；`GET /api/v1/cli/projects/{project_id}/media/tasks/{task_id}`；`GET /api/v1/cli/projects/{project_id}/media/tasks/{task_id}/download` | 生图 `kind:image`、`model:str!`、`ratio:str!`、`prompt:str!`、`references:array<str>?`、`reference_sha256:array<sha256>?`；配音 `kind:speech`、`voice:str!`、`text:str!`、`emotion:str?`。可选新字段 `step_id`、`run_id` 关联整集，支持从批准计划解析引用。按任务 ID 查询和取 PNG/MP3。 | 既有 `task_id`、`kind`、`status`、`phase?`、`progress?`、`error_code?`，新版可补 `asset_id`、`sha256`、`duration_ms?`。下载维持同站完整字节。 | 按任务与计费状态机。POST 按已受理任务重放，GET 只读。 | `media_capability_unavailable`、`invalid_reference`、`insufficient_balance`、`provider_failed`、`idempotency_conflict`。 | 内部活动状态继续映射成旧 `queued/running/succeeded/failed`，此前任务仍可在模型下架后取回。 |
| `POST /api/v1/cli/projects/{project_id}/runs`；`POST /api/v1/cli/projects/{project_id}/continuations`；`GET /api/v1/tasks/{id}`；`GET /api/v1/tasks/{id}/download`；`POST /api/v1/cli/projects/{project_id}/videos` | 普通单镜或按版本补镜。续做 `expected_revision:int!`、`target_node_id:str?`、`spec:object!`、`reference_names:array<str>!`。`spec` 保留 `model/mode/prompt/duration/ratio` 与有序 `images/audio/videos`。成片写回 `task_id:uuid!`。 | 老创建回 `id`、`status`、`project_id`、`node_id`。查询同原任务，下载原 MP4，回写返回 `project_id`、`node_id`、`asset_id`、`duplicate`。 | 按任务与计费状态机。续做事务按项目和节点领取，有原任务回执优先复用。回写按项目、原任务与卡去重。 | `canvas_revision_changed`、`canvas_node_not_resumable`、`canvas_reference_expired`、`canvas_asset_daily_limit`、`quota_exceeded`、`task_not_found`。 | 普通单镜原样保留。旧 `queued/submitting/processing/succeeded/failed` 保持，现代任务详情才暴露扩展状态。浏览器关闭时由 worker 完成原卡和协作通知。 |
| `POST /api/v1/cli/projects/{project_id}/production-runs/validate` | 以设备批准和项目权限预检 `plan:EpisodePlan!`，校对模型及版本化配置、项目素材、引用、时长和输入槽。预检只读。 | 200 返回 `{project_id,valid:bool,errors:[{path,code,message?}],catalog_version?}`。通过时错误数组为空。字段不合法时以结构化错误定位。 | 无队列、上传或扣费，未设置幂等头。使用站点当前目录。 | `cli_grant_required`、`device_unauthorized`、`invalid_spec`。 | 旧站点继续使用离线预检和已有单镜模型目录。 |
| `POST /api/v1/cli/projects/{project_id}/production-runs` | 写入整集计划，按 `expected_revision:int!`、`plan:EpisodePlan!` 创建可恢复草稿。服务端固定剧本/分镜/角色/场景/道具关联并生成真实卡片 ID，只写计划，无模型扣费。 | 201 返回 `Run`，初始 `planned`，附最新修订号及每镜节点。已受理同键重放返回 200。 | 按整集状态机。事务唯一约束 `(project_id,episode_id,plan_version)`。同修订号 CAS 写卡，只覆盖此计划负责且未受保护的实体。 | `canvas_revision_changed`、`plan_invalid`、`plan_version_conflict`、`cli_grant_required`。 | 新路由。沿用现有画布数据和协作机制。旧 CLI 仍可逐镜。 |
| `POST /api/v1/cli/projects/{project_id}/production-runs/{run_id}/quote` | 为 `plan_hash:sha256!` 的未完成操作估价，报价绑定账号、付款方、规范参数和本次步骤，可选 `step_ids:array<str>?`，包含模型、时长、音频和出片成本。 | 200 返回 `quote_id`、`plan_hash`、`currency`、`lines[{step_id,max_units?,estimate_kind}]`、`max_total_units?`、`expires_at`（RFC 3339）。`estimate_kind` 为 `exact`、`upper_bound` 或 `unknown`。已定价行的 `max_units` 为非负整数。只要有 `unknown`，该行省略 `max_units`，整份报价省略 `max_total_units`。 | 只估价，无预扣，CLI 无需发送 `Idempotency-Key`。 | `plan_version_conflict`、`quote_unavailable`。 | 新路由。旧目录依然可用，旧 CLI 只有用户提供的可验证费用依据时才承诺上限。 |
| `POST /api/v1/cli/projects/{project_id}/production-runs/{run_id}/resume` | 开始或继续尚未完成的整集。`expected_revision:int!`、`plan_hash:sha256!`、`quote_id:uuid?`、`budget:{currency:str,max_total_units:int}?`、`step_ids:array<str>?`。继续原阶段或显式选择缺失步骤。含新付费操作时必须有仍有效的报价和已批准的额度，可继承同账号已批准且覆盖当前计划的额度。已选产物、在途任务和待对账项不进入新付费提交。 | 202 返回 `Run` 与 `next_action`，必要时给 `blocked_steps[]`。已受理同键重放返回 200。 | 整集、任务和计费状态。键只表示一次开始或恢复动作。生产步骤另以 `(run_id,step_id,attempt)` 去重，新旧 CLI 和网页侧共享项目节点占用与 fencing。事务内同时核对实扣净额、预扣、未结算上界和本次增量。只有确证失败、允许重试并有报价授权才开新尝试。 | `quote_expired`、`budget_exceeded`、`budget_unverifiable`、`canvas_revision_changed`、`run_pending_reconciliation`、`idempotency_conflict`。 | 新路由，调用既有生图、配音、视频状态和结算逻辑，不建立第二份收费系统。 |
| `GET /api/v1/cli/projects/{project_id}/production-runs/{run_id}`；`GET /api/v1/cli/projects/{project_id}/production-runs?episode_id=&request_id=&operation=&cursor=` | 观察原任务和按业务身份找回运行。列表可用 `episode_id:uuid?` 过滤，列表和详情可用 `cursor:str?` 翻页。按键查询只传 `request_id:uuid!` 与 `operation:enum[plan,resume,render,publish]!`，不分页。`not_accepted` 仅在有拒绝回执、无已受理记录且已封闭该键的迟到请求时返回。存疑返回 `uncertain`。 | 200 返回 `Run` 或 `{items:array<Run>,next_cursor?}`。按键查询加 `lookup_state`。`accepted` 时 `items` 只含一条匹配的运行，必带 `receipt:{request_id:uuid,operation:str,run_id:uuid,request_sha256:sha256}`。`not_accepted` 或 `uncertain` 时 `items: []`，省略 `receipt`。三种均省略 `next_cursor`。`billing` 汇集项目权限内该运行的预扣、实扣、退款和不确定记录。 | 只读，推进归 worker。先确认受理回执可匹配原请求。若恢复后本地完全丢失，通过云项目和 `episode_id` 定位。 | `run_not_found`、`cli_grant_required`、`snapshot_changed`。 | 新路由，不改变旧任务保留期与查询约定。 |
| `POST /api/v1/cli/projects/{project_id}/production-runs/{run_id}/renders`；`GET /api/v1/cli/projects/{project_id}/production-runs/{run_id}/renders/{render_id}`；`GET /api/v1/cli/projects/{project_id}/production-runs/{run_id}/renders/{render_id}/download` | 依据有序已采用片段和持久音轨渲染。`plan_hash:sha256!`、`clips:array<{shot_id,asset_id,in_ms,out_ms,transition_ms?}>!`（`transition_ms` 为 100–2000 毫秒淡入淡出，不缩短时间线）、`audio_tracks:array<{asset_id,start_ms,end_ms,role}>!`、`captions:array<{text,start_ms,end_ms}>!`、`format:enum[mp4-h264-aac]!`。可在 `resume` 的末步骤由 worker 创建。 | `render_id`、`Job`，成功时 `asset_id`、`sha256`、`duration_ms`。下载完整 MP4。 | 按任务状态机。按运行和规范时间线摘要去重。渲染重试排除上游图、音、视频任务。 | `render_input_missing`、`timeline_invalid`、`output_format_unsupported`、`render_failed`。 | 保留本地 `episode export`。已存在的用户编辑轨仅在本次请求授权范围内使用。 |
| `POST /api/v1/cli/projects/{project_id}/media/episodes` | 回写云画布成片。旧 `title:str!`、`video_url:str!`、`video_sha256:sha256!`。新版允许用 `render_id:uuid` 替换 `video_url`，可带 `run_id`、`expected_revision`、`target_node_id`。同一计划有明确成片卡时更新原卡。 | `project_id`、`node_id`、`asset_id`、`duplicate`，返回已落地的项目媒体，刷新可播放。 | 任务 `saving → succeeded`，发布回执独立于上传。相同运行版本与摘要复用同一成片卡。 | `canvas_revision_changed`、`canvas_node_not_resumable`、`canvas_asset_daily_limit`、`idempotency_conflict`。 | 保留旧完整 MP4 上传回写和 `publish_episode`。方案上线后逐步支持传渲染回执，旧客户端无需改变。 |

按键查询的 `receipt.request_sha256` 使用服务端首次受理的原始 JSON 请求体字节计算 SHA-256，摘要输入限于请求体。客户端用本机待确认记录核对该摘要。服务端原有规范化参数摘要另行存储，并继续用于幂等判定。回执的操作、请求键和运行 ID 必须与所查对象对应。

## P1 稳定性与质量

| 方法与路径 | 用途与请求字段 | 响应字段 | 状态机与幂等 | 主要错误码 | 兼容处理 |
| --- | --- | --- | --- | --- | --- |
| `GET /api/v1/cli/projects/{project_id}/library`；`POST /api/v1/cli/projects/{project_id}/library`；`POST /api/v1/cli/projects/{project_id}/library/{entity_id}/attach` | 列出同一项目各集可用的角色、场景和道具母版，可按 `kind:enum[character,location,prop]?`、`q:str?`、`cursor:str?` 筛选。登记或更新用 `entity_id:str!`、`kind!`、`name:str!`、`aliases:array<str>!`、`description:str`、`baseline_asset_ids:array<uuid>!`、`voice_id:str?`。挂载请求只传 `version:int!`。 | 列表 `{project_id,items,next_cursor?}`。写操作 `{project_id,item,duplicate?}`，其中 `item` 回显实体字段及正整数 `version`。挂载返回该项目已获准引用的 `baseline_asset_ids`。 | 列表只读。写作业用 `Idempotency-Key`，按项目和账号隔离。历史版本可读；登记新版本和挂载为独立操作。 | `canvas_library_unavailable`、`cli_grant_required`、`asset_not_found`、`library_version_not_found`、`idempotency_conflict`。 | 项目原有媒体引用仍有效。登记和挂载都检查当前项目与素材许可。 |
| `PATCH /api/v1/cli/projects/{project_id}/production-runs/{run_id}/edits` | 允许局部修订并保护人工作品。`expected_revision:int!`、`base_plan_hash:sha256!`、`changes:array<{op,target_id,value}>!`。`op` 限 `patch_shot`、`select_asset`、`attach_baseline`。 | `{run:Run,invalidated_steps:array<str>,reused_steps:array<str>}`。新计划散列及版本在 `run`，复用集合与受影响集合互斥。 | 新版本从 `planned` 开始。CAS 及键重放。后续仅为需要执行的步骤报价、恢复。 | `canvas_revision_changed`、`asset_selection_conflict`、`node_edit_locked`。 | 仍可用网页编辑。保护已选结果及用户保存轨。 |
| `GET /api/v1/cli/projects/{project_id}/production-runs/{run_id}/events?after_seq=&limit=` | 增量读状态和成本。`after_seq:int?`（非负），`limit:int?`（1–200）。 | `events[{seq,type,step_id?,node_id?,task_id?,delta}],next_seq?,snapshot_required`。 | 只读。单 run 单调事件序号，断线可全量刷新。只投影权限可见的 整集、任务和计费状态。 | `cursor_expired`、`cli_grant_required`。 | 保留轮询和网页原协作通知。 |
| `POST /api/v1/cli/projects/{project_id}/production-runs/{run_id}/checks`；`GET /api/v1/cli/projects/{project_id}/production-runs/{run_id}/checks/{check_id}` | 对已采用成品做可重复审核。`asset_id:uuid!`、`check_types:array<enum[decode,captions,alignment,lipsync,voice]>!`、`lines:array<Line>?`、`timeline_hash:sha256!`。 | `{project_id,run_id,check_id,asset_id,timeline_hash,status,items:[{line_id?,shot_id?,type,status,reason?,evidence_asset_ids:array<uuid>}]}`。审核状态 `pass/fail/unverified`，能力不足标 `unverified`。 | 按任务状态机。按素材、时间轴和审核器版本幂等。审核只记录结果。 | `check_capability_unavailable`、`timeline_invalid`、`asset_not_found`。 | 逐句人工验收仍可用。模型支持与质量结果分开。 |

## P2 宿主入口

| 方法与入口 | 用途与请求字段 | 响应字段 | 状态机与幂等 | 主要错误码 | 兼容处理 |
| --- | --- | --- | --- | --- | --- |
| `ifytv mcp` 的 `tools/list` 与 `tools/call`（stdio） | 提供 `capabilities_search`、`capabilities_get`、`canvas_inspect`、`canvas_list`、`canvas_access`、`episode_status`、`episode_quote` 与 `episode_validate`。云端工具需要原站点已批准的 `authorization_id`。本地预检接收内嵌计划 JSON。 | 结构化运行、目录、快照、报价或预检结果。字段沿用 CLI。 | 查询与预检只读。报价记录费用估算，不预扣。 | 对应 CLI 业务错误与 JSON-RPC 参数/协议错误。 | CLI 和 Skill 继续处理设备授权、制作和修订。 |

云端制作和修订继续走 CLI。stdio MCP 复用同一设备授权和 JSON 回执，为具备 MCP 工具发现能力的宿主提供查询。DramaClaw 的 `docs/zh/guides/local-agent-mcp.md` 区分只读目录、业务工具和底层本机 REST。Comfy MCP 的 `src/comfy_mcp/server.py` 提供模板筛选与深查 schema。其本地节点查询为 `nodes(action="search")`，Cloud 市场使用 `search_nodes`。[DramaClaw 本地入口](https://github.com/dramaclaw/dramaclaw/blob/e04b4d5b63e9f3be659ef5b497f8e30d5ccb8799/docs/zh/guides/local-agent-mcp.md#L5-L56) · [Comfy 模板搜索](https://github.com/Comfy-Org/comfy-mcp/blob/6c438809aca588e9b1cf31ab023d148399338d10/src/comfy_mcp/server.py#L10951-L11007) · [Comfy 本地节点](https://github.com/Comfy-Org/comfy-mcp/blob/6c438809aca588e9b1cf31ab023d148399338d10/src/comfy_mcp/server.py#L12023-L12059) · [Comfy Cloud 节点 Skill](https://github.com/Comfy-Org/comfy-skills/blob/88116d739487ade507ef41e711c4fbd71ed77ac9/claude-code/skills/search-nodes/SKILL.md#L8-L14)
