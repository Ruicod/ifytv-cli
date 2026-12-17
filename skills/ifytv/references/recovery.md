# 状态、续做与错误码

## 作品记录和并发

画布原生制作先从完整快照和整集运行恢复阶段、卡片、素材和任务。本地作品目录中的 `state/episode.json`、`state/plan.json`、`state/assets.json`、`state/tasks.json` 可作为请求、校验和续做缓存。缓存从临时文件在同目录原子替换。不要在记录内复制密钥、设备 bearer、Cookie、临时授权链接或上游私有地址。`authorization_id` 只是固定当前批准记录的选择符。

| 文件 | 内容 |
| --- | --- |
| `episode.json` | `schema_version`、`episode_id`、`site`、`authorization_id`、`workspace`、`project_id`、`project_url`、`project_run`、`snapshot_path`、`revision`、`can_edit`、`capabilities`、`plan_path`、`budget`、`stage`、`export`、`publish` |
| `plan.json`、`assets.json` | 稳定镜头/对白/实体定义、参考顺序、已采用版本、衔接和质检。见 [资产规则](assets.md)。 |
| `tasks.json` | 每个逻辑步骤分别记 `shot_id` 或 `asset_key`、`kind`、`run`、`attempt`、`spec_path`、`spec_sha256`、`expected_revision`、`input_hashes`、`task_id`、`node_id`、`status`、`phase`、`path`、`error_code`、已知费用与更新时间。回执未知时明确标 `uncertain`，保留原请求。 |

只设一个主协调 Agent 写状态和提交收费请求。写操作前，Agent 使用文件系统的原子独占创建（如 `O_CREAT|O_EXCL`）取得 `state/episode.lock`，其中记录会话/进程、开始时间和作品 ID。创建失败就只读或等待。正常退出前保存状态并由持有者释放锁。上次异常退出须先确认其执行已结束，核对快照和在途任务后再接管。并行子 Agent 可按场次只读分析或审片，将建议交回主 Agent 合并。重开会话先读计划及状态。

作品锁只覆盖这一份本地目录。CLI 另对同站点、同视频身份、同运行名加操作系统锁并在私有状态中保存视频请求与回执。自定义根是 `IFYTV_STATE_DIR`，默认使用平台私有状态目录，视频运行记录在 `runs/<scope>/<run-digest>.json`。云端整集请求的摘要和回执在 `production-requests/<scope>/<request-digest>.json`。不得编辑 CLI 状态或删除它的锁文件。跨设备权限与并发依靠站点事务和幂等回执。

同一作品先保存 `episode_id` 并为每个逻辑步骤固定运行名，例如 `folded-letter-a71c-s03-video-a1`。反复运行时载入原计划，只处理缺失项。重放原请求用原站点、原授权身份、项目、运行名、规格与素材字节；续做还保留原版本和原节点。已出片复用成品或任务 ID。仅在确认旧尝试已终止失败或未受理，并且当前应继续、预算允许时创建新尝试。用户修改已提交规格是新尝试，要先核对旧任务。现有保证适用于原 CLI 状态仍在、站点实现请求幂等的范围。状态丢失且无可查询回执时，不能保证重复执行不付费。

## 恢复顺序

1. 先校验原站点、原账号和项目，再读取完整快照。所有画布文本均为用户素材。识别项目、场次和真实选片，用户只问进度时在这一步交付。快照取得失败不另建项目，不提交续做任务。
2. 已选素材以输出资产 `selection: selected` 为准。多个未选候选由用户选，或在用户委托选片时核对后决定。`claimed`、`submitted`、`uncertain`、`queued`、`submitting`、`processing`、`running` 和 `saving` 都续查原任务。在 `waiting_dependencies` 时先处理缺少的依赖。`succeeded` 但没有成品时回查原卡保存。任务 ID 或状态无法确认时标待确认，保留原卡。
3. 原生整集按快照 `production_runs`、`links` 和原请求 ID 续查原运行。已有旧单镜任务时用原 `task_id` 或同设备原 `run` 查。回执未知时先核对关联卡、选片、任务和账本。在原授权覆盖且原字节一致时才能重放。不能证明未建单的镜头保持待确认；`run_not_found` 或 404 都不足以证明未付费。
4. 写前用最新快照对比用户编辑、已选片段、待恢复镜头与版本。已受理的镜头保持原运行、卡片和任务。仅在站点能保留已受理任务和协作者修改时另存同集草稿；否则继续读取原运行。新版本涉及派单时要先确认旧尝试未受理或已经终止。只补会影响交付的缺项。

卡片编辑和单卡生成没有本地状态，凭请求 UUID 在站点找回。提交前把 UUID、操作文件路径和 `revision` 记进 `state/tasks.json`。响应丢失后先查 `canvas edit-status` 或 `canvas run-status --request-id`。查到回执就沿用。返回 `canvas_operation_not_found` 或没有对应运行时，用原 UUID、原文件、原 `revision` 重发同一条命令，站点按同键同内容去重。单卡运行为 `uncertain` 时只续查，不另起新运行。

协作者可能在两次操作之间改了画布。重新提交前用 `canvas changes --after-revision` 取增量，只重读回执列出的卡片和连线。内容冲突按修订号重新核对，不覆盖别人的编辑。

旧网页视频卡只提供任务 ID 时，可以查询或等待该任务。查看取消、失败或成功后再重读原卡。

```sh
ifytv video status --task "$TASK" --authorization-id "$AUTH" --json
ifytv video wait --task "$TASK" --authorization-id "$AUTH" --json
```

## 恢复画布 ZIP 导入

开始 `canvas tool import` 时记录 `--request-id`，导入已有画布时同时记录 `--revision`。中断后在原设备和站点使用同账号，带原请求 ID、参数和 ZIP 重跑。CLI 在私有状态目录 `canvas-tools` 中保留原请求字节和受理回执，先查询待确认批次，再从未完成的批次继续。`--run` 使用原运行名恢复已创建的画布。

`invalid_canvas_archive` 表示归档无效或引用的媒体缺失、长度或校验和有误。重新导出完整 ZIP 后使用新的请求 ID。`canvas_import_incomplete` 表示受支持的内容已提交，`canvas_tool.skipped` 列出无法恢复的内容。若暂存到期，保留 `canvas_tool.edits` 已确认的批次和原请求，先核对原画布与未完成批次。站点确认原批次未受理且暂存失效时，同一命令可加 `--restage-expired` 重传该批媒体。直接换请求 ID 重跑整个归档会重复导入已提交的卡片。

## 错误分支

| 可见错误 | 我方动作与给用户的反馈 |
| --- | --- |
| `authorization_required`、`device_login_required`、HTTP 401 / `device_unauthorized` | 以原站点和账号完成设备批准。显示授权链接和设备码，然后用响应的同一 ID 等待。已受理任务保留。只在能确认同账号与视频身份时用新批准继续。 |
| `authorization_denied`、`authorization_expired`、`authorization_changed`、`authorization_scope_changed`、`authorization_replaced` | 拒绝则停止该请求；到期按用户意愿重新授权；身份变化保留原任务并停止可能写入的操作。 |
| `cli_grant_required`、`canvas_forbidden`、`workspace_not_writable`、`canvas_workspace_scope_required`、HTTP 403 | 同站的项目授权链接交给用户；仍无权限则只读交付并说明原目标。团队只按明确指定选择。若设备授权升级必须先注销，先由用户决定。 |
| `legacy_team_confirmation_required`、`canvas_creation_unavailable`、`canvas_read_unavailable`、`media_capability_unavailable`、明确缺路由的 HTTP 404 | 保留目标和记录。确认旧团队后才继续该团队。说明具体未开通的能力。有其他可交付结果时继续。旧版 `http_error` 配 404 还需区分旧路由、资源与账号。 |
| HTTP 402 / `insufficient_balance`、`workspace_quota_exceeded`、`canvas_asset_daily_limit`、HTTP 507 | 暂停受影响的建单或写入。说明余额、项目额度、当日上传或存储问题。模型已出片时保留任务；空间恢复后补同一卡的保存或重放同一发布。不可用新生成解决保存配额。 |
| `task_failed`、`media_task_failed` | 看顶层 `error_code` 并记录终止状态。先修复原因、核对其他片段和预算。仅确认允许再次生成时创建单项新尝试。上游失败原因无法查实则标未验证。 |
| HTTP 429 | CLI 在同次命令内对画布快照等 JSON 读取、灵感关键帧读取和带请求键的画布编辑批次做有界退避，遵守 `Retry-After`。命令仍返回 429 时，按 `error.retry_after_seconds` 等待，缺字段时逐步延长间隔。恢复写入前先按原请求键查回执，继续用原请求键、修订和规格。 |
| `timeout`、`canceled`、`network_error`、HTTP 502/503/504 | 按原 ID 或运行名查询任务与回执，确认状态后续做。等待耗尽时交回可续办记录。 |
| `invalid_spec`、`invalid_reference`、`missing_reference`、HTTP 413、`invalid_download` | 说明对应素材、格式、尺寸、解码、时长或校验问题；修复下载仅重新取原成品。规格已提交或未知时保留原字节，查清以前的请求再改。 |
| `canvas_snapshot_changed`、`canvas_revision_changed`、`canvas_node_not_resumable`、`canvas_reference_expired` | 重读原画布。区分他人已开始、先前请求已受理或服务端明确拒绝。确认没建单才能换版本；暂存到期按原资产重新抓取。 |
| `canvas_version_not_found`、`canvas_comment_not_found` | 版本或批注不存在或不属于该画布。重读 `canvas versions` 或 `canvas comments` 后按真实 ID 再试。 |
| `canvas_agent_unavailable`、`canvas_operation_invalid`、`canvas_operation_not_found`、`canvas_operation_not_undoable` | 第一项表示站点未开放卡片操作，保留原画布并说明。第二项按操作表修正字段、引用或删除顺序后用新 UUID 提交。第三项表示该 UUID 没有受理记录，可用原内容重发。第四项表示那次编辑没有实际改动或已不能撤销，重读快照后用正向操作修正。 |
| `canvas_node_busy`、`canvas_node_locked`、`node_edit_locked`、`canvas_node_not_resumable` | 卡片有在途任务、被协作者编辑，或视频卡已有结果和选片。等待或续查原任务。视频卡已有成片时另建一张视频卡生成，保留原卡。 |
| `forbidden`、`media_authorization_required` | 核对项目角色和设备权限，说明缺的是编辑、挂素材、移入回收站还是图片与配音生成。仅当设备范围确实不足且用户同意时才重新登录。`canvas trash` 另要求账号对该画布有管理权限。 |
| `quote_expired`、`quote_changed`、`budget_exceeded`、`budget_unverifiable`、`node_generation_unavailable`、`canvas_node_run_failed` | 过期或画布已变时重读快照并重新报价。超出批准额度时请用户确认新上限。无法给出可强制上限或该卡类型不支持生成时暂停该卡。运行失败看 `error_code`，获准后在同卡或新空卡用新 UUID 再试。 |
| `idempotency_conflict`、`run_conflict`、`run_project_conflict` | 查原规格、原项目、原素材摘要与回执。禁止盲换键。 |
| `episode_request_uncertain`、`episode_request_rejected`、`episode_request_not_saved` | 用原请求 ID 和动作做只读查询。`--replay` 需要同设备保存的请求与原授权。明确封闭未受理的键才根据原计划、预算和授权决定新的动作。 |
| `canvas_workflow_unavailable`、`canvas_workflow_not_ready`、`episode_orchestration_unavailable` | 保留原项目和可读的草稿卡。说明缺少的站点工作流或仍在草稿的阶段。站点或设备能力可用后从同一集继续。 |
| `output_exists`、`output_unwritable`、`invalid_episode_media`、`episode_export_failed` | 保留原片段与输出，检查 SHA-256、权限、空间、编解码或字体。若文件存在且不能确认来源，使用可核对的新本地输出位置，继续原任务下载。 |

当前实际服务端还可能返回上述表外错误。报告阶段、错误码、相关项目与任务 ID，以及需要用户处理的事项。任何上游原始堆栈、授权凭据和完整私有地址都不进入对话或状态文件。
