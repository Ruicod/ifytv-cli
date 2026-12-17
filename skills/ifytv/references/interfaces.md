# 当前 CLI 接口与字段

以开发分支源码的帮助和当前站点回执为准。命令的 `--json` 让 stdout 成为单个 JSON 对象。stderr 是运行进度。即使命令失败也解析 stdout，因为它可能包含原任务或卡片。检查退出码，错误用 `error.code`、`error.message`、可选 `error.http_status`，任务本身的原因用顶层 `error_code`。状态和百分比缺失时标为未知。本参考里的 `state/*` 字段由 Agent 写入，不能加入 CLI 的严格 JSON 规格。

命令中的 `AUTH` 是本次 `authorization_id`，`PROJECT` 是原站点画布链接或项目 UUID，`PROJECT_ID` 只取项目 UUID，`TEAM` 来自可写队伍列表，`REVISION`/ `NODE` 来自最新快照。 `ASSET` 和 `TASK` 分别取素材和任务 UUID，`KIND` 取原素材任务的 `image` 或 `speech`。运行名分别取状态里的本次步骤、建画布和发布运行名。`SPEC` 是当前素材或视频规格，`EPISODE_SPEC` 是导出规格。 `SNAPSHOT`、`OUT`、`FINAL` 取作品记录里的快照、素材/片段和成片路径。

| 用途 | 回执关键字段 |
| --- | --- |
| `--version` 或 `--help` | `version` 或 `help` |
| `auth login/status/wait` | `status`、`source`、`authorization_id`，待授权时可有 `authorization_url` 和 `user_code` |
| `models` | `models[]`，包含 `id`、`modes`、`ratios`、实际时长和按类型的素材限制。是站点公开目录，账号权限仍以提交及媒体能力校验为准。 |
| `media capabilities` | `media_capabilities.image_models`、`voices[{id,name}]`、`publish_episode` |
| `canvas workspaces` | `workspaces[{id,name,kind,can_create_project}]`，响应已过滤可写团队 |
| `canvas create` | `project_id`、`workspace_id`、`workspace_kind`、`project_url` |
| `canvas inspect` | 无 `--out` 时是 `canvas`。带 `--out` 时从回执的 `path` 读完整快照文件，顶层另有 `bytes`。已有文件不会被覆盖。 |
| `canvas fetch` | `project_id`、`asset_id`、`path`、`bytes`。验证服务端 SHA-256 和 MIME 对应扩展名。 |
| `canvas list` | `canvas_projects.items[{project_id,workspace_id,title}]`、`next_cursor`。只列这台设备已获项目授权的画布。 |
| `canvas access` | `canvas_access` 含 `contract`、`revision` 和 `permissions{read,edit,attach,manage,share,purge,run_media[],operation_types[]}`。 |
| `canvas edit/edit-status` | `canvas_edit` 含 `operation_id`、新 `revision`、`results[{op_id,affected_ids}]`、`duplicate`。 |
| `canvas upload` | `canvas_upload{upload_id,kind,media_type,sha256}`，顶层 `status: staged`。 |
| `canvas rename/trash` | `canvas_project{project_id,title,revision,trashed}`。 |
| `canvas members` | `canvas_share{visibility,can_manage,created_by,members[],available_members[]}`，成员含 `user_id,username,display_name,role,workspace_role`。 |
| `canvas member-add/member-remove/visibility` | `canvas_share` 为新增的成员、`{user_id,removed}` 或 `{project_id,visibility}`，顶层 `status: succeeded`。 |
| `canvas shares/share-create/share-update/share-revoke` | `canvas_share` 为 `shares[{id,project_id,allow_copy,expires_at,view_count,revoked_at,created_at}]` 或单条分享。只有 `share-create` 返回 `share_path` 和 `share_url`。 |
| `canvas share-copy` | 顶层 `project_id`、`workspace_id`、`workspace_kind`、`project_url`。同一 `--request-id` 重发返回原副本。 |
| `canvas purge` | `canvas_share{project_id,purged}`，顶层 `status: succeeded`。 |
| `canvas douyin-publish/douyin-status` | 投稿须带 `--request-id UUID`。同一请求号和同一内容返回原投稿。`canvas_share{publish_id,project_id,status,title,visibility,allow_download,item_id?,error_message?}`，`status` 为 `publishing`、`success`、`failed` 或 `uncertain`。回执丢失时优先用 `douyin-status --request-id` 查询。 |
| `canvas changes` | `canvas_changes{project_id,revision,changes[{revision,operation_id,author_name,undo_of?,nodes[],connections[],created_at}],next_revision,has_more}`，按修订号升序，最多 200 条。 |
| `canvas versions` | `canvas_versions.versions[{id,project_id,name,creator_name,revision,node_count,connection_count,created_at}]`，不含快照正文。 |
| `canvas restore` | 与 `canvas rename/trash` 相同的 `canvas_project` 回执，`revision` 为恢复后的新修订号。 |
| `canvas comments/comment/comment-resolve` | 列表回 `canvas_comments.comments[]`，写入回 `canvas_comment{id,project_id,author_name,content,node_id?,parent_id?,resolved,created_at}`。 |
| `canvas comment-delete` / `folder-delete` | `canvas_manage.deleted{kind,id}`。删除文件夹需要工作区管理、画布管理和彻底删除授权，原文件夹内的画布回到根目录。 |
| `canvas copy` | `canvas_manage.copy{project_id,source_project_id,workspace_id,workspace_kind,title,duplicate}`，顶层 `project_id` 为副本。需「新建画布」授权。 |
| `canvas transfer/move` | `canvas_manage.placement{project_id,workspace_id,folder_id,title,revision}`。跨团队转移需「新建画布」「画布管理」「分享与成员」授权，移动需「编辑」授权。 |
| `canvas pin` | `canvas_manage.pin{project_id,pinned}`，不改修订号。 |
| `canvas folders/folder-create/folder-rename` | `canvas_manage.folders[]` 或 `canvas_manage.folder{id,workspace_id,name,created_at,updated_at}`。需「新建画布」授权，改名删除需团队管理员。 |
| `canvas cover/template` | 与 `canvas edit` 相同的 `canvas_edit` 回执。 |
| `canvas trash-list` | `canvas_manage.trash{items[{project_id,workspace_id,title,revision,deleted_at}],truncated}`，最多 100 条。需「管理」授权。 |
| `canvas restore-trash` | `canvas_project` 回执，`trashed: false`。 |
| `canvas version/version-create` | `canvas_manage.version`，字段同 `canvas versions` 单项，新建另有 `duplicate`。 |
| `canvas history` | `canvas_manage.history{project_id,generations[{generation_id,node_id,kind,status,task_id,created_at,updated_at}],records[{id,data,updated_at}]}`，`records` 是本账号同步的生成记录原文，按更新时间倒序。 |
| `account usage` | `account_usage.storage{tier,used_bytes,limit_bytes,daily_used,daily_limit}` 和 `audio{unlimited,daily_limit,used_today}`。 |
| `canvas quote` | `node_quote{quote_id,kind,currency,max_units,expires_at,input_sha256}`，图片另有 `price`。 |
| `canvas generate/run-status` | `node_run{run_id,kind,status,task_id?,asset_ids[],error_code?,billing_status?,charged_units?,duplicate}`，顶层 `status` 同步。 |
| `media generate/fetch` | `task_id`、`status`、`path`、`bytes`，按需有 `phase`、`progress`、`error_code`。`generate` 提交后等待并下载，`fetch` 用项目、原种类与任务 ID 恢复。 |
| `video create/status/wait/download` | `task_id`、状态/阶段，在已有运行记录可解析时有 `project_id` 与 `node_id`。下载另有 `path`、`bytes`。`wait --run` 可试保存原卡；`wait --task` 本身不定位原卡。 |
| `canvas import` 或 `media publish` | `project_id`、`node_id`、`project_url`，按操作给 `asset_id`、`duplicate`。 |
| `episode check/export` | `status: ready` 或 `status: succeeded`，合成回执含 `path`、`bytes`、`duration_ms`、`shot_count`。 |

## 鉴权与定位

开发版 CLI 默认连接 `https://www.ifytv.cn`。设置 `IFYTV_BASE_URL` 可选择其他站点。已有画布和任务沿用原站点及其授权，设备凭据按站点保存。查看官网画布模型用 `ifytv canvas models --json`。开放 `/api/v1/models` 的视频 API 站点可用 `ifytv models --json`。

`--run` 适用于本机原视频运行。跨设备已有任务 UUID 时优先 `--task`，两者不能同用。设备授权首次使用时让用户在自己的浏览器核对设备码与账号。若 `source: environment`，`IFYTV_API_KEY` 已覆盖设备登录。仅在原任务使用这个 Key 且动作为其已授权的视频操作或导入时，省略 `--authorization-id`。需要快照、建画布或媒体能力时，在不继承该环境覆盖的子进程中以原账号完成设备批准，保留用户配置和 Key。带 `--authorization-id` 时不能同时向该进程传 Key。快照 `revision` 是无符号 64 位整数，读取和复写时保留全部数字，避免用 JavaScript Number 表示。

### 画布操作与权限

给定 IFYTV 画布链接时，用同站点、同设备授权把它解析为 `PROJECT`。先读整张快照，再按卡片、连线和素材的稳定 ID 定位用户要求的部分。用户要确认画面、声音或现有成片时，按需用已授权的资产 ID 取回文件。没有提供链接且用户要求检查已有项目时，先用 `canvas list` 按标题在已授权画布里找。找不到或有多个候选时向用户取得链接。用户明确要求新建或从零生成时才新建。

```sh
ifytv canvas list --query "$TITLE" --authorization-id "$AUTH" --json
ifytv canvas access --project "$PROJECT" --authorization-id "$AUTH" --json
ifytv canvas inspect --project "$PROJECT" --authorization-id "$AUTH" --json
ifytv canvas fetch --project "$PROJECT" --asset "$ASSET" --out "$OUT" --authorization-id "$AUTH" --json
```

`canvas.can_edit: false` 时完成可读的部分，并报告编辑所缺的项目权限。`true` 时还要看 `canvas access`。权限有两层，互不替代。

| 层 | 怎么授予 | 缺失时的表现 |
| --- | --- | --- |
| 项目授权 | 用户打开回执里的 `authorization_url`（`/cli?project=…`）允许这张画布 | `cli_grant_required`，`canvas list` 里也看不到该画布 |
| 设备范围 | 用户在网页批准设备。页面可能一次授予多项权限，以实际授权和服务端返回为准 | `permissions.edit`、`attach`、`manage`、`share` 或 `purge` 为 `false`、`run_media` 缺对应类型，写入返回 `forbidden`、`canvas_share_scope_required`、`canvas_purge_scope_required` 或 `media_authorization_required` |

`operation_types` 列出当前可提交的操作类型，`run_media` 列出可在单卡生成的媒体类型。设备范围不足时说明缺项。重新登录需要用户同意，之后用新的 `authorization_id`。模型运行另核对模型范围、执行能力和报价。不要把账户能查看的其他项目或公开目录当成本次动作的授权。

快照里卡片和分组带 `position{x,y}`、`size{width,height}`，卡片另有网页已选的 `settings`。协作冲突时重读版本并对比用户最新修改。上传、生成和恢复始终使用原项目。

### 分镜草稿推送

用户在其他工具完成前期制作，选择推送后才连接 IFYTV。原稿、质检和版本档案留在原工具。只把本次选定的内容新增到目标画布。不会运行模型。没有推送要求时不要创建画布。

1. 由用户控制的本机按上文固定站点、设备批准 ID 和画布。用指定链接，缺链接时用固定运行名新建个人画布，用户明确要求团队才选团队。新建后保存 `project_id` 和 `project_url`。对方只通过受限 MCP 或交付 JSON 接入，普通设备凭据留在本机。
2. 每集每场使用独立的 ID 前缀。导演方案、剧本台词、全剧素材清单、分场时长总览、分镜版本和质检记录分别用文本卡。角色、场景、道具各用图片卡的 `prompt`。角色音色用音频卡的 `settings.audioVoice`，台词用 `voiceText`。每段视频用视频卡的 `prompt`、`settings.model/size/vquality/seconds`，时长必须为 1–15 的整数秒。按原稿建组、定位和连线。不要把占位图、音色名称或待补提示词标成已生成素材。
3. 文件格式见下节。仅可使用 `group.create`、`node.create`（`text/image/audio/video`）、`connection.create`、`asset.attach`。分组和卡片必须给稳定 ID，卡、组、线的 ID 不能冲突。现有卡可作为来源，连线目标和挂载目标必须是本批前面新建的卡。引用本项目已有 `asset_id` 或由本机把用户选定的参考文件上传至同一项目后得到的 `canvas_upload.upload_id`。音色 ID 和音频文件 ID 不通用。没有匹配项就在卡片标题标明待补。
4. 每批 1–64 个操作。按场次拆批，同一画布串行提交，每批保存文件、原修订号、请求 UUID 和回执。预检返回 `ready` 表示通过本地规则和项目权限检查，服务端仍会校验图结构、素材归属和锁卡。只有明确选择推送后才执行 `--apply`。后续批次用上一批的 `canvas_edit.revision`。完成后交付 `project_url`、已写入的场次和待补素材，停止。

以下是本机命令。先读取权限，`REV` 取 `canvas_access.revision`。如有新参考文件才执行上传，把上传 ID 填入草稿后再预检。每次提交前保存唯一的 `REQUEST_ID`。

```sh
ifytv canvas access --project "$PROJECT" --authorization-id "$AUTH" --json
ifytv canvas upload --project "$PROJECT" --file "$FILE" --authorization-id "$AUTH" --json
ifytv canvas storyboard --project "$PROJECT" --revision "$REV" --spec "$DRAFT" --authorization-id "$AUTH" --json
ifytv canvas storyboard --project "$PROJECT" --revision "$REV" --spec "$DRAFT" --authorization-id "$AUTH" --apply --request-id "$REQUEST_ID" --json
ifytv canvas edit-status --project "$PROJECT" --request-id "$REQUEST_ID" --authorization-id "$AUTH" --json
```

对方使用 MCP 时，由可信宿主启动以下 stdio 进程，模型只能调用六个工具。宿主固定目标和授权，对方不能接触宿主终端、状态目录或设备令牌。启动前确认使用正确站点和已批准的项目。受限入口只约束此进程提供的工具，普通令牌仍可能具有生成权限。

```sh
ifytv mcp --storyboard --project "$PROJECT" --authorization-id "$AUTH"
```

| 工具 | 参数与作用 |
| --- | --- |
| `canvas_access` | 无参数。读取当前版本和本入口可用的操作，不读取整张画布。 |
| `canvas_models`、`storyboard_voices` | 查看公开模型和可用音色。音色查询可传 `query`、`cursor`、`limit`。目录不可用时保留待确认标记。 |
| `storyboard_check` | `revision` 和内联 `spec={"operations":[...]}`。不接受本机路径。 |
| `storyboard_apply` | 在前两项参数上加 `request_id` UUID。仅新增本批草稿。 |
| `canvas_edit_status` | 用原 `request_id` 查回执。 |

超时先查原回执。确需重试时保持相同文件、版本和请求键。遇到 `canvas_revision_changed` 或 `idempotency_conflict` 停止，由用户核对已落卡内容。遇到 `storyboard_permission_denied` 查看 `storyboard.missing`。禁止自动换键、切换到全权工具或触发生成。

### 卡片操作与单卡生成

`canvas edit` 的 `--spec` 文件只含 `operations` 数组，CLI 自动加上契约名和 `--revision`。每条有批内唯一的 `op_id` 和 `type`，只写该类型允许的字段，不写 `null`。

| `type` | 字段 |
| --- | --- |
| `group.create`、`group.update` | `group_id`、`parent_group_id`、`title`、`position`、`size`。更新时 `group_id` 必填。 |
| `node.create` | `kind`（`text`、`image`、`audio`、`video`、`config`、`skill`）必填。可选 `node_id`、`group_id`、`title`、`text`、`prompt`、`position`、`size`、`settings`。 |
| `node.update` | `node_id` 必填，其余同上，不能改 `kind`。`group_id:""` 表示移出分组。 |
| `node.remove`、`group.remove` | `node_id` 或 `group_id`。仍有连线的卡和仍有成员的分组会被拒绝。 |
| `connection.create` | `source_node_id`、`target_node_id`，可选 `connection_id`、`source_port`、`target_port`。 |
| `connection.remove` | `connection_id`。 |
| `asset.attach` | `node_id` 加 `upload_id` 或本项目 `asset_id` 二选一。素材类型须与卡片类型一致，挂上后是候选，卡片没有选中项时自动成为当前素材。 |
| `asset.select` | `node_id`、`asset_id`，从该卡已有候选里选片。 |
| `operation.undo` | `operation_id` 为之前那次编辑的请求 UUID。必须单独成批。 |
| `project.cover` | `node_id`、可选 `item_id`：把有可用素材的图片或视频卡（或其某个候选）设为列表封面。不写 `node_id` 恢复自动封面。 |
| `project.template` | `template:true\|false`：设为或取消团队模板。 |

`text` 只用于文本卡，`prompt` 用于非分组卡。省略 `node_id` 时由站点生成，要在同一批里连线或挂素材就自己给一个稳定 ID（字母、数字、`_`、`-`、`.`、`:`，最长 128）。坐标范围 ±1000000，尺寸 1 至 10000。默认尺寸为文本 340×240、图片 472×266、音频 340×120、配置 340×240、分析 520×640、分组 760×480。插件卡不能由设备创建。`settings` 只接受下列键。这些键记录卡片面板上的选项，供用户在网页继续操作，不替代单卡生成的 `--model` 和输入。

| 卡片 | `settings` 键 |
| --- | --- |
| 文本 | `model`、`textCount`、`reasoningEffort`、`fontSize`、`scriptCard`（`{"mode":"script"|"video"|"character","shotCount":1-100,"shotNodeIds":[...]}`，`script_card` 同义） |
| 图片 | `model`、`size`、`quality`、`count`、`background`、`generationType`、`imageStyle`、`imagePreset`、`panorama`（布尔） |
| 音频 | `model`、`audioVoice`、`audioCardMode`（`tts`、`design`、`clone`、`music`）、`audioFormat`（`mp3`、`wav`）、`audioSpeed`、`audioEmotion`、`audioVolume`、`audioPitch`、`audioPolyphone`、`audioInstructions`、`lyrics`、`voiceText`、`playbackRate`（`0.5`、`0.75`、`1`、`1.25`、`1.5`、`2`，`playback_rate` 同义） |
| 视频 | `model`、`size`、`vquality`、`seconds`、`videoCardMode`、`cliVideoMode`、`generateAudio`、`watermark`、`faceCheck` |
| 配置 | `model`、`size`、`quality`、`count`、`generationMode`（`text`、`image`、`video`、`audio`）、`composerContent` |
| 分析 | `model` |

```json
{"operations":[
  {"op_id":"g","type":"group.create","group_id":"g-refs","title":"角色参考","position":{"x":0,"y":0}},
  {"op_id":"card","type":"node.create","node_id":"img-postman","kind":"image","group_id":"g-refs","title":"邮差正面","prompt":"深蓝雨衣、黄色围巾的邮差，正面半身","position":{"x":40,"y":80}},
  {"op_id":"file","type":"asset.attach","node_id":"img-postman","upload_id":"UPLOAD_ID"},
  {"op_id":"link","type":"connection.create","source_node_id":"img-postman","target_node_id":"video-014"}
]}
```

单卡生成的 `--model` 取 `capabilities` 目录里的实际 ID，配音卡传音色 ID。`--spec` 是该卡类型的输入对象，素材一律用本项目正式素材 UUID。

| 卡片 | `INPUT` 字段 |
| --- | --- |
| 图片 | `prompt`、`ratio`，可选 `image_size`（如 `1K`、`2K`、`4K`）和 `reference_asset_ids[]`。可选 `size`（`"WxH"`：16 的倍数，长边 ≤3840，655360–8294400 像素，长短边比 ≤3；省略 `ratio` 时取最接近的比例）、`quality`（`low`、`medium`、`high`）、`background`（`auto`、`opaque`、`transparent`）、`mask_asset_id`（本项目 PNG，透明处重绘，至少要有一张参考图）。`size` 或 `quality` 决定计费档位（长边 ≤1024 为 1K，≤2048 为 2K，其余 4K），与 `image_size` 冲突时拒绝。`count` 只能为 `1`。 |
| 音频（配音） | `text`，可选 `emotion`、`format`（`mp3`、`wav`）、`speed`（0.25–4）、`volume`（0–2）、`pitch`（-12 至 12 的整数半音）、`polyphone`、`instructions`。 |
| 音频（音乐） | `mode:"music"`、`text` 为要演唱的歌词（最多 4000 字），可选 `style` 描述曲风和配器、`emotion`。仅当该音色详情 `features.music` 为 `true`。产出是按歌词演唱的 MP3，不是纯配乐。 |
| 音频（音色生成） | `mode:"design"`、`text` 为要朗读的文本、`voice_design` 描述想要的音色（最多 4000 字）。仅当 `features.voice_design` 为 `true`。 |
| 音频（克隆） | `mode:"clone"`、`text` 为要朗读的文本、`reference_asset_id` 为本项目的 MP3 或 WAV 素材 UUID（约 7.5 MB 以内）。仅当 `features.voice_clone` 为 `true`。 |
| 视频 | `mode`（也可写网页卡片模式 `text`、`motion`、`edit`、`extend`，分别按 `text_to_video`、`image_to_video`、`omni`、`omni` 提交）、`prompt`、`duration`（秒）、`ratio`、`dialogue_mode`（必填），可选 `resolution`、`face_check`、`generate_audio`、`require_lip_sync`，以及 `image_asset_ids[]`、`video_asset_ids[]`、`audio_asset_ids[]`，合计最多 20 个。 |

视频的 `mode`、`ratio`、`resolution` 和时长范围取 `capabilities get --kind model` 返回的 `input_schema`，不取 `canvas models` 里的网页写法。`dialogue_mode` 缺失时站点直接返回 `invalid_request`，不指出缺哪个字段。

超分模型用 `capabilities search --kind model --purpose upscale` 查找（默认搜索不列出）。输入只含 `video_asset_ids`（恰好一个源视频）、`resolution`（目标档位）、`duration`（源视频秒数向上取整，不超过模型上限）和 `ratio`，可选 `prompt`（默认「画质升级」），不需要 `dialogue_mode`。网页视频卡上的分辨率升档（先生成再超分）不能用单卡报价。

| `dialogue_mode` | 含义 |
| --- | --- |
| `external_track` | 对白另作音轨，成片时这段视频的原声静音。没有参考音频时用它。 |
| `reference_audio` | 用 `audio_asset_ids[]` 里的录音或配音驱动画面。至少要有一个音频素材，且不能把 `generate_audio` 设为 `false`。仅当该模型的 `input_schema` 列出此值。 |

```json
{"prompt":"邮差翻过信封，看到明天的邮戳，近景","ratio":"9:16","image_size":"2K","reference_asset_ids":["db554bb8-cc31-4279-8fad-5c0f1e816e99"]}
```

```json
{"mode":"text_to_video","prompt":"邮差推门走进雨后的小巷，近景","duration":4,"ratio":"16:9","resolution":"480p","dialogue_mode":"external_track"}
```

`canvas generate` 的 `--currency` 和 `--budget-units` 取报价的 `currency` 和用户批准的整数上限，上限不低于 `max_units`。报价与提交必须用同一 `--revision`、`--model` 和同一份输入，画布在两者之间被改动时重读快照并重新报价。`node_run.status` 为 `queued`、`submitting`、`running`、`saving` 或 `uncertain` 时续查原运行。`succeeded` 后 `asset_ids` 是落在原卡的素材。`failed` 时命令返回 `canvas_node_run_failed`，原因在顶层 `error_code`。

### 本地媒体工具

网页在浏览器本地完成的裁剪、旋转、拆分、截帧、切片和分离音轨，用 `canvas tool` 在本机执行（Go 标准库与 FFmpeg/ffprobe）。只给 `--in` 时只读写本地文件。给 `--project` 时以 `--node` 卡片当前选中的素材（或 `--asset`）为源。`--attach new` 为每份产物建卡并从源卡连线，`--attach replace` 把唯一产物挂到原卡并选中。

挂卡和 ZIP 导入前，保存 `--request-id` UUID 和原命令。第一次写入沿用快照或指定的 `--revision`，每批最多 64 条。中断后在同一台设备保留 `IFYTV_STATE_DIR`、原输出文件或 ZIP，重跑完整原命令。CLI 会按原批次查询回执，已受理的继续下一批，缺少回执的按保存的请求提交。回执 `canvas_tool.edits[]` 列出批次的 `request_id` 和实际 `revision`，也可用 `canvas edit-status` 查询。

暂存素材过期或原批次提示素材已不存在时，先读快照核对目标卡和当前修订号。确认是原暂存失效后，在原命令加 `--restage-expired`。CLI 再查原回执，并且只在重放原批次被站点拒绝后，校验原文件并重新暂存。遇到协作冲突或本地状态丢失，按原回执和快照核对已写入的卡片，再处理剩余操作。

```sh
ifytv canvas tool crop --rect 0.1,0.2,0.5,0.5 --project "$PROJECT" --node "$NODE" --out crop.png --attach new --authorization-id "$AUTH" --json
ifytv canvas tool frame --at last --in shot.mp4 --out last.png --json
```

| 工具 | 参数 | 用途 |
| --- | --- | --- |
| `crop` | `--rect x,y,w,h`（0–1），视频可加 `--hflip` | 图片或视频裁剪 |
| `rotate` / `flip` | `--degrees 90\|-90\|180` / `--axis h\|v` | 旋转、翻转 |
| `split` | `--grid 3x3` 或 `--xs 0.3,0.6 --ys 0.5`，`--out DIR` | 宫格拆分，新卡按网格排布 |
| `resize` | `--long-edge N`（≤4096） | 放大或缩小，双三次重采样 |
| `cutout` | `--mask MASK.png [--invert]` | 框选抠图，保留蒙版透明处（与网页笔刷蒙版一致） |
| `annotate` | `--spec` 含 `shapes[]`：`rect`、`ellipse`、`line`、`arrow` | 标注。**不支持文字**，文字写进文本卡 |
| `compose` | `--spec` 含 `width`、`height`、`layers[]`（图片含位置、`scale`/`w`/`h`、`opacity`，或形状） | 图层合成，不生成网页可再编辑的图层文档 |
| `pad` | `--width --height --x --y` | 扩图前把原图放到透明画布 |
| `merge-masked-edit` | `--edited EDIT.png --mask MASK.png` | 蒙版重绘结果只在蒙版透明处贴回原图 |
| `frame` | `--at first\|last\|秒` | 截帧为 PNG |
| `trim` | `--start-ms --end-ms [--mode auto\|copy\|encode]` | 视频或音频按时长裁剪，起点在关键帧时直接复制流 |
| `extract-audio` | `--out .wav\|.mp3\|.m4a` | 分离音轨 |
| `tail` | `[--seconds 5] --out DIR` | 续写用的尾帧 `last-frame.png` 和尾段 `tail.mp4` |
| `slice` | `--start-ms --end-ms` | 局部重绘、动作迁移用的精确片段 |
| `concat` | 多个 `--in` | 把生成片段拼回，统一为首段画幅、30fps、AAC |
| `scenes` | `[--threshold 0.3] [--min-shot-ms 500] --out DIR` | 镜头切分，`shots.json` 加每镜中间帧，供 Agent 拆解分析 |
| `stems` | `--out DIR` | 人声 `vocals.wav`、伴奏 `background.wav`，与网页同一 `pan` 滤镜，单声道直接报 `audio_not_stereo` |
| `export` | `--project --out FILE.zip` | 导出网页可导入的 zip（`infinite-canvas` v3） |
| `import` | `--in FILE.zip`，`--project` 或 `--run NAME [--workspace]` | 网页 zip 重建为云画布：分组、文本/图片/视频/音频卡、素材、连线。配置卡、分析卡、插件卡和指向分组的连线列入 `skipped` |

### 素材库与工作流

「素材库」和「工作流」分别核对对应的设备权限。旧站点不返回权限字段时以对应接口为准。公开素材、邮件分享、发布和撤回工作流另需「分享与成员」权限，缺少时返回 `share_scope_required`，每次执行前取得用户同意。站点未开放这些接口时返回 `library_unavailable`。

| 命令 | 站点接口 | 说明 |
| --- | --- | --- |
| `assets list [--scope mine\|shared\|team --workspace ID]` | `GET /api/v1/cli/assets` | `asset_library` 为站点原样回复 |
| `assets upload --file F [--title] [--tag]... [--folder]` | `POST /api/v1/cli/assets` | 支持图片、音频、视频和 TXT。CLI 按上传内容计算 SHA-256。同账号命中已记录的相同哈希时复用素材 ID，并返回 `duplicate: true`。新素材计入个人空间配额和当日上传次数。将已有条目移到根目录用 `assets update --folder root`。 |
| `assets update --asset ID [--title] [--tags A,B] [--folder UUID\|root]` | `PATCH .../assets/{id}` | `--visibility public` 需分享授权 |
| `assets delete\|copy\|download` | `DELETE`、`POST .../copy`、`GET .../download` | 删除只移出素材库，画布引用保留 |
| `assets folders\|folder-create\|folder-update\|folder-delete` | `/api/v1/cli/asset-folders` | 文件夹 |
| `assets insert --project --asset --node --revision --request-id` | `POST .../projects/{id}/library-assets` + `asset.attach` | 需该画布挂素材权限，只能挂自己库内素材 |
| `assets save --project --asset` | `POST .../projects/{id}/assets/{asset}/library` | 把画布素材存入素材库 |
| `workflow list [--scope mine\|shared\|public]`、`get` | `GET /api/v1/cli/workflows` | `workflow` 为站点原样回复，含 `payload.nodes[]` 和 `connections[]` |
| `workflow create\|update\|versions --spec F` | `POST`、`PATCH`、`POST .../versions` | `F` 为请求体 JSON，如 `{"name":"…","payload":{"nodes":[…],"connections":[…],"inputs":[]}}` |
| `workflow delete\|fork\|favorite` | 同名接口 | fork 复制素材，最多 500 个 |
| `workflow publish\|unpublish\|share` | 需分享授权 | `share` 不带参数列出，`--email` 添加，`--remove` 撤销 |
| `workflow asset --asset asset_UUID --out F` | `GET /api/v1/cli/workflow-assets/{id}` | 下载卡片引用的素材 |
| `workflow apply --workflow --project --revision --request-id [--x --y]` | `POST .../use` + 画布操作 | 见下 |

`workflow apply` 把工作流的卡片和连线放进画布，包括文本卡正文。回执的 `workflow_apply.version` 是实际套用的版本。先建卡后连线，每批最多 64 条，卡片 ID 为 `wf-<请求键前12位>-<序号>`。工作流版本相同且画布没有其他改动时，用同一 `--request-id` 和原 `--revision` 续做。中途失败先查看回执中的已完成批次。技能卡列在 `skipped`，经过它的连线改为直连。需下载并挂接的素材列在 `pending_assets`。`stages` 是可并行生成的分层顺序，`dependencies` 是每张卡的上游卡。

### 公开 rc.5 的单镜入口

公开版 `v0.2.0-rc.5` 默认连接 `https://video.fastaitoken.com`。按 [一行安装](https://github.com/Ruicod/ifytv-cli#一行安装) 安装与重启 Agent。安装后命令或版本异常时，从当前用户的 `.local/bin` 核对实际安装的二进制，Windows 文件名为 `ifytv.exe`。旧版 `--project` 可用同站链接里的 UUID。先读本机帮助。若用户明确只要本地视频、已确认版本为 rc.5 且成功读取的帮助里确实没有 `--no-canvas`，才执行旧版的无项目写法。开发版该写法会新建个人云画布。

```sh
ifytv video create --project "$PROJECT_ID" --spec "$SPEC" --run "$RUN" --json
ifytv video create --spec "$SPEC" --run "$RUN" --json
```

## 云端整集运行

在已得到项目且用户要求整集制作时使用。主流程的画布操作见 [画布原生整集执行](production.md#画布原生整集执行)。先查已有运行和卡片，判断同集是否已开始。大项目用回执中的 `next_cursor` 继续查询。鉴权失败、权限不足、回执异常、接口缺失和待核对请求均保留原画布处理。

```sh
ifytv episode status --project "$PROJECT" --episode-id "$EPISODE_ID" --authorization-id "$AUTH" --json
ifytv episode status --project "$PROJECT" --episode-id "$EPISODE_ID" --cursor "$CURSOR" --authorization-id "$AUTH" --json
ifytv episode plan --project "$PROJECT" --revision "$REVISION" --spec "$PLAN" --request-id "$PLAN_REQUEST" --authorization-id "$AUTH" --json
ifytv episode quote --project "$PROJECT" --run-id "$RUN_ID" --plan-hash "$PLAN_HASH" --canvas-native --authorization-id "$AUTH" --json
ifytv episode resume --project "$PROJECT" --run-id "$RUN_ID" --revision "$REVISION" --plan-hash "$PLAN_HASH" --request-id "$RESUME_REQUEST" --quote-id "$QUOTE_ID" --currency "$CURRENCY" --budget-units "$BUDGET_UNITS" --canvas-native --authorization-id "$AUTH" --json
ifytv episode status --project "$PROJECT" --run-id "$RUN_ID" --canvas-native --authorization-id "$AUTH" --json
ifytv episode status --project "$PROJECT" --run-id "$RUN_ID" --cursor "$CURSOR" --canvas-native --authorization-id "$AUTH" --json
ifytv episode events --project "$PROJECT" --run-id "$RUN_ID" --after-seq "$EVENT_SEQ" --authorization-id "$AUTH" --json
ifytv episode status --project "$PROJECT" --request-id "$REQUEST_ID" --operation "$OPERATION" --canvas-native --authorization-id "$AUTH" --json
```

1. **查原集。** `EPISODE_ID` 是作品持续使用的 UUID。有云端运行时读取原 `RUN_ID`。本地记录丢失时可省略 `--episode-id` 列该项目的运行，再按实际剧集核对。列表回 `episode_runs.items[]`。只有空白计划或已确认的新版本才规划下一次写入。商定新的场次/镜头范围之后固定 UUID 与计划版本，不重建整个原画布。
2. **保存计划。** `PLAN` 是云端计划 JSON，和本地 `episode export` 规格分开。`PLAN_REQUEST` 是提交前已落盘的独立 UUID。`episode plan` 仅保存计划。回执 `episode_run` 给实际 `run_id`、`revision`、`plan_hash`、`next_action` 和镜头绑定。遇到版本冲突重新读快照，识别用户变化后再决定是否提交新计划。任何新尝试先核对原请求。
3. **报价和恢复。** 以原计划散列报价。`episode_quote` 给 `quote_id`、`currency`、`lines[]`、`expires_at` 和可证明时的 `max_total_units`。`BUDGET_UNITS` 是获准的同币种整数上限。上界未知、报价过期或超过批准额度时，保留计划及原运行，不开始新付费操作。允许继承已批准的额度时可省略新的 `--currency`/`--budget-units`，由站点验证原批准。需要只处理部分步骤时，在报价和恢复的命令中重复传相同的 `--step-id`。`RESUME_REQUEST` 是这次动作独立、已落盘的 UUID。
4. **跟进原运行。** `next_action.type` 为 `poll` 时按 `poll_after_seconds`（如有）有界查询。支持事件读取的站点可用 `episode events` 增量追踪。 `EVENT_SEQ` 首次为 0，以后保存收到的 `next_seq`。收到 `snapshot_required: true` 重新查完整状态。`reconcile` 先核对原受理和计费。`authorize` 处理权限，`fix_input` 只修所报输入，`review` 处理候选或质检。`execute` 表示可按现行计划、报价和授权发起动作。`done` 时查实际终态。等待结束只续查同一 `RUN_ID`。结果确认成功时使用 `artifact.node_id`、`artifact.asset_id` 以及返回的原卡 `project_url`。需要下载时，对该资产用 `canvas fetch`。按主流程逐句检查成片。
5. **保存回执。** 在 `state/episode.json` 保存 `episode_id`、`run_id`、`plan_version`、`plan_hash`、`revision`、`quote_id`、`billing`、`artifact`、`next_action`。在 `state/tasks.json` 保存步骤 ID、任务 ID、节点 ID、状态和原请求。`REQUEST_ID` 和 `OPERATION` 取该次请求原值（`plan` 或 `resume`）。回执丢失后用这组值查询 `episode_runs.lookup_state`。已受理的回执带原请求摘要。只有同设备的请求记录匹配、回查仍不确定且原授权足以覆盖首次执行时，才给原 `plan` 或 `resume` 加 `--replay`。服务端确认 `not_accepted` 并封闭原键后，才评估下一次获准提交。

### 云端计划字段

| 结构 | 字段 |
| --- | --- |
| 整集 | `episode_id` UUID、`plan_version` 正整数、`ratio` 为 `9:16` 或 `16:9`、`workflow:"canvas-native-v1"`、`canvas_phase:"draft"` 或 `"production"`、`scenes[]`、`entities[]`、`shots[]`、`steps[]`。缺项集合用空数组。 |
| 场次与实体 | `scenes[]` 每项 `scene_id`、`order`、`script`。`entities[]` 每项 `entity_id`、`kind`（`character/location/prop`）、`version`、`description`、`baseline_asset_ids[]` 和可选 `voice_id`。 |
| 镜头与对白 | `shots[]` 每项 `shot_id`、`scene_id`、`order`、`duration_ms`、`description`、可选 `target_node_id`、`reference_bindings[]` 和 `lines[]`。对白含 `line_id`、`character_id`、`text`、`start_ms`、`end_ms`，可选 `voice_id` 和 `audio_asset_id`。 |
| 素材绑定 | `entity_id`、`version`、`kind`（`image/speech/video`）、从 1 开始的 `slot`。已有素材用 `asset_id`，生成态素材用 `from_step_id` 与 `output_slot`。 |
| 制作步骤 | `step_id`、`kind`（`image/speech/audio/video/render/publish`）、`depends_on[]`、`config`、`output_slots[]`。如适用，绑定 `entity_id`、`shot_id` 或 `line_id`。原生音乐或音效使用 `audio`，并明确 `config.role`。步骤 ID 与输出槽位稳定。各模型字段采用站点版本对应的配置 schema。依赖按制作顺序无环。 |

## 素材与镜头规格

以下为字段样例。模型与音色 ID 用实际能力回执，路径用真实文件。文件写 UTF-8 JSON，相对路径以规格所在目录为准。生图最多 8 张本地参考图。图和语音下载分别使用 `.png` 与 `.mp3`。续做要求视频参考为本地文件。项目素材下载按快照给出的 MIME 和实际扩展名。

```json
{"kind":"image","model":"actual-image-model-id","ratio":"9:16","prompt":"画风、构图、角色与一致性要求","references":["./assets/characters/postman/v1/front.png"]}
```

```json
{"kind":"speech","voice":"actual-voice-id","text":"最后一封信，是寄给我的。","emotion":"平静"}
```

```json
{"model":"actual-video-model-id","mode":"omni","duration":10,"ratio":"9:16","prompt":"邮差用图1，0.5至4秒按音频1说「最后一封信，是寄给我的。」","images":["./assets/characters/postman/v1/front.png"],"audio":["./assets/dialogue/line01.mp3"]}
```

视频要求 `model`、`mode`、`duration`（秒）、`ratio`、`prompt`。可选 `resolution`、`face_check`、`generate_audio`、`images`、`audio`、`videos` 或旧单引用 `video_url`。若写 `n` 只能为 1。实际输入数量、模式、尺寸和时长必须通过该模型的目录校验。[H3 五图三音完整示例](../examples/h3.json)

## 整集合成规格

```json
{"ratio":"9:16","shots":[{"video":"shots/s01.mp4","duration_ms":10000,"dialogue":[{"audio":"assets/dialogue/line01.mp3","start_ms":500,"end_ms":4000,"text":"最后一封信，是寄给我的。"}]},{"video":"shots/s02.mp4","duration_ms":10000},{"video":"shots/s03.mp4","duration_ms":10000}]}
```

云端渲染的每个片段可带 `transition_ms`（100 至 2000 毫秒的淡入淡出，不改变总时长）。支持 `9:16`/`16:9`，至多 128 镜、1024 条对白、20 分钟。旧 `shots` 规格沿用独立对白音轨和烧录字幕。需要原声、音乐、音效或裁剪时用 [可修订时间线](production.md#本地可修订时间线) 的 `clips` 与 `audio_tracks`。对白不能移到镜头之外。按实测长度核对区间与字幕呈现。
