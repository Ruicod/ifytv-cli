# 整集预检、共享资产与返修

仅在用户要求整集制作、接手续做、复用以前的素材或审核返修时加载。站点支持情况看实际回执。

## 从可用模型收敛到可执行计划

```sh
ifytv canvas models --json
ifytv capabilities search --kind model --produces image --authorization-id "$AUTH" --json
ifytv capabilities search --kind model --produces video --authorization-id "$AUTH" --json
ifytv capabilities get --kind model --id "$VIDEO_MODEL" --authorization-id "$AUTH" --json
ifytv capabilities search --kind voice --authorization-id "$AUTH" --json
ifytv capabilities get --kind voice --id "$VOICE" --authorization-id "$AUTH" --json
ifytv episode validate --spec "$PLAN" --json
ifytv episode validate --spec "$PLAN" --project "$PROJECT" --authorization-id "$AUTH" --json
```

`canvas models` 只读站点画布公布的模型。按 `canvas_model_catalog.channels[].capability` 比对图片、视频和音频，并用 `models[].model` 核对用户指定 ID。网页目录有该模型、设备目录查不到可用项时，向用户说明当前设备没有可执行条目，保留原模型和卡片等待权限或服务端修复。文本不需要选模型。剧本、分镜和提示词由你自己撰写后写入文本卡，目录里的文本模型只供用户在网页上使用。

`available: true` 表示该设备可发现这项能力。执行前核对详情中的 `input_schema`、`output_schema`、`limits` 和 `features`，再做项目预检与报价。若 `features.episode_image_execution` 为 `false`，暂停相应的整集生图步骤。图片还可检查 `capability_catalog.diagnostics.image` 和详情 `capability.billing_hint.image_reason`。出现 `image_budget_unverifiable` 时保留原图和待补图片卡，已有任务按原请求查找，等站点能给出并强制执行费用上限后再安排新图。目录用 `next_cursor` 翻页。镜头要求用户参考录音时分别核对音频输入和口型能力。图生视频同时筛选 `--accepts image --produces video`，逐句配音选择 `voice`。音色详情的 `features.music` 为 `true` 时，可在单张音频卡按歌词生成歌曲，整集步骤里的音乐和音效仍不可生成，见下节。

[三镜整集计划](../examples/episode-plan.json) 源于虚构故事。复制到作品目录，为新一集生成 UUID，把 `plan_version` 设为高于该集已保存草稿的版本，替换 `__IMAGE_MODEL_ID__`、`__VIDEO_MODEL_ID__` 和 `__VOICE_ID__`，按所选模型回执调整时长、画幅、模式、音频槽位和模型字段。保留图、音、视频、渲染与发布的真实依赖，生成结果用 `from_step_id` 和 `output_slot` 绑定。已有素材使用项目有权引用的 `asset_id`。独立时间线和其他镜头的任务保持不变。

离线预检返回 `episode_plan` 的镜头、步骤和时长统计，检查编号、字段、时间、槽位和依赖。带项目的预检还核对账号权限、模型参数和项目资产，回执在 `episode_preflight`。资源或参数有误时先修正再重查。若原生生产版本只因模型、音色、发布能力或目录不可用而未通过，仍可用 `episode plan` 保存待补卡片。收到 `episode_run.status: blocked` 时保留 `canvas_layout` 和 `plan_issues`，能力恢复后更新同一集的计划。保存计划不会建生成任务。

## 画布原生整集执行

`DRAFT` 是当前草稿的 UTF-8 JSON 文件。保留同一集的 UUID，逐次提交使用增加的 `plan_version`、最新画布修订号和独立请求 UUID。下面是单个剧情草稿示例，示例里的 `episode_id` 只作占位，每一集都要换成自己新生成的 UUID。草稿用了版本 1 之后，同一集的生产计划从版本 2 起。

```json
{"workflow":"canvas-native-v1","canvas_phase":"draft","episode_id":"15917ac9-3fdf-4909-8378-8bb6f2fc9984","plan_version":1,"ratio":"9:16","scenes":[{"scene_id":"sc01","order":1,"script":"邮差翻过信封，看到明天的邮戳。"}],"entities":[],"shots":[],"steps":[]}
```

每个版本先写剧本和分镜文本。草稿回执给出 `canvas_layout.groups`、`script_node_ids`、`storyboard_node_ids`。后续以同一集、新版本、`canvas_phase:"production"` 写入媒体卡和依赖，复用原草稿的卡片。核对 `publish_node_id`、原生类型和范围后再生成。已被采用的角色图、录音和镜头使用对应项目资产和卡片，以 `asset_id`、`audio_asset_id` 或 `target_node_id` 固定；新图、配音、视频或音效依赖按 `from_step_id`、`output_slot` 绑定。用户提供的本地参考用 `canvas upload` 暂存，再用 `canvas edit` 的 `asset.attach` 挂到对应卡，见 [卡片操作与单卡生成](interfaces.md#卡片操作与单卡生成)。暂存 ID 和临时 URL 不作正式素材，计划里只写快照读到的素材 UUID。

```sh
ifytv episode validate --project "$PROJECT" --spec "$PLAN" --authorization-id "$AUTH" --json
ifytv episode plan --project "$PROJECT" --revision "$REVISION" --spec "$PLAN" --request-id "$PLAN_REQUEST" --authorization-id "$AUTH" --json
ifytv episode quote --project "$PROJECT" --run-id "$RUN_ID" --plan-hash "$PLAN_HASH" --canvas-native --authorization-id "$AUTH" --json
ifytv episode resume --project "$PROJECT" --run-id "$RUN_ID" --revision "$REVISION" --plan-hash "$PLAN_HASH" --request-id "$RESUME_REQUEST" --quote-id "$QUOTE_ID" --currency "$CURRENCY" --budget-units "$BUDGET_UNITS" --canvas-native --authorization-id "$AUTH" --json
ifytv episode status --project "$PROJECT" --run-id "$RUN_ID" --canvas-native --authorization-id "$AUTH" --json
ifytv episode status --project "$PROJECT" --request-id "$RESUME_REQUEST" --operation resume --canvas-native --authorization-id "$AUTH" --json
ifytv canvas fetch --project "$PROJECT" --asset "$ASSET" --out "$OUT" --authorization-id "$AUTH" --json
```

- 报价和执行都只选择本次需要的步骤时，在两条命令各重复传相同的 `--step-id`。角色图先于依赖的分镜图，分镜图先于依赖的视频，用户素材即使复用也保留卡间连接。依照 [幂等回执与报价规则](interfaces.md#云端整集运行) 继续同一运行，响应超时先查原请求。
- `episode_run.steps[].node_id` 和快照 `links` 是媒体原卡的追溯入口。核对 `project_id`、`run_id`、`episode_id`、草稿或生产阶段，以及任务、卡片、选中素材和实际项目连接。完成后 `artifact.node_id` 必须等于原 `canvas_layout.publish_node_id`，再核对浏览器首播、刷新播放和用户可见字幕。下载只是从画布取回已完成成片。
- 运行带有 `plan_issues`（`status: blocked`）时，`--canvas-native` 的报价和恢复会整体返回 `canvas_workflow_not_ready`，包括其中本来可执行的图片和配音步骤。先按 `plan_issues` 换成可用的模型或音色，或去掉无法执行的步骤，用更高的 `plan_version` 保存同一集，问题清零后再报价。当前站点可执行 `kind:"audio"` 且 `config.role:"music"` 的音乐步骤，前提是音频路由为支持演唱的格式；`role:"sfx"` 仍报 `model_not_available`，不要写音效步骤，改用已挂到音频卡的用户素材。
- 计划暂时无法清零、但某张图片或某句配音可以先做时，改用 [单卡生成](interfaces.md#卡片操作与单卡生成) 在对应空卡上完成，再把结果以 `asset_id` 或 `audio_asset_id` 写进下一版计划。报价未知时暂停该步骤和依赖它的步骤。禁止改用本地渲染、合成后上传、或新建另一套卡来代替这次画布制作。

## 跨集复用已选母版

```sh
ifytv library list --project "$PROJECT" --kind character --query "$NAME" --authorization-id "$AUTH" --json
ifytv library save --project "$PROJECT" --spec "$ASSET_SPEC" --request-id "$LIBRARY_REQUEST" --authorization-id "$AUTH" --json
ifytv library attach --project "$PROJECT" --entity "$ENTITY" --version "$ENTITY_VERSION" --request-id "$ATTACH_REQUEST" --authorization-id "$AUTH" --json
```

同一画布的不同集可复用项目母版。在目标项目内按角色稳定 ID、版本与别名匹配，确认命中的故事身份后再挂载。为新画布制作时，仅使用该画布已获准的素材 ID。仅在用户要登记作品资产、且项目已有采用的素材时保存。例子里的 UUID 使用实际素材 ID。

```json
{"entity_id":"postman","kind":"character","name":"邮差","aliases":["黄围巾邮差"],"description":"深蓝雨衣和黄色围巾","baseline_asset_ids":["db554bb8-cc31-4279-8fad-5c0f1e816e99"]}
```

`library.items[]` 是项目可用的目录，`library_asset` 是保存或挂载回执。把挂载返还的本项目 `baseline_asset_ids`、版本和 `voice_id` 记入 `state/assets.json`，新计划使用这些 ID。换装、年龄和道具变化使用新的显式版本。未知结果用原项目、请求 ID 和规格重试。站点无库或不可访问时继续复用原项目已有资产。

## 本地可修订时间线

合成时可用 `clips` 和可选 `audio_tracks`。对白和字幕的毫秒坐标相对裁剪后的片段，全局音轨的 `start_ms` 相对整集。$TIMELINE 是本地 UTF-8 JSON 的路径，$FINAL 是从结果交付目录取的目标文件。按需叠加原声、场景音效和音乐。各编辑层最终混成一条 AAC 音轨。完整时长、字幕和画布出片需以实际验收为准。

```json
{"ratio":"9:16","clips":[{"video":"shots/s01.mp4","in_ms":300,"out_ms":9800,"keep_original_audio":true,"original_audio_gain_db":-10,"dialogue":[{"audio":"assets/line01.mp3","start_ms":500,"end_ms":4000,"text":"这封信是写给我的。"}]},{"video":"shots/s02.mp4","in_ms":0,"out_ms":10000}],"audio_tracks":[{"audio":"assets/rain.mp3","start_ms":0,"in_ms":1000,"out_ms":19000,"gain_db":-20}]}
```

```sh
ifytv episode export --spec "$TIMELINE" --out "$FINAL" --json
```

返修时只替换时间线中指定镜头的源文件或裁剪，再渲染。一致的剧本、素材和镜头成片继续复用。旧的 `shots[]` 规格仍有效。增益范围为 -60 至 12 dB，默认原片静音。选择保留原声时，原片在裁剪范围内须有可用音轨。全局轨不得超出成片或源音频。

## 审核及按镜头返修

```sh
ifytv episode render-status --project "$PROJECT" --run-id "$RUN_ID" --render-id "$RENDER_ID" --authorization-id "$AUTH" --json
ifytv episode review --project "$PROJECT" --run-id "$RUN_ID" --spec "$REVIEW_SPEC" --request-id "$CHECK_REQUEST" --authorization-id "$AUTH" --json
ifytv episode review --project "$PROJECT" --run-id "$RUN_ID" --check-id "$CHECK_ID" --authorization-id "$AUTH" --json
ifytv episode audit --spec "$AUDIT_SPEC" --json
ifytv episode revise --project "$PROJECT" --run-id "$RUN_ID" --revision "$REVISION" --plan-hash "$PLAN_HASH" --spec "$CHANGES" --request-id "$EDIT_REQUEST" --authorization-id "$AUTH" --json
```

- 审核整集时，从采用的 `render` 步骤取 `task_id` 作 `RENDER_ID`。云端 `REVIEW_SPEC` 使用 `episode_render` 中绑定的 `asset_id` 和 `timeline_hash`（SHA-256），再加 `check_types[]`（`decode`、`captions`、`alignment`、`lipsync`、`voice`）和可选 `lines[]`。返修前核对审核回执的素材与时间线对应当前采用结果，再按 `items` 的镜头、对白、状态和证据判断。审核完成与每句合格是独立结果。
- 本地 `AUDIT_SPEC` 包含 `media`、可选 `duration_ms` 和 `lines[]`。每句说明 `shot_id`、`line_id`、`character_id`、`text` 和以最终成片为起点的绝对毫秒 `start_ms`/`end_ms`。`observed` 可填写独立核对的台词 `transcript`、实际 `character_id`、`mouth_start_ms`/`mouth_end_ms` 及音色是否与角色参考一致的 `voice_matches_reference`。真实解码、时长与逐句对照见 `episode_audit`。缺证据的检查项标为未验证。
- 自动转录可在 `AUDIT_SPEC` 指定 `speech_model`，指向本地 whisper.cpp 的 GGML 模型，绝对路径或相对规格文件的路径均可。需要带 `whisper` 滤镜的 FFmpeg，使用第一条音轨和本地 CPU。查看 `speech_recognition_status` 和每句的 `transcript_source`、`transcript_finding`、可用的 `model_transcript`。识别片段跨句、时间不明确或疑似错词时，回听后再决定是否返修。角色、音色和口型分别需要独立的证据。[FFmpeg whisper 滤镜](https://ffmpeg.org/ffmpeg-filters.html#whisper)
- 已有可核对的质量失败且在用户授权范围内才发修改。`CHANGES` 包含 `changes[]`，每项 `op`（`patch_shot`、`select_asset`、`attach_baseline`）、`target_id`、`value`。把 `episode_edit.reused_steps` 留在原状态，只为 `invalidated_steps` 中用户允许重做的步骤报价、恢复。用返回的新计划和准确版本。审核不触发视频返修，返修建单按原用户预算单独核对。
- 为每个审核或修改动作保留不同且稳定的请求 UUID。保存原任务与已有选片。发生冲突时重新读取实际画布和整集运行。
