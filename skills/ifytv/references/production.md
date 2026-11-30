# 整集预检、共享资产与返修

仅在用户要求整集制作、接手续做、复用以前的素材或审核返修时加载。站点支持情况看实际回执。

## 从可用模型收敛到可执行计划

```sh
ifytv capabilities search --kind model --produces video --authorization-id "$AUTH" --json
ifytv capabilities get --kind model --id "$VIDEO_MODEL" --authorization-id "$AUTH" --json
ifytv capabilities search --kind voice --authorization-id "$AUTH" --json
ifytv capabilities get --kind voice --id "$VOICE" --authorization-id "$AUTH" --json
ifytv episode validate --spec "$PLAN" --json
ifytv episode validate --spec "$PLAN" --project "$PROJECT" --authorization-id "$AUTH" --json
```

使用实际 `capability_catalog.items` 和 `capability.input_schema`、`output_schema`、`limits`、`features`。目录用 `next_cursor` 翻页。若已知是旧站点且缺新目录，沿用 `models` 和 `media capabilities` 可证的范围。用户请求的参考图、配音或口型能力不可确认时按缺项说明，暂缓涉及该能力的提交。镜头有对白且必须使用参考录音时核对引用音频与口型功能分别支持。

[三镜整集计划](../examples/episode-plan.json) 源于虚构故事。复制到作品目录，为新一集生成 UUID，替换 `__IMAGE_MODEL_ID__`、`__VIDEO_MODEL_ID__` 和 `__VOICE_ID__`，按所选模型回执调整时长、画幅、模式、音频槽位和模型字段。保留图、音、视频、渲染与发布的真实依赖，生成结果用 `from_step_id` 和 `output_slot` 绑定。已有素材使用项目有权引用的 `asset_id`。独立时间线和其他镜头的任务保持不变。

离线预检返回 `episode_plan` 的镜头、步骤和时长统计，检查编号、字段、时间、槽位和 DAG。带项目的预检还核对账号权限、模型 schema 和项目资产，回执在 `episode_preflight`。预检不会提交生产任务。错配时修正相应字段后重查。在提交前写入 `plan_path`、`episode_id`、`plan_version`、选定能力和预检结果。通过后按 [云端整集运行](interfaces.md#云端整集运行) 保存计划与报价。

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
