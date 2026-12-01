---
name: ifytv
description: 用户要查看或接手 IFYTV 云画布，读取卡片、素材或任务，或从一句话、剧本及参考素材制作与续做短剧、漫剧、分镜、配音和视频时使用。适用于要求把内容、模型任务及成片保留在同一张 IFYTV 云画布的工作。单纯剧本润色、第三方画布或通用剪辑使用对应能力。
---

# IFYTV 云画布制作

云画布是作品的制作记录。剧本、分集、台词、分镜和提示词写在文本卡，角色基准和分镜图放在图片卡，配音、音乐和音效放在音频卡，镜头与成片放在视频卡。保存阶段分组、素材连线、原任务、选片及发布卡。用户给画布链接就操作原画布。用户要新建或从零生成且没给链接时，默认建到「我的画布 → 云端画布」，明确指定团队时才选择该团队。

用户只要求某一阶段时，完成该阶段及其缺失前置步骤。有参考或已有选片时优先复用，只有缺失项调用对应画布模型。用户明确只要本地成品时才走 [独立本地合成](references/production.md#本地可修订时间线)。云画布工作流中，模型、授权、报价或站点接口缺失时，在原画布保留完成的阶段，报告具体缺项。禁止以本地视频或音频替代画布生成来交付这个工作流。

## 进入画布

按 [鉴权与定位](references/interfaces.md#鉴权与定位) 固定原站点和设备授权。未登录时展示本次浏览器授权链接，再用同一个 ID 等待。授权页上新建画布、编辑画布、挂载素材、移入回收站、图片与配音生成是五个独立勾选项（以页面实际文案为准），只在批准的那一刻生效。任务需要改卡、挂素材或生成时，给出链接的同时请用户勾选对应项。移入回收站只在用户明确要求删除画布时才请用户勾选。用户只要求查看时停在读取。

读到项目后先查 `canvas access`。`canvas_access.permissions` 的 `edit`、`attach`、`manage`、`run_media` 和 `operation_types` 是这台设备在该项目能做的全部动作，`canvas.can_edit` 只表示账号的项目编辑资格。缺少某项时完成可做的部分并说明缺的是哪个勾选项。补权限需要用户同意后 `ifytv auth logout` 再重新登录批准。用户只给了画布名称时，用 `canvas list --query` 在已授权的画布里按标题找，多个同名时请用户选。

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

用户要求改某张卡、补几张卡、连线、挂素材、选片或在一张卡上生成时，直接操作那几张卡，无需建整集计划。整集制作里计划没有覆盖的卡片调整也走这里。字段、操作类型和输入规格见 [卡片操作与单卡生成](references/interfaces.md#卡片操作与单卡生成)。

```sh
ifytv canvas edit --project "$PROJECT" --revision "$REVISION" --spec "$OPS" --request-id "$EDIT_REQUEST" --authorization-id "$AUTH" --json
ifytv canvas edit-status --project "$PROJECT" --request-id "$EDIT_REQUEST" --authorization-id "$AUTH" --json
ifytv canvas upload --project "$PROJECT" --file "$FILE" --authorization-id "$AUTH" --json
ifytv canvas quote --project "$PROJECT" --node "$NODE" --revision "$REVISION" --model "$MODEL" --spec "$INPUT" --authorization-id "$AUTH" --json
ifytv canvas generate --project "$PROJECT" --node "$NODE" --revision "$REVISION" --model "$MODEL" --spec "$INPUT" --quote-id "$QUOTE_ID" --currency "$CURRENCY" --budget-units "$BUDGET_UNITS" --request-id "$RUN_REQUEST" --authorization-id "$AUTH" --json
ifytv canvas run-status --project "$PROJECT" --node "$NODE" --request-id "$RUN_REQUEST" --authorization-id "$AUTH" --json
```

- **改结构。** `OPS` 是 `{"operations":[...]}`，一批最多 64 条，整批成功或整批不生效。用最新快照的 `revision`，回执里的新 `revision` 用于下一批。按快照里已有卡的 `position` 和 `size` 排位，新卡放进对应分组且不压住已有卡。只有用户要求删除时才写删除操作，仍有连线的卡和非空分组要先处理连线和成员。
- **挂本地素材。** `canvas upload` 返回 `canvas_upload.upload_id`，再用一条 `asset.attach` 把它挂到同类型的卡上，之后从快照读正式素材 ID。暂存 ID 会过期，上传后尽快挂接。
- **单卡生成。** 目标是已有的图片、音频或视频卡。图片和音频卡已有结果时可以在原卡再生成，新结果作为候选加入，原来选中的素材保持不变，需要换用时再发一条 `asset.select`。每次生成出一份结果，要多个候选就分次提交。先 `canvas quote`，把 `node_quote.max_units` 和币种告诉用户并取得同意，再用同一份 `INPUT` 和 `revision` 提交 `canvas generate`。报价约 5 分钟过期。之后只用 `canvas run-status` 续查原运行。
- **画布本身。** 改标题用 `canvas rename --project "$PROJECT" --revision "$REVISION" --title "$TITLE"`。用户明确要求删除画布时用 `canvas trash --project "$PROJECT" --revision "$REVISION"`，它把画布移入回收站，用户可在网页回收站恢复，设备不能彻底删除。执行前向用户复述画布标题并取得确认。移入后这台设备读不到该画布。
- **协作者改动。** 读完画布后记下 `revision`。再次操作前用 `canvas changes --after-revision "$LAST_REVISION"` 只看这之后改过的卡片和连线，回执里的 `next_revision` 作为下次的起点，`has_more` 为 `true` 时接着查。有改动时按 `nodes[]` 和 `connections[]` 重新读快照里对应的项，再决定是否提交。没有改动就不必重读整张画布。
- **历史版本与批注。** `canvas versions` 列出保存的版本，`canvas restore --version-id "$VERSION" --revision "$REVISION"` 用已读到的修订号把画布恢复到某个版本，恢复后修订号前进。批注用 `canvas comments` 读，`canvas comment --spec "$COMMENT" --request-id "$COMMENT_REQUEST"` 写，同一条请求 UUID 重复提交返回原批注。要改状态用 `canvas comment-resolve --comment-id "$COMMENT_ID" --resolved true|false`。回复别人批注前先读原文和相关卡片，只在用户要求时改状态。恢复版本会覆盖之后的编辑，执行前向用户说明并取得确认。
- **额度。** 上传或配音前可用 `ifytv account usage --authorization-id "$AUTH" --json` 看个人空间用量、当日上传次数和当日免费配音次数。它不含账户余额，余额以报价和提交回执为准。
- **请求键。** 每次编辑和每次生成各用一个提交前已保存的新 UUID。响应丢失时先用原 UUID 查 `canvas edit-status` 或 `canvas run-status`，查不到再用原 UUID、原文件和原 `revision` 重发同一条命令。换内容必须换 UUID。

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
