# 画布功能与 Agent 能力对照

本文对照 IFYTV 云画布网页（`D:/桌面/video`，`dev` 分支 `e24797ff`）上用户能做的操作和 Agent 通过本 CLI 能做的操作，列出差距和补齐方式。网页功能来自对 `canvas-web/web/src` 的源码梳理，未逐项在浏览器里验证。后端结论均指向所读文件。

## 结论

Agent 只能走 `/api/v1/cli/*` 设备授权接口（`backend/internal/api/episode_routes.go`）。CLI 已接上这批接口的全部写操作和查询，只缺 `GET /versions/{version_id}` 单版本详情。差距在站点只开放了画布的一个子集：

- 卡片结构只能建 `group`、`text`、`image`、`audio`、`video` 五种（`canvasproject/agent_canvas_graph.go:29`）。
- 单卡生成只支持图片、音频、视频（`api/canvas_agent_node_plan.go`），且参数比网页窄。
- 画布管理、素材库、工作流、生成历史、分享等网页功能都只挂在 `RequireSession` 的网页路由上（`canvasproject/http.go:61-136`），设备无法调用。

网页上的卡片工具大多不是独立服务端功能，而是浏览器端在两样东西上的组合：调用模型（不同的提示词模板、尺寸、`mode`、参考图），或在本地用 Canvas、WebCodecs、ffmpeg.wasm 处理媒体。补齐时按实现方式分四类：

| 类别 | 含义 | 补齐方式 |
| --- | --- | --- |
| 本地 | 浏览器本地处理，不调模型 | CLI 用 Go 图像库或 FFmpeg 复现，产物经 `canvas upload` + `asset.attach` 挂到新卡或原卡 |
| 模型参数 | 走模型，Agent 单卡生成缺参数或模式 | 站点放开单卡生成参数，CLI 加对应命令和提示词模板 |
| 文本模型 | 走文本或视觉模型 | Agent 本身就是语言模型，由 Agent 完成后写文本卡；需要结果落在专用卡上的再开站点接口 |
| 站点接口 | 只有网页会话路由 | 新增设备授权路由，必要时新增授权勾选项 |

## 一、卡片工具

### 图片卡

网页的图片生成由浏览器直连模型网关：无参考图走 `tasks/generations`，有参考图走 `tasks/edits`（`services/api/image.ts:798-922`）。Agent 路径在 `canvasproject/episode_media_provider.go:649-686`，只发 `model`、`prompt`、按比例换算的 `size`（16:9、9:16、1:1 三档）、`n=1` 和最多 8 张参考图，没有 `mask`、`background`、`quality`、任意 `WxH` 和 `n>1`。

| 工具 | 类别 | 网页实现 | 补齐 |
| --- | --- | --- | --- |
| 复制提示词 | 本地 | 读 `metadata.prompt` | 快照已有 `prompt`，无需补 |
| 反推提示词 | 文本模型 | 文本卡 + 配置卡，图片作 `input_image` 发 `/v1/responses`（`project.tsx:4750`） | Agent 下载图片自行反推，写文本卡 |
| 替换 / 上传 | 本地 | 本地存储后替换 | 已有：`canvas upload` + `asset.attach` |
| 蒙版重绘 | 模型参数 + 本地 | `tasks/edits` 带 `mask` 文件，长边 2048，提示词 `canvas.projectPage.maskPrompt`，再本地合成回原图（`project.tsx:5056-5140`） | 站点：图片单卡生成接受蒙版素材和显式尺寸。CLI：`canvas tool inpaint` 生成蒙版并合成 |
| 框选抠图 | 本地 | 用笔刷蒙版做 alpha（`canvas-image-data.ts:183`） | CLI：`canvas tool cutout --mask` |
| 智能抠图 | 模型参数 | 编辑请求带 `background:"transparent"`（`project.tsx:5512`） | 站点：放开 `background`。CLI：模板 `cutoutAutoPrompt` |
| 标记识别 | 文本模型 | 裁出区域发视觉模型，提示词 `IMAGE_MARK_RECOGNIZE_PROMPT` | Agent 自行识别 |
| 涂鸦标注 | 本地 | 浏览器合成涂鸦后上传 | CLI：`canvas tool annotate` 叠加 Agent 给出的矩形、箭头和文字 |
| 裁剪 | 本地 | Canvas `drawImage` | CLI：`canvas tool crop` |
| 旋转 / 翻转 | 本地 | Canvas 变换，替换原卡素材 | CLI：`canvas tool rotate` / `flip` |
| 宫格拆分 | 本地 | 按网格切成多张新卡 | CLI：`canvas tool split` |
| 放大 | 本地 | Canvas 重采样，长边上限 4096 | CLI：`canvas tool resize` |
| 超分 | 模型参数 | 编辑请求，尺寸至少 2 倍、`quality:"high"`，模板 `superResolvePrompt` | 站点：放开 `size`、`quality` |
| 扩图 | 模型参数 + 本地 | 本地把原图垫到透明画布再编辑，`buildOutpaintPrompt`，结果本地合成（`canvas-outpaint.ts`） | 站点：放开 `size`。CLI：垫图、模板、合成 |
| 换视角 | 模型参数 | 编辑请求，模板 `anglePrompt` + 角度描述 | CLI：模板。比例跟随原图需站点放开 `size` |
| 角度分镜 / 场景分镜 | 模型参数 | 每个预设一次编辑，最多 8 个 | 同上，CLI 批量提交 |
| 布光 | 模型参数 | 编辑请求，`buildLightingPrompt` | 同上 |
| 姿势重绘 | 模型参数 + 本地 | 本地画骨架图作第二张参考 | CLI：按关节坐标画骨架图后作参考 |
| 角色三视图 | 模型参数 | 固定 `2048x1152`，模板 `characterSheet.prompt` | 站点：放开 `size` |
| 720° 全景 | 模型参数 | `3840x1920`、`quality:"high"`，两次编辑，标记 `metadata.panorama` | 站点：放开 `size`、`quality` 和 `panorama` 卡片设置 |
| 宫格预设（8 种） | 模型参数 | 一次编辑出一张宫格图，长边 2048 跟随原图比例 | 同上，模板 `imagePresets.items.<id>.prompt` |
| 图层编辑 | 本地 | 浏览器合成器 | CLI：`canvas tool compose` 按 JSON 叠图和文字；不保存可再编辑的 `layerDocument` |
| 批量张数 | 模型参数 | 一个任务 `n` 张 | 站点：放开 `count>1`，或 CLI 分次提交 |
| 风格 / 镜头预设 | 模型参数 | 在提示词后追加预设文案 | CLI：附带预设表 |

### 视频卡

网页的视频工具全部落到 `POST /api/v1/tasks`（`api/server.go:571`），Agent 单卡生成也走同一处理器（`api/episode_video.go:311`）。差别在 Agent 侧的校验：

- 卡片模式 `motion`、`edit`、`extend` 不被识别，要先换成网关模式（`text`→`text_to_video`，`motion`→`image_to_video`，`omni`/`edit`/`extend`→`omni`，`first_last_frame` 不变）。这一步可以在 CLI 做。
- `dialogue_mode` 必填，`require_lip_sync=true` 被拒（`episode_video_spec.go:77,103`）。
- 超分用途的模型被能力目录、报价和预检全部过滤（`episode_catalog.go:222`，`episode_video.go:87`，`episode_catalog_validation.go:364`），超分档位报价返回空。
- 不支持实名素材的 `asset://` 引用。

| 工具 | 类别 | 网页实现 | 补齐 |
| --- | --- | --- | --- |
| 文生、图生、首尾帧、全能参考 | 模型参数 | 见上方模式映射 | CLI：接受卡片模式名并映射 |
| 截帧（首、尾、当前、指定时间） | 本地 | `<video>` + Canvas 导出 PNG | CLI：`canvas tool frame --at`，FFmpeg 截图，建图片卡 |
| 裁剪时长 / 画面 | 本地 | WebCodecs，回退 ffmpeg.wasm | CLI：`canvas tool trim` / `crop` |
| 分离音轨 | 本地 | ffmpeg.wasm 导出音频 | CLI：`canvas tool extract-audio`，建音频卡 |
| 去字幕 / 去图标 | 模型参数 | `omni` + 原视频，模板 `videoErase.*`，区域写进提示词 | CLI：模板与区域描述 |
| 局部重绘 | 模型参数 + 本地 | 本地切 2–15 秒片段，`omni` + 关键帧和蒙版图，生成后本地拼回前后段 | CLI：切片、提交、拼接 |
| 智能续写 | 模型参数 + 本地 | 本地取尾帧和尾段，`image_to_video`，可选本地拼接 | CLI：取尾帧、提交、拼接 |
| 动作迁移 | 模型参数 + 本地 | `omni`，人物图 + 动作片段（≤14.5 秒） | CLI：切片、提交 |
| 画质增强 | 站点接口 | 用途为 upscale 的视频模型（`canvas-video-upscale.ts`） | 站点：能力目录、报价、预检放开超分模型，免去 `dialogue_mode` |
| 拆解分析 | 本地 + 文本模型 | 浏览器检测镜头切换，视觉模型分析，结果只存在本地 | CLI：FFmpeg 场景检测输出镜头表，分析由 Agent 完成，写文本卡 |
| 发布到抖音 | 站点接口 | `/api/v1/douyin/publish`，需绑定抖音账号 | 见「需要确认」 |
| 上传到实名素材库 | 站点接口 | 账号路由，含活体检测 | 不适合设备，见「需要确认」 |

### 音频卡

网页音频生成走 `/api/v1/canvas/audio/tasks`（`canvasproject/audio_tasks.go:341`）。Agent 的 `EpisodeMediaSpec`（`episode_media.go:34`）缺 `format`、`speed`、`volume`、`pitch`、`polyphone`、`instructions`。

| 工具 | 类别 | 补齐 |
| --- | --- | --- |
| 生成参数 | 模型参数 | 站点：单卡生成接受上述六个字段，取值范围同网页（`audio.go:289-300`） |
| 裁剪 | 本地 | CLI：`canvas tool trim` |
| 播放倍速 | 卡片设置 | 只改 `metadata.playbackRate`，不改文件。站点：`node.update` 接受 `playback_rate` |
| 人声 / 伴奏分离 | 本地 | CLI：`canvas tool stems`，与网页同一 `pan` 滤镜，输出两张音频卡 |

### 文本卡与其他卡

| 功能 | 类别 | 补齐 |
| --- | --- | --- |
| 文本生成、AI 改写、提示词优化、翻译 | 文本模型 | Agent 自行完成，写文本卡（现有约定） |
| 由文本生成图片 | 结构 | 网页只建配置卡并连线，随后照常生成。Agent 可直接建图片卡并生成 |
| 配置卡 `config` | 站点接口 | 站点：`node.create` 接受 `config`，默认 `{content:"", status:"idle", generationMode:"image"}` |
| 分析卡 `skill` | 站点接口 | 站点：接受 `skill` 卡，新增设备路由调用 `/canvas/skill/analyze` 并写回分析结果 |
| 剧本卡 | 站点接口 + 文本模型 | 拆镜由 Agent 完成；站点：`node.update` 接受 `metadata.scriptCard` |
| 插件卡 | 站点接口 | 服务端没有插件卡结构，插件代码在浏览器运行。保持拒绝 |
| 撤销一次生成 | 结构 | 已有：`asset.select` 选回原素材 |

## 二、画布管理

站点的设备授权现在有五个勾选项：`workspace_management`、`media_generation`、`canvas_edit`、`canvas_attach`、`canvas_manage`（迁移 122、123、133）。新增勾选项要同时改迁移、`migrate_interrupted`、`episodeDeviceScopes`、`CanvasAgentScopes`、`readCanvasAgentDevice`、`/access` 响应、授权页勾选框和文案。新路由的通配段要加进 `episodeDeviceRoute`（`episode_routes.go:88`）。

| 功能 | 网页路由 | 建议设备权限 | 注意 |
| --- | --- | --- | --- |
| 复制画布 | `POST /canvas/projects/{id}/copy` | 新建权限 + 源项目读取 | 复制素材计入存储额度；为副本写 CLI 项目授权 |
| 转移到其他团队 | `POST …/{id}/transfer` | 管理 | 计费归属随之转移，清空文件夹和置顶 |
| 置顶 | `PATCH …/{id}` `pinned` | 读取 | 按用户保存，不改修订号 |
| 移到文件夹 | `PATCH …/{id}` `folder_id` | 编辑 | |
| 文件夹增删改 | `/canvas/folders` | 新建权限 | 改名和删除需团队管理员 |
| 设为团队模板 | 网页整份快照 `PATCH`，`snapshot.isTemplate` | 编辑 | 需新增 `project.template` 操作，避免整份覆盖 |
| 设封面 | `POST …/operations` 改 `/cover` | 编辑 | 需新增 `project.cover` 操作 |
| 回收站列表与恢复 | `GET /canvas/projects?deleted=1`，`PATCH deleted:false` | 管理 | 现有项目锁拒绝已删除项目，需单独的锁路径 |
| 彻底删除 | `DELETE …/{id}` | 新勾选项 | 不可恢复，现有文案写明设备不能彻底删除 |
| 公开 / 私有 | `PATCH …/visibility` | 新勾选项「分享与成员」 | |
| 协作者增删 | `POST/DELETE …/members` | 同上 | 会给对方发站内通知 |
| 分享链接 | `/canvas/projects/{id}/shares`、`/canvas/shares` | 同上 | 生成公开链接 |
| 从分享链接复制 | `POST /canvas/public/shares/{token}/copy` | 新建权限 | |
| 新建版本快照 | `POST …/versions` | 编辑 | 不改快照，无需编辑锁 |
| 单版本详情 | 设备路由已有 | 读取 | CLI 补 `canvas version` |
| 删除批注 | `DELETE …/comments/{id}` | 编辑 | 只能删自己设备身份写的，或管理权限 |
| zip 导出 / 导入 | 浏览器本地 | 读取 / 新建 + 挂素材 | CLI 用快照下载、建画布、上传挂接复现，格式兼容网页 `canvas-export.ts` |
| 素材库 | `/canvas/assets`、`/canvas/asset-folders` | 新勾选项「素材库」 | 公开素材进审核队列；按邮箱分享归入「分享与成员」 |
| 生成历史 | `/canvas/records/{kind}`，`/api/v1/task-history` | 读取 | 记录是浏览器同步的不透明 JSON |
| 工作流 | `/api/v1/workflows` | 新勾选项「工作流」 | 执行在浏览器里规划，Agent 按工作流节点逐卡生成；发布和分享归入「分享与成员」 |
| 画布设置 | `/canvas/settings/{section}` | 不开放 | 含自建渠道密钥和插件代码 |
| 实时协作锁 | 已生效 | — | Agent 写入已经过 `guardCanvasEdit` |

## 三、画布外模块

| 模块 | 现状 | 补齐 |
| --- | --- | --- |
| 媒体剪辑时间线 | 浏览器本地，导出用 ffmpeg.wasm | 已有 `episode export` 覆盖裁剪、混音和字幕。CLI 补转场；导出结果可挂回画布 |
| 分镜板 | 浏览器本地存储 | 没有服务端数据。Agent 用画布分组和文本卡表达分镜（现有整集约定） |
| 3D 导演台 | 浏览器 Three.js 渲染 | 无法在 CLI 复现，不补 |
| 数字人 | `/api/v1/digital-human/*`，网页会话 | 见「需要确认」 |
| 灵感库二创 | `/api/v1/inspiration*` | 见「需要确认」 |
| Kino 面板 | 浏览器内 Agent | 能力已被 CLI 覆盖 |

## 四、顺带发现的问题

设备路由 `POST /api/v1/cli/projects/{id}/comments` 直接解码 `CreateCommentInput`（`api/canvas_agent_history.go:77`）：

- `parent_id` 没有核对是否属于同一项目，`notifyProjectComment` 只按 ID 查父批注（`canvasproject/comments.go:217`）。
- `mentioned_user_ids` 没有核对是否为项目成员（`comments.go:228`），任意用户都会收到带项目标题的通知。

网页路由用的是同一段代码，已一并修复：父批注必须属于同一项目，被提及的用户必须能打开该项目，单条最多提及 50 人。

## 实施结果

用户确认开放全部四个新勾选项，并纳入数字人、发布到抖音和灵感库二创。实名素材库需要本人活体检测，不开放给设备。

| 批次 | 站点 | CLI |
| --- | --- | --- |
| 本地工具 | 无改动 | `canvas tool` 系列，包 `internal/mediatool` |
| 单卡生成 | 图片 `size`、`quality`、`background`、`mask_asset_id`；音频 `format`、`speed`、`volume`、`pitch`、`polyphone`、`instructions`；卡片模式映射；超分模型进入能力目录（`?purpose=upscale`）；`config`、`skill` 卡；`POST .../nodes/{node_id}/analyze` | `canvas quote/generate` 新字段，`canvas analyze`，`capabilities search --purpose upscale`，配方 `skills/ifytv/references/canvas-tools.md` |
| 画布管理 | 复制、转移、置顶、文件夹、回收站列表与恢复、版本快照、删除批注、生成记录；操作 `project.cover`、`project.template` | `canvas copy`、`transfer`、`pin`、`move`、`folders`、`folder-*`、`cover`、`template`、`trash-list`、`restore-trash`、`version`、`version-create`、`comment-delete`、`history` |
| 分享与彻底删除 | 迁移 136，勾选项 `canvas_share`、`canvas_purge`；公开与私有、成员、分享链接、从分享复制、抖音发布、彻底删除 | `canvas visibility`、`members`、`member-*`、`shares`、`share-*`、`purge`、`douyin-*` |
| 素材库与工作流 | 迁移 135，勾选项 `asset_library`、`workflows` | `assets ...`、`workflow ...`，`workflow apply` 在 CLI 侧把工作流放进画布 |
| 数字人与灵感库 | 复用 `media_generation`，估价签发 15 分钟有效的报价凭证 | `dh ...`、`inspiration ...` |

仍未覆盖或有差异：

- 图片单卡生成 `count` 只能为 1，多候选分次提交。图片网关是否接受 `size`、`quality`、`background`、`mask` 未在真实网关验证。
- 视频卡的两段式分辨率升级无法报价，因为一次预留只覆盖一个上游请求。
- 标注和合成不支持文字；合成不保存网页可再编辑的图层文档。
- 网页现已没有抖音绑定入口，未绑定时设备发布返回 `douyin_not_bound`。
- 插件卡、画布设置（含渠道密钥和插件代码）、3D 导演台和分镜板本地数据保持网页专用。
- 删除数字人形象和浏览器拼接接口未开放。
