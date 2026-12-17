---
name: ifytv
description: 用户要推送已有分镜到 IFYTV、只搭画布草稿、查看或接手云画布，或从一句话、剧本及参考素材制作与续做短剧、漫剧、分镜、配音和视频时使用。单纯剧本润色、第三方画布或通用剪辑使用对应能力。
---

# IFYTV 云画布制作

云画布是作品的制作记录。剧本、分集、台词、分镜和提示词写在文本卡，角色基准和分镜图放在图片卡，配音、音乐和音效放在音频卡，镜头与成片放在视频卡。保存阶段分组、素材连线、原任务、选片及发布卡。用户给画布链接就操作原画布。用户要新建或从零生成且没给链接时，默认建到「我的画布 → 云端画布」，明确指定团队时才选择该团队。

**先判断是否只推送。** 用户已有分镜、选择推送到画布或要求只搭草稿时，直接走 [分镜草稿推送](references/interfaces.md#分镜草稿推送)。复用定稿和参考，缺图、缺音色时保留待补草稿。即使批量免审也只推送并交付链接，到此停止。不要重写剧本、读取全画布、报价、生成、续跑、发布或转入下方整集流程。

用户明确要求生成时，完成指定阶段及其缺失前置步骤。有参考或已有选片时优先复用，只有缺失项调用对应画布模型。用户明确只要本地成品时才走 [独立本地合成](references/production.md#本地可修订时间线)。云画布工作流中，模型、授权、报价或站点接口缺失时，在原画布保留完成的阶段，报告具体缺项。禁止以本地视频或音频替代画布生成来交付这个工作流。

## 进入画布

IFYTV CLI 0.2.0 默认连接 `https://www.ifytv.cn`。已有画布和任务沿用原站点，通过 `IFYTV_BASE_URL` 选择对应的 HTTPS 根地址。

按 [鉴权与定位](references/interfaces.md#鉴权与定位) 固定原站点和设备授权。未登录时展示本次浏览器授权链接，再用同一个 ID 等待。网页可能一次批准多个范围。只执行本次用户明确要求的动作。分享、发布、成员管理、回收和永久删除分别需要明确指令。用户只要求查看时停在读取。

读到项目后先查 `canvas access`。逐项核对 `canvas_access.permissions` 中的 `edit`、`attach`、`manage`、`share`、`purge`、`asset_library`、`workflows`、`run_media` 和 `operation_types`。`canvas.can_edit` 只表示账号的项目编辑资格。缺少权限时说明缺项，不能自行退出登录或扩大授权。用户只给了画布名称时，用 `canvas list --query` 在已授权的画布里按标题找，多个同名时请用户选。

```sh
ifytv auth status --json
ifytv auth login --json
ifytv auth wait --authorization-id "$AUTH" --json
ifytv canvas list --query "$TITLE" --authorization-id "$AUTH" --json
ifytv canvas access --project "$PROJECT" --authorization-id "$AUTH" --json
ifytv canvas inspect --project "$PROJECT" --authorization-id "$AUTH" --json
ifytv canvas create --workspace personal --run "$PROJECT_RUN" --authorization-id "$AUTH" --json
ifytv canvas workspaces --authorization-id "$AUTH" --json
ifytv canvas create --workspace "$TEAM" --run "$PROJECT_RUN" --authorization-id "$AUTH" --json
```

先读取整张现有画布的 `nodes`、`groups`、`connections`、`production_runs` 和 `links`。按卡片和关联辨认哪一集、哪些步骤、哪些选中素材。会话或本地文件丢失后从原画布恢复。多人编辑冲突时重新读取修订版，保留原卡和人工选片。新建成功先给用户画布链接。提交前固定本集 `episode_id`、每版本 `plan_version`、原画布 `revision` 和每次动作的请求 UUID。用于调用的本地 JSON 是输入和缓存，阶段成果都写进画布。[恢复顺序和幂等](references/recovery.md#恢复顺序)

若用户只要求查看整张画布、核对半成品或取回某项素材，完成 [画布操作与权限](references/interfaces.md#画布操作与权限) 的对应步骤即可。

## 直接操作卡片

用户要求改某张卡、补几张卡、连线、挂素材、选片或在一张卡上生成时，直接操作那几张卡，无需建整集计划。整集制作里计划没有覆盖的卡片调整也走这里。字段、操作类型和输入规格见 [卡片操作与单卡生成](references/interfaces.md#卡片操作与单卡生成)。网页卡片工具（重绘、扩图、多角度、视频编辑与续写、超分、技能卡分析等）的复现配方见 [网页卡片工具](references/canvas-tools.md)。

```sh
ifytv canvas edit --project "$PROJECT" --revision "$REVISION" --spec "$OPS" --request-id "$EDIT_REQUEST" --authorization-id "$AUTH" --json
ifytv canvas edit-status --project "$PROJECT" --request-id "$EDIT_REQUEST" --authorization-id "$AUTH" --json
ifytv canvas upload --project "$PROJECT" --file "$FILE" --authorization-id "$AUTH" --json
ifytv canvas quote --project "$PROJECT" --node "$NODE" --revision "$REVISION" --model "$MODEL" --spec "$INPUT" --authorization-id "$AUTH" --json
ifytv canvas generate --project "$PROJECT" --node "$NODE" --revision "$REVISION" --model "$MODEL" --spec "$INPUT" --quote-id "$QUOTE_ID" --currency "$CURRENCY" --budget-units "$BUDGET_UNITS" --request-id "$RUN_REQUEST" --authorization-id "$AUTH" --json
ifytv canvas run-status --project "$PROJECT" --node "$NODE" --request-id "$RUN_REQUEST" --authorization-id "$AUTH" --json
ifytv canvas analyze --project "$PROJECT" --node "$SKILL_NODE" --revision "$REVISION" --request-id "$ANALYZE_REQUEST" --authorization-id "$AUTH" --json
```

- **改结构。** `OPS` 是 `{"operations":[...]}`，一批最多 64 条，整批成功或整批不生效。用最新快照的 `revision`，回执里的新 `revision` 用于下一批。按快照里已有卡的 `position` 和 `size` 排位，新卡放进对应分组且不压住已有卡。只有用户要求删除时才写删除操作，仍有连线的卡和非空分组要先处理连线和成员。
- **挂本地素材。** `canvas upload` 返回 `canvas_upload.upload_id`，再用一条 `asset.attach` 把它挂到同类型的卡上，之后从快照读正式素材 ID。暂存 ID 会过期，上传后尽快挂接。
- **单卡生成。** 目标是已有的图片、音频或视频卡。图片和音频卡已有结果时可以在原卡再生成，新结果作为候选加入，原来选中的素材保持不变，需要换用时再发一条 `asset.select`。每次生成出一份结果（`count` 只能为 1），要多个候选就分次报价和提交。先 `canvas quote`，把 `node_quote.max_units` 和币种告诉用户并取得同意，再用同一份 `INPUT` 和 `revision` 提交 `canvas generate`。报价约 5 分钟过期。之后只用 `canvas run-status` 续查原运行。
- **画布本身。** 改标题用 `canvas rename --project "$PROJECT" --revision "$REVISION" --title "$TITLE"`。用户明确要求删除画布时用 `canvas trash --project "$PROJECT" --revision "$REVISION"`，它把画布移入回收站，用户可在网页回收站恢复。执行前向用户复述画布标题并取得确认。移入后可用 `canvas restore-trash` 恢复，或经确认后彻底删除。
- **彻底删除。** 需要「移入回收站」和「彻底删除」两项权限，只对已在回收站的画布有效，删除后无法恢复。每次执行前向用户复述画布标题、说明不可恢复，并取得这一次的明确同意，用户此前的同意不延用。用 `canvas trash` 回执里的 `revision` 和原标题执行 `canvas purge --project "$PROJECT" --revision "$REVISION" --confirm-title "$TITLE"`，标题必须与画布标题完全一致，不一致时站点拒绝。
- **分享与成员。** 需要「分享与成员」权限。团队画布只有空间管理员和所有者能管理分享。以下每一项每次执行前都要向用户说明影响并取得这一次的明确同意：`canvas visibility --visibility public` 让空间内所有成员可见；`canvas share-create` 生成任何拿到链接的人都能打开的公开链接，`--allow-copy true` 还允许对方复制，链接只在创建时返回一次，只交给用户本人；`canvas member-add --user-id N --role editor|viewer` 会给对方发站内通知，`N` 来自 `canvas members` 的 `available_members`；`canvas douyin-publish --asset "$VIDEO" --title "$TITLE" --request-id "$PUBLISH_REQUEST"` 用账号已绑定的抖音发布这张画布里的视频，发布前复述标题、描述、可见范围（0 公开、1 仅自己、2 好友）和是否允许下载，先记录本次请求 UUID。收到回执后用 `canvas douyin-status --publish-id N` 查结果。回执丢失时用 `canvas douyin-status --request-id "$PUBLISH_REQUEST"` 查原投稿。结果待确认时先核对抖音作品列表。返回 `douyin_not_bound` 时告诉用户需在网页登录状态下绑定抖音，不要代为绑定。改为私有、移除协作者、撤销分享（`canvas share-revoke`）和查看（`canvas members`、`canvas shares`）不扩大可见范围，按用户要求执行。`canvas share-copy --token "$LINK" --request-id "$UUID"` 把别人分享的画布复制到个人空间或 `--workspace` 指定的团队，另需「新建画布」权限，响应丢失时用原 UUID 重发。
- **整理画布。** 复制用 `canvas copy --project "$PROJECT" [--workspace "$TEAM"] [--title "$TITLE"] --request-id "$COPY_REQUEST"`，副本自动授权给这台设备，素材计入目标空间额度。私密画布与跨空间的副本保持私密。转到其他团队用 `canvas transfer --workspace "$TEAM" --revision "$REVISION"`，计费归属随之转移，文件夹和置顶清空。需要「新建画布」「画布管理」「分享与成员」授权，执行前取得确认。置顶用 `canvas pin --pinned true|false`，只影响自己。文件夹用 `canvas folders --workspace "$TEAM"` 列出，`canvas folder-create --workspace "$TEAM" --name "$NAME" --request-id "$FOLDER_REQUEST"` 新建，`canvas folder-rename`、`canvas folder-delete --folder-id "$FOLDER"` 改名和删除需团队管理员以及工作区和画布管理授权。删除还需「彻底删除」授权，文件夹中的画布会回到根目录。`canvas move --revision "$REVISION" --folder-id "$FOLDER"` 或 `--root` 移动画布。
- **封面与模板。** `canvas cover --revision "$REVISION" --node "$NODE" [--item-id "$ITEM"] --request-id "$EDIT_REQUEST"` 把图片或视频卡设为列表封面，`--automatic` 改回自动封面。`canvas template --template true|false` 设为或取消团队模板。两者也可写进 `canvas edit` 的操作批。
- **回收站。** `canvas trash-list [--workspace "$TEAM"]` 列出这台设备授权过、自己能恢复的已删画布，`canvas restore-trash --project "$PROJECT" --revision "$REVISION"` 恢复。
- **版本快照与生成记录。** `canvas version-create [--name "$NAME"] --request-id "$VERSION_REQUEST"` 保存当前画布为版本，不改画布。`canvas version --version-id "$VERSION"` 读单个版本信息。`canvas history [--limit N]` 读这张画布的卡片生成占用和自己同步的生成记录。
- **协作者改动。** 读完画布后记下 `revision`。再次操作前用 `canvas changes --after-revision "$LAST_REVISION"` 只看这之后改过的卡片和连线，回执里的 `next_revision` 作为下次的起点，`has_more` 为 `true` 时接着查。有改动时按 `nodes[]` 和 `connections[]` 重新读快照里对应的项，再决定是否提交。没有改动就不必重读整张画布。
- **历史版本与批注。** `canvas versions` 列出保存的版本，`canvas restore --version-id "$VERSION" --revision "$REVISION"` 用已读到的修订号把画布恢复到某个版本，恢复后修订号前进。批注用 `canvas comments` 读，`canvas comment --spec "$COMMENT" --request-id "$COMMENT_REQUEST"` 写，同一条请求 UUID 重复提交返回原批注。要改状态用 `canvas comment-resolve --comment-id "$COMMENT_ID" --resolved true|false`。删除用 `canvas comment-delete --comment-id "$COMMENT_ID"`，只能删自己写的，团队管理员可删任何批注，回复一并删除，只在用户要求时执行。`parent_id` 必须是本画布的批注，`mentioned_user_ids` 只能是能打开这张画布的成员。回复别人批注前先读原文和相关卡片，只在用户要求时改状态。恢复版本会覆盖之后的编辑，执行前向用户说明并取得确认。
- **额度。** 上传或配音前可用 `ifytv account usage --authorization-id "$AUTH" --json` 看个人空间用量、当日上传次数和当日免费配音次数。它不含账户余额，余额以报价和提交回执为准。
- **素材库与工作流。** 需设备具有对应的「素材库」或「工作流」权限，缺少时返回 `asset_library_scope_required` 或 `workflows_scope_required`，让用户重新授权。`assets list|upload|update|delete|folders` 管理个人素材库，`assets insert --node --revision --request-id` 把库内素材挂到已有卡，`assets save` 把画布素材存入素材库。`workflow list|get|create|update|versions|fork|favorite` 管理工作流。`workflow apply --project --revision --request-id` 把工作流的卡和连线放进画布，技能卡跳过，返回 `workflow_apply.stages` 生成顺序和 `pending_assets`（用 `workflow asset` 下载后上传挂接），再按顺序逐卡报价生成。公开、发布和分享另需「分享与成员」权限（缺少时返回 `share_scope_required`），每次执行前取得用户同意。字段见 [素材库与工作流](references/interfaces.md#素材库与工作流)。
- **请求键。** 每次编辑和每次生成各用一个提交前已保存的新 UUID。响应丢失时先用原 UUID 查 `canvas edit-status` 或 `canvas run-status`，查不到再用原 UUID、原文件和原 `revision` 重发同一条命令。换内容必须换 UUID。
- **媒体工具和 ZIP 续做。** 执行 `canvas tool … --attach new|replace` 或 `canvas tool import` 前保存 `--request-id`、参数和原始文件。中断后在同一台设备重跑原命令，传原请求键、原修订号和原路径。CLI 会查回原批次并续做未完成的操作。遇到协作冲突先重读快照，按原回执核对已写入的卡片。[本地媒体工具](references/interfaces.md#本地媒体工具)

## 数字人口播与灵感库

用户要数字人口播（形象 + 文案或音频生成口播视频），或要浏览灵感库、对灵感视频一键替换商品或主角、把爆款复刻成画布模板时使用。这两项与网页同账号、同计费，按媒体生成收费，需要「图片与配音生成」权限。灵感库浏览只需有效设备。命令、字段和限制见 [数字人与灵感库](references/digital-human.md)。

```sh
ifytv dh avatars --authorization-id "$AUTH" --json
ifytv dh estimate --spec "$DH_SPEC" --authorization-id "$AUTH" --json
ifytv dh create --spec "$DH_SPEC" --quote-id "$QUOTE_ID" --currency "$CURRENCY" --budget-units "$BUDGET_UNITS" --request-id "$DH_REQUEST" --authorization-id "$AUTH" --json
ifytv dh status --task "$TASK" --authorization-id "$AUTH" --json
ifytv inspiration videos --query "$KEYWORD" --authorization-id "$AUTH" --json
ifytv inspiration remix --id "$VIDEO_ID" --project "$PROJECT" --revision "$REVISION" --request-id "$REMIX_REQUEST" --authorization-id "$AUTH" --json
```

- **先报价再建单。** `dh estimate` 和 `inspiration swap-estimate` 返回 `paid_media.quote`。`status: estimate_only` 或 `quote.executable: false` 表示当前站点只能估价，无法锁定预算，暂停新建单。对可执行报价，把 `max_units` 和币种（`USD_1E8`，即 1e-8 美元）换算成金额告诉用户，取得明确同意后才用同一份规格提交 `dh create` 或 `inspiration swap`。报价 15 分钟过期，价格上涨或输入改动会被拒绝，重新报价并再次征得同意。没有用户同意不得建单。
- **续查。** 建单回执里的 `task_id` 用 `dh status` 或 `inspiration swap-status` 续查。回执丢失时用原 `--request-id` 和原规格重发同一条命令，或不带 `--task` 列出最近任务。排队中的数字人任务可 `dh cancel`，已开始的不能取消。
- **取回与上画布。** 完成后 `download` 取 MP4。要放到画布用 `dh attach` 或 `inspiration attach`，需要该项目的挂载素材权限，新建卡还需要编辑权限。成片同时自动存入用户的个人素材库。
- **复刻到画布。** `inspiration remix` 在指定画布建出说明卡、替换设定卡、每段原画面、脚本和视频卡并连线，不产生费用。之后按 [直接操作卡片](#直接操作卡片) 逐段报价生成。

## 1. 写剧本与拆分集数

按用户的一句话或大纲整理题材、人物冲突、场次、逐句台词和结尾钩子。用户有剧本就采用其内容，只有缺少的部分才补写。剧本、分镜和提示词都由你自己撰写，再写入文本卡。不调用画布里的文本模型，文本卡上的模型选项留给用户在网页上使用。一集一个稳定 ID，同一作品明确需要多集时先在文本卡留分集概览，再按用户范围展开。先以 `canvas-native-v1` 的 `draft` 保存文字卡，即使生成目录没有适用模型也保留剧本。一次只改自己管理的卡，并检查回执中的 `script_node_ids` 是否实际出现在快照。

```sh
ifytv episode plan --project "$PROJECT" --revision "$REVISION" --spec "$DRAFT" --request-id "$DRAFT_REQUEST" --authorization-id "$AUTH" --json
ifytv episode status --project "$PROJECT" --run-id "$RUN_ID" --canvas-native --authorization-id "$AUTH" --json
```

## 2. 角色设定与素材

角色设定写入文本卡。每个角色优先关联用户已有的参考图、音色及其他基准素材，并固定角色 ID、素材版本和对应图片卡。缺少时在「角色」组保留图片卡，使用账号已授权的画布生图模型补正面、侧面或表情基准，按故事需要补场景和道具。用户提供的本地文件按 [直接操作卡片](#直接操作卡片) 上传并挂到对应图片、音频或视频卡，从快照确认已成为持久素材，再引用实际素材 ID。已确认的用户素材保留原卡和选中版本。[角色一致性与素材绑定](references/assets.md)

## 3. 写逐镜分镜

每镜保留文本卡，写明画面、机位、运镜、动作、对白、声源和时长。把剧本、角色基准和分镜依赖连到对应卡片。同一画布保存更新后的草稿版本，保留已有卡 ID。核对快照中的 `storyboard_node_ids`、对白和连线。首次完整漫剧可按约 30 秒和竖屏规划。单镜通常 2–8 秒，最终按用户要求和所选模型支持的时长调整。

## 4. 在图片卡生成分镜图

为缺失的分镜图使用画布的原生图片模型，绑定该镜的分镜文本、角色图片和场景参考。用户已有对应分镜图时直接复用并保留来源。同镜的图、视频、音频分别在各自的卡上记录提示词、实际模型、请求、进度、结果和选中版本。生产计划使用同一个 `episode_id`，以较新版本从该画布草稿进入 `production`。具体流程及命令见 [画布原生整集执行](references/production.md#画布原生整集执行)。

指定模型在设备目录查不到时，先用 `ifytv canvas models --json` 核对网页是否发布了它，再报告具体受阻的卡。用设备目录、项目预检和报价确认实际执行。[模型发现](references/production.md#从可用模型收敛到可执行计划)

```sh
ifytv capabilities search --kind model --produces image --authorization-id "$AUTH" --json
ifytv capabilities get --kind model --id "$IMAGE_MODEL" --authorization-id "$AUTH" --json
```

## 5. 在视频卡生成镜头

沿用分镜对应的视频卡和图片输入，按需要连人物配音参考。在视频卡明确写入运镜、微动作、时长和模型支持的参数。按计划依赖推进图生视频。已有采用的镜头直接复用，运行中的续查，失败留在原卡并保留上次任务。生成后从同一卡核对进度、任务 ID 和选中视频，确认连接到后期时间线。

```sh
ifytv capabilities search --kind model --accepts image --produces video --authorization-id "$AUTH" --json
ifytv episode status --project "$PROJECT" --run-id "$RUN_ID" --canvas-native --authorization-id "$AUTH" --json
ifytv episode events --project "$PROJECT" --run-id "$RUN_ID" --after-seq "$EVENT_SEQ" --authorization-id "$AUTH" --json
```

## 6. 在画布配音、剪辑与发布

逐句用音频卡绑定角色和台词，已有录音按原卡采用。缺配音用画布音色。音乐有两种来源。用户提供的音频挂到音频卡直接采用。需要生成歌曲时，用 [单卡生成](#直接操作卡片) 的音乐模式，它按给定歌词演唱，要求音色详情里 `features.music` 为 `true`。需要画布音色之外的声音时，同一位置可用音色生成（`features.voice_design`）按描述造一个音色，或用克隆（`features.voice_clone`）拿用户给的一段 MP3 或 WAV 参考音频复刻。纯配乐和音效没有可生成的模型，只能用用户素材。整集计划里可以写 `kind:"audio"`、`config.role:"music"` 的音乐步骤，条件与单卡相同（`features.music` 为 `true`），它按歌词生成并作为音轨输出。音效步骤仍不可执行，会让整集的报价和执行受阻。云端时间线支持片段裁剪、音轨、字幕和淡入淡出转场（每个片段 `transition_ms`，100 至 2000 毫秒，不改变总时长）。叠化转场和成片封面仍不支持，用户要求时说明当前做不到，封面可另放一张图片卡。云端合成后同一张发布视频卡可播放，再按用户需要取回 MP4。

验收先核对原卡、素材连线和 `artifact.node_id`，再用 `canvas fetch` 取回成片跑 `episode audit`，逐句核对字幕、声音角色和口型。能操作浏览器时在原发布卡点播放并刷新后再播。没有浏览器时把「原卡播放」和「字幕实际可见」标为未验证，请用户打开画布链接确认。分别报告能确认和缺证据的检查项。只对确认错位且用户许可的镜头做局部返修，保留其他选片。读 [审片与按镜头返修](references/production.md#审核及按镜头返修)。

## 最小验收

- [ ] 原画布能看见剧本、逐镜分镜、台词及采用的角色参考，阶段分组及素材依赖易于追溯。
- [ ] 用户提供的图、音、视频各在对应原生卡上被采用，缺项显示实际使用的画布模型与任务。
- [ ] 卡片上保存提示词、任务进度、失败原因和选中结果，刷新或新会话可找回同一组卡。
- [ ] 合成和发布在同一画布，成片落在原发布卡。原卡播放和字幕可见已在浏览器确认，或已明确标为未验证并交给用户确认。
- [ ] 接口、模型、授权和报价不满足时能保留阶段成果，操作状态写清且没有重复派单。
