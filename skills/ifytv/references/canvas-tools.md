# 网页卡片工具的 Agent 复现

网页画布上走模型的卡片工具，大多是在浏览器里拼好提示词、尺寸和参考图，再提交一次图片或视频生成。Agent 不开浏览器，按下面的配方用本地 `ifytv canvas tool` 处理素材，再对图片卡或视频卡执行 `canvas quote` 和 `canvas generate`。提示词照抄网页的中文模板。来源以 `文件:键或函数` 标注，路径相对网页源码 `canvas-web/web/src`，i18n 键都在 `i18n/locales/zh-CN.ts`。`{{x}}` 为占位符，`\n` 为换行。

单卡生成的输入契约正在与本文同步扩展，以 [卡片操作与单卡生成](interfaces.md#卡片操作与单卡生成) 和 `capabilities get --kind model` 的 `input_schema` 为准。`ifytv canvas tool <子命令>` 的参数一律先看 `ifytv canvas tool <子命令> --help`，本文不写具体参数。

## 通用

### 输入字段（扩展后）

| 卡片 | 字段 |
| --- | --- |
| 图片 | `prompt`、`ratio`，可选 `image_size`（`1K`/`2K`/`4K`）、`reference_asset_ids[]`（≤8，有参考图即走编辑接口）。新增 `size`（`"WxH"`，给出时覆盖 `ratio` 和 `image_size`）、`quality`（`low`/`medium`/`high`）、`background`（`auto`/`opaque`/`transparent`）、`mask_asset_id`、`count`（只能为 `1`，要多张候选就分次报价和提交，每次结果成为该卡一个候选）。 |
| 视频 | `mode` 可用卡片模式名或网关模式名，`prompt`、`duration`、`ratio`、`dialogue_mode`（超分模型以外必填）、`resolution`、`image_asset_ids[]`、`video_asset_ids[]`、`audio_asset_ids[]`。 |
| 卡片设置 | `node.update` 的 `settings`：图片 `panorama`（布尔）、音频 `playback_rate`、文本 `scriptCard`。 |

`mask_asset_id` 是本项目的 PNG 图片素材，**透明像素表示要重绘的区域**，尺寸与第一张参考图相同，且至少要有一张参考图。

### 尺寸

网页对 `size` 的校验（`services/api/image.ts:validateImageSize`）：宽高为正整数且是 16 的倍数，长边 ≤ 3840，长短边比 ≤ 3，总像素在 655360–8294400 之间。Agent 自己算 `size` 时套用同一规则。

**跟随原图，长边 2048**（`lib/canvas/canvas-image-presets.ts:resolveImagePresetSize`，编辑类工具经 `resolveSourceEditSize` 调用）。设原图为 `W×H`：

1. 比例超过 3:1 时按 3:1 截：`w=min(W,3H)`，`h=min(H,3W)`。
2. `scale = min( max(2048/max(w,h), sqrt(655360/(w·h))), sqrt(8294400/(w·h)) )`。
3. 宽高各乘 `scale` 后向下对齐到 16。若总像素低于 655360，改为向上对齐。
4. 对齐后若比例超过 3:1，短边改为 `ceil(长边/3/16)·16`。

例：1920×1080 得 2048×1152，1080×1920 得 1152×2048，1024×1024 得 2048×2048。

原图像素优先取卡片素材的 `naturalWidth/naturalHeight`（`sourceImagePixelSize`）。拿不到时下载素材自行读取。

### 报价、提交与挂接

1. 本地处理的产物用 `ifytv canvas upload` 上传，再用一条 `asset.attach`（在 `canvas edit` 里）挂到同类型卡上，从快照读正式 `asset_id`，参考图、蒙版、参考视频都填这个 ID。
2. 网页工具的结果都落在**新卡**上，并从原卡连线。Agent 照做：`node.create` 新卡，加 `connection.create`（原卡到新卡），再在新卡上生成。
3. 先 `canvas quote`，把 `node_quote.max_units` 和 `currency` 告诉用户并取得同意，再用同一份 `INPUT`、`--model`、`--revision` 执行 `canvas generate`。多次生成的工具（角度或场景分镜多张、全景两段、续写后拼接）**每次都单独报价**，可以先汇总告诉用户再逐次提交。
4. 网页的工具一律 `count:"1"`。单卡生成也一次一张，用户要多张候选时分次报价和提交。

网页给编辑请求加的「参考图编号」前缀（`lib/image-reference-prompt.ts:buildImageReferencePromptText`）和视频请求的编号说明由网页客户端拼接，Agent 只写模板正文。

## 图片卡工具

### 蒙版重绘

- 模板 `canvas.projectPage.maskPrompt`：

  ```
  只修改蒙版透明区域，其他区域保持不变。{{prompt}}
  ```

  `{{prompt}}` 是用户想要的改动。
- 网页（`pages/canvas/project.tsx:maskEditImageNode`）：编辑接口，参考图只有原图一张，蒙版与原图同尺寸，涂抹处透明、其余为不透明白色（`components/canvas/canvas-node-mask-edit-dialog.tsx:buildEditMask`）。`size` 跟随原图长边 2048，不传 `quality`、`background`。返回整张图后，本地只取蒙版区域贴回原图像素尺寸，边缘羽化约长边的 0.4%（`lib/canvas/canvas-image-data.ts:composeMaskedEdit`）。
- Agent：
  1. 按要改的区域做蒙版 PNG（原图尺寸，改动处 alpha=0，其余白色不透明），上传、挂到一张图片卡上取 `asset_id`。
  2. 新卡生成：`{"prompt":"…","ratio":"…","size":"<长边2048>","reference_asset_ids":["<原图>"],"mask_asset_id":"<蒙版>"}`。
  3. 下载结果，执行 `ifytv canvas tool merge-masked-edit`（参数见 `--help`），产物上传后用 `asset.attach` 挂回新卡并 `asset.select`。

### 智能抠图

- 模板 `canvas.editors.cutoutAutoPrompt`（`canvas.imageTools.cutoutAutoPrompt` 文字相同）：

  ```
  把画面主体完整抠出来：只保留主体本身，去掉全部背景，主体边缘干净自然、可保留发丝细节；不要改变主体的颜色、材质与光影。输出透明背景的 PNG。
  ```

- 网页（`project.tsx:cutoutImageNode`）：编辑接口，参考图为原图，`size` 跟随原图长边 2048，`background:"transparent"`。
- Agent：`{"prompt":"<模板>","ratio":"…","size":"…","background":"transparent","reference_asset_ids":["<原图>"]}`。
- 用户已圈好区域、只要按区域抠图时不调模型，直接执行 `ifytv canvas tool cutout --mask`（参数见 `--help`）。

### 超分

- 模板 `canvas.generation.superResolvePrompt`：

  ```
  基于参考图做高分辨率增强（超分）：保持构图、主体、颜色、材质、文字与画面风格完全不变，不要改内容或重新设计，只提升清晰度与细节，输出更高分辨率（尽量 2K/4K）。
  ```

- 尺寸（`canvas-image-presets.ts:resolveSuperResolveSize`）：原图比例超过 3:1 时不可超分。`scale = min( max(2, sqrt(655360/(W·H))), 3840/max(W,H), sqrt(8294400/(W·H)) )`，宽高乘 `scale` 后向下对齐 16，总像素不足 655360 时改为向上对齐。结果宽或高不大于原图时，网页提示已达上限，不提交。
- 网页（`project.tsx:superResolveImageNode`）：编辑接口，参考图为原图，`quality:"high"`。返回图宽高不比原图大时判为失败。
- Agent：`{"prompt":"<模板>","ratio":"…","size":"<上式>","quality":"high","reference_asset_ids":["<原图>"]}`。只要放大、不要补细节时用本地 `ifytv canvas tool resize`。

### 扩图

- 提示词（`lib/canvas/canvas-outpaint.ts:buildOutpaintPrompt`，硬编码），两段之间空一行：

  ```
  {原卡 prompt，空时为：在原图基础上向四周扩展画面。}

  扩图要求：参考图中主体是原图、四周是透明的待补全区域；请把透明区域补全成自然延展的画面（背景、场景、空间与道具），与原图无缝衔接。主体保持原构图、比例与风格，不要改变主体的动作、服装、光影方向与整体色调。
  ```

- 画布尺寸（`canvas-outpaint.ts:resolveOutpaintEdgesLayout`）：每边扩展比例 0–0.5（相对原图宽或高）。`raw = (W·(1+左+右)) × (H·(1+上+下))`。总像素超出 655360–8294400 时整体等比缩放到区间内，长边不超过 3840。再对齐 16，对齐后仍越界就宽高各加或减 16。原图贴在 `(左·W·sx, 上·H·sy)`，`sx`、`sy` 为目标宽高除以 raw 宽高。旧入口 `resolveOutpaintLayout` 按四边均分并可选比例（`1:1`、`16:9`、`9:16`、`4:3`、`3:4`、`3:2`、`2:3`），原图居中。
- 网页（`project.tsx:outpaintImageNode`）：本地把原图贴进目标画布、四周透明，参考图**只发这张垫图**，`size` 等于画布尺寸，不传 `quality`。结果比例与画布偏差 ≥2% 时判失败。成功后在模型成图里搜索原图位置（ZNCC，缩放 0.7–1.4 倍，平移 ±30%），把原图贴回并朝扩展方向渐变过渡。找不到可信位置时直接用模型成图（`lib/canvas/canvas-image-data.ts:composeOutpaintResult`）。
- Agent：
  1. 执行 `ifytv canvas tool pad-for-outpaint`（参数见 `--help`），得到垫图和画布尺寸，上传并挂接。
  2. 新卡生成：`{"prompt":"…","ratio":"…","size":"<画布宽x高>","reference_asset_ids":["<垫图>"]}`。
  3. 网页会把原图贴回。CLI 若提供对应的合成子命令就照做，否则直接采用模型成图并告诉用户（`canvas tool` 列表里没有扩图专用的合成子命令）。

### 换视角

- 模板 `canvas.generation.anglePrompt`：

  ```
  基于参考图重新生成同一主体的新视角，保持主体、颜色、材质和画面风格一致，不要只做透视变形。{{angle}}。
  ```

- `{{angle}}` 取 `canvas.generation.angleLabel`：`AI 多角度：{{horizontal}}，{{pitch}}，镜头距离 {{distance}}，{{lens}}镜头`（`lib/canvas/canvas-generation-helpers.ts:buildAngleLabel`）。

  | 参数 | 范围 | 填法 |
  | --- | --- | --- |
  | 水平角 `h` | -180–180 | 0 为 `正面视角`，>0 为 `向右旋转 {h} 度`，<0 为 `向左旋转 {abs(h)} 度` |
  | 俯仰角 `p` | -45–45 | 0 为 `水平视角`，>0 为 `俯视 {p} 度`，<0 为 `仰视 {abs(p)} 度` |
  | 镜头距离 | 1–10，保留一位小数 | 如 `4.8` |
  | 镜头 | 广角或标准 | `广角` 或 `标准` |

  用户另写的补充提示词空一行接在模板后（`components/canvas/canvas-angle-control.ts:appendAnglePrompt`）。网页的快捷档（`canvas-node-angle-dialog.tsx:ANGLE_TABS`）：默认 0/9/4.8/标准；鱼眼 0/9/3.4/广角，补充 `极度特写镜头，广角镜头，边缘带有鱼眼畸变效果`；倾斜 26/16/4.5/标准，补充 `dutch angle，tilted frame`；正面俯拍 0/36/5；正面仰拍 0/-30/4.4；全景 0/44/8。
- 例：`基于参考图重新生成同一主体的新视角，保持主体、颜色、材质和画面风格一致，不要只做透视变形。AI 多角度：向右旋转 30 度，俯视 9 度，镜头距离 4.8，标准镜头。`
- 网页（`project.tsx:generateAngleNode`）：编辑接口，参考图为原图，`size` 跟随原图长边 2048。
- Agent：`{"prompt":"…","ratio":"…","size":"…","reference_asset_ids":["<原图>"]}`。

### 角度分镜与场景分镜

- 模板 `canvas.editors.angleStoryboardTemplate`：

  ```
  参考图片，帮我生成 {{count}} 张分镜图片，不同机位角度 [{{items}}]，保持主体一致、材质与风格统一、居中构图
  ```

  模板 `canvas.editors.sceneStoryboardTemplate`：

  ```
  参考图片，帮我生成 {{count}} 张分镜图片，不同运镜和角度，不同的视角和景别 [{{items}}]，居中构图
  ```

- 每个预设单独出一张，`{{count}}` 固定填 `1`，`{{items}}` 填该预设的文案（`lib/canvas/canvas-angle-storyboard.ts:buildStoryboardFramePrompt`）。用户补充说明空一行接在后面。一次最多 8 个预设（`STORYBOARD_MAX_FRAMES`）。

  | 角度分镜 id | `items` | 场景分镜 id | `items` |
  | --- | --- | --- | --- |
  | `front` | 正面平视 | `closeShot` | 近景 |
  | `frontLeft` | 左前 45° 斜侧视角 | `mediumShot` | 中景 |
  | `frontRight` | 右前 45° 斜侧视角 | `longShot` | 远景 |
  | `left` | 正侧 90° 视角 | `deepFocus` | 深景深 |
  | `back` | 背面视角 | `shallowFocus` | 浅景深 |
  | `topDown` | 俯视（高机位） | `topDown` | 俯视 |
  | `lowAngle` | 仰视（低机位） | `birdView` | 鸟瞰 |
  | `birdView` | 鸟瞰全景 | `oblique` | 斜侧视角 |
  | `overShoulder` | 过肩视角 | `lowAngle` | 下面视角 |
  | `closeUp` | 特写镜头 | `extremeCloseUp` | 极端特写 |
  | `extremeCloseUp` | 极端特写 | `closeUp` | 特写 |

- 网页（`project.tsx:createStoryboardNodes`）：每个预设建一张新卡，参考图都是原图，`size` 跟随原图长边 2048，两张一批并发。卡片标题为 `{工具名} · {预设名}`。
- Agent：每个预设建一张新卡并从原卡连线，逐张报价和提交。

### 布光

- 提示词（`lib/canvas/canvas-lighting.ts:buildLightingPrompt`，硬编码）：

  ```
  {头}{灯1}；{灯2}…。保持主体、构图、材质、镜头与画面内容完全不变，只改变光照方向、明暗与阴影。
  ```

  头：命中预设时为 `重新打光，采用{预设名}：`，否则为 `重新打光：`。每盏灯写成 `{灯位}：{类型}，强度 {1–10}/10，颜色 {#RRGGBB}，来自{方位}、{高度}`。

  | 项 | 规则 |
  | --- | --- |
  | 灯位 | 第 1–4 盏依次为 `主光`、`辅光`、`轮廓光`、`背景光`（`canvas.editors.lightingPrimary` 等），最多 4 盏 |
  | 类型 | `hard` 为 `硬光（边缘清晰的强光）`，`soft` 为 `柔光（柔和过渡）` |
  | 方位 | 方位角 0–359，0 为相机方向、顺时针。`round(角/45)%8` 依次为 正面、右前方、右侧、右后方、背面、左后方、左侧、左前方 |
  | 高度 | 俯仰角 -30–90：≥60 为 接近正上方，≥25 为 高位，≥-5 为 与主体同高，其余为 低于主体 |

  预设（`LIGHTING_PRESETS`，名字取 `canvas.editors.lightingPresets.*`，格式为 类型/强度/颜色/方位角/俯仰角）：

  | 预设 | 灯 |
  | --- | --- |
  | 三点布光 `threePoint` | soft/8/#FFF3E0/315/45；soft/4/#DCEBFF/45/15 |
  | 伦勃朗布光 `rembrandt` | hard/7/#FFD9A0/315/40 |
  | 分割光 `split` | hard/8/#FFFFFF/90/10；hard/3/#CFE4FF/270/10 |
  | 顶光戏剧 `topDrama` | hard/9/#FFFFFF/0/85 |
  | 动漫柔光 `animeSoft` | soft/6/#FFF0F6/330/35；soft/5/#E6F0FF/150/30 |
  | 赛博朋克 `cyberpunk` | hard/8/#FF2D95/270/20；hard/8/#00D2FF/90/20 |
  | 自然光 `natural` | soft/6/#FFF6E5/315/55；soft/3/#E8F2FF/200/25 |
  | 黄金时刻 `goldenHour` | soft/7/#FFB35C/260/12 |
  | 蓝调时刻 `blueHour` | soft/4/#3AA0FF/280/18；soft/2/#6C5CE7/80/20 |
  | 高调光 `highKey` | soft/9/#FFFFFF/320/50；soft/8/#FFFFFF/40/45；soft/6/#FFFFFF/0/10 |
  | 低调光 `lowKey` | hard/5/#FFE0B2/300/30 |
  | 轮廓光 `rim` | hard/8/#FFFFFF/180/40；soft/4/#FFE3C2/340/20 |
  | 剪影 `silhouette` | soft/9/#FFFFFF/180/25 |
  | 霓虹灯 `neon` | hard/7/#FF2D95/250/15；hard/7/#00E5C0/110/15 |
  | 实景光 `practical` | soft/5/#FFD9A0/20/20 |
  | 明暗对比 `chiaroscuro` | hard/9/#FFFFFF/320/35 |
  | 篝火光 `firelight` | soft/7/#FF8A3D/330/-10 |
  | 月夜神秘 `moonlit` | soft/4/#CFE4FF/300/60 |

  例（三点布光）：`重新打光，采用三点布光：主光：柔光（柔和过渡），强度 8/10，颜色 #FFF3E0，来自左前方、高位；辅光：柔光（柔和过渡），强度 4/10，颜色 #DCEBFF，来自右前方、与主体同高。保持主体、构图、材质、镜头与画面内容完全不变，只改变光照方向、明暗与阴影。`
- 网页（`project.tsx`，布光生成）：编辑接口，参考图为原图，`size` 跟随原图长边 2048，结果卡 `metadata.lighting` 存灯光参数。`settings` 白名单没有该键，Agent 不写。
- Agent：`{"prompt":"…","ratio":"…","size":"…","reference_asset_ids":["<原图>"]}`。

### 姿势重绘

- 提示词（`project.tsx`，姿势生成）：以下三段用换行连接，空段跳过：原卡 `prompt`、姿势描述、`canvas.pose.followInstruction`：

  ```
  Follow the pose shown in the skeleton image (the last reference image). Keep the person's identity, clothing, lighting and background otherwise unchanged.
  ```

  姿势描述是一句英文，例如 `Standing with right arm raised above the head.`（`lib/canvas/canvas-pose.ts:extractPoseFromImage`、`describePose`）。
- 骨架图（`canvas-pose.ts:poseToDataUrl`）：384×512 白底 PNG。OpenPose COCO-18 关键点，骨骼为 `#111827` 线、线宽 `max(2, 宽/110)`。头、颈、双髋为红点 `#dc2626`，其余为蓝点 `#2563eb`，半径 `max(3, 宽/70)`。人物面向镜头，人物右侧在画面左边。
- 网页：编辑接口，参考图**依次为原图、骨架图**，`size` 跟随原图长边 2048。
- Agent：`canvas tool` 里没有画骨架的子命令。Agent 按上述规格自己生成骨架 PNG，上传挂接后执行 `{"prompt":"…","ratio":"…","size":"…","reference_asset_ids":["<原图>","<骨架图>"]}`。

### 角色三视图

- 模板 `canvas.imagePresets.characterSheet.prompt`：

  ```
  基于参考图中的人物提取角色设计，生成专业的三视图设定稿：在同一张画面里从左到右依次排开正面、侧面、背面三个全身像，三个视角的人物比例、大小与站姿保持一致（自然站姿、双臂自然下垂），纯白色背景，无多余动作和表情。严格保持角色的发型、发色、服装款式、配色、材质、配饰与整体画风跟参考图一致，结构准确、线条干净，适合作为角色设定参考图。
  ```

- 网页（`project.tsx:generatePresetImageNode`，`canvas-image-presets.ts:CHARACTER_SHEET_PRESET`）：编辑接口，参考图为原图，固定 `size:"2048x1152"`，不传 `quality`。
- Agent：`{"prompt":"<模板>","ratio":"16:9","size":"2048x1152","reference_asset_ids":["<原图>"]}`。

### 720° 全景（两段）

- 第一段模板 `canvas.imagePresets.panorama.prompt`：

  ```
  任务：以上传参考图作为视觉基准，生成标准720°等距圆柱全景贴图 equirectangular panorama，图像宽高比严格为2:1。\n【核心规则】\n1. 保留参考图内全部已有景物、物体造型、色彩、光影、材质、植被类型、环境氛围，禁止修改、替换、扭曲原图可见区域里任何物体；只对参考图缺失的环绕区域做环境延展补全，严禁改动原图已有内容，禁止凭空新增无关物体。\n2. 补全区域必须遵循参考图的统一光照、时间、天气、透视尺度，属于同一场景自然延续，不能出现风格割裂、复制粘贴式重复景物，不重复参考图里的树木、道路、山体。\n3. 画面水平中线严格为地平线，画面上半部分为天空区域，下半部分为地面区域。\n4. 严格遵守等距圆柱投影数学规则：经度沿水平方向均匀分布，纬度沿垂直方向均匀分布。天顶、地面区域仅做投影正常压缩，严禁出现放射状拉丝、扇形爆炸畸变、发散扭曲。\n5. 地平线整体连续平滑，仅存在场景自然起伏，不能出现大幅度弯曲、断裂。\n6. 天空云层自然连续环绕，云层形态过渡柔和；地面地形、植被纹理连续自然，地形起伏逻辑合理。\n7. 画面最左侧边缘和最右侧边缘景物无缝衔接，能够完整环绕360°，左右两端环境、光照、色彩保持连续统一。\n8. 禁止额外添加：人物、车辆、动物、建筑、广告牌、标识、电线、人造设施。\n【输出要求】\n输出干净全景贴图，不带边框、网格线、分屏、文字、水印、标记、UI元素。\n禁止出现放射状扭曲，天空拉丝，地面扇形爆炸畸变，发散形变，复制重复山体，复制重复树木，重复景物，复制粘贴，断裂道路，悬浮路面，扭曲水面，塌陷地形，物体拉伸变形，地平线剧烈弯曲，地平线断裂，左右边缘无法衔接，风格割裂，光影不一致，人物，车辆，建筑，楼房，广告牌，文字，水印，边框，网格，分屏，标记，UI，畸形物体，扭曲植被
  ```

- 第二段模板 `canvas.imagePresets.panorama.redrawPrompt`：

  ```
  这是一张已经补全四周环境的全景素材。请把它校正成严格的标准 720° 等距圆柱全景贴图（equirectangular，宽高比 2:1）：只做投影校正，不改动画面内容、不新增也不删除任何景物、不往画面外继续扩图。要求：画面水平中线严格落在水平的地平线上，上半幅天空、下半幅地面；经度沿水平方向、纬度沿垂直方向均匀分布；天顶与地面区域只做投影的正常压缩，严禁放射状拉丝、扇形爆炸畸变、发散扭曲；地平线整体连续平滑，只有场景自然起伏，不出现大幅度弯曲或断裂；天空云层自然连续环绕；最左端与最右端无缝衔接、可完整环绕 360°；不要边框、网格线、分屏、文字、水印、标记或 UI 元素。
  ```

- 网页（`generatePresetImageNode`，`canvas-image-presets.ts:resolvePanoramaSize`）：两段都用 `size:"3840x1920"` 和 `quality:"high"`。第一段参考图为原图。第二段参考图**只有第一段的结果**。中间结果不落卡，第二段失败时保留第一段的图并提示未做投影校正。结果卡 `metadata.panorama:true`，网页据此切换球面预览。
- Agent：
  1. 新卡第一段：`{"prompt":"<第一段>","ratio":"2:1","size":"3840x1920","quality":"high","reference_asset_ids":["<原图>"]}`。
  2. 同一张卡第二段：`{"prompt":"<第二段>","ratio":"2:1","size":"3840x1920","quality":"high","reference_asset_ids":["<第一段结果>"]}`。两段各报一次价。第二段结果成为候选后 `asset.select` 选中它。
  3. `node.update` 写 `settings:{"panorama":true}`。

### 宫格预设（8 种）

- 模板 `canvas.imagePresets.items.<id>.prompt`，按原文填入，不加其他内容：

  | id | 名称 | 模板 |
  | --- | --- | --- |
  | `multiCamera9` | 多机位叙事九宫格 | 以参考图为唯一参考，生成一张 3×3 九宫格的叙事画面：九个格子分别用不同机位与景别（远景、全景、中景、近景、特写、俯拍、仰拍、过肩、主观视角）表现同一场景、同一主体的连续叙事；格与格之间主体的外观、服装、配色、光线方向与整体风格保持一致，并有连续的镜头叙事关系。整张图按九宫格严格等分排布、格线清晰，不要在格内添加文字、水印或额外边框。 |
  | `narrativeNext3s` | 画面推演-3秒后 | 以参考图为起点，推演并生成 3 秒之后同一场景的画面：主体延续当前动作的自然后续（动作完成、位置小幅变化、表情推进），环境、光线、色调、机位与画风保持和参考图一致，不要换人、换景或改变构图比例。 |
  | `narrativePrev5s` | 画面推演-5秒前 | 以参考图为起点，倒推并生成 5 秒之前同一场景的画面：呈现主体当前动作发生前的自然状态（动作刚起势、视线与重心尚未到位），环境、光线、色调、机位与画风保持和参考图一致，不要换人、换景或改变构图比例。 |
  | `cinematicLighting` | 电影级光影校正 | 以参考图为基础做电影级光影校正：重新设计布光，加入明确的主光、辅光与轮廓光，强化明暗层次与体积感，统一色温并压出电影感的暗部与高光过渡（可采用青橙调或柔和低对比的胶片色调）。严格保持主体的外形、服装、材质、构图与画面内容不变，只调整光影与色彩氛围。 |
  | `textureDetail` | 细节纹理增强 | 以参考图为基础增强细节纹理：提升皮肤、毛发、布料、金属、木纹等材质的微观细节与清晰度，让质感更真实、层次更丰富，同时保持画面干净无噪点。严格保持主体的外形、构图、颜色与画面内容不变，不要新增或删除画面元素。 |
  | `panoramaExpand` | 全景镜头扩张 | 以参考图为参考并把镜头拉远为全景：扩大取景范围，补全主体周围被裁掉的环境、场景与道具，主体在画面中相对变小并保持原有位置关系与朝向；焦距拉远、透视自然，主体的外观、服装、配色、光线方向与整体风格保持一致。 |
  | `storyboard4` | 剧情推演四宫格 | 以参考图为唯一参考，生成一张 2×2 四宫格的剧情推演分镜：四个格子按时间顺序表现同一主体、同一场景的连续剧情推进（起、承、转、合各一格），主体的外观、服装、配色、光线方向与整体风格在四格之间保持一致。整张图按四宫格严格等分排布、格线清晰，不要在格内添加文字、水印或额外边框。 |
  | `continuity25` | 25宫格连贯分镜 | 以参考图为唯一参考，生成一张 5×5 的连贯分镜：25 个格子按从左到右、从上到下的顺序表现同一主体、同一场景的连续运动或剧情推进，相邻格子的动作与机位平滑衔接，主体的外观、服装、配色、光线方向与整体风格在全部格子中保持一致。整张图按 5×5 严格等分排布、格线清晰，不要在格内添加文字、水印或额外边框。 |

- 网页（`generatePresetImageNode`）：一次编辑出一张图，参考图为原图，`size` 跟随原图长边 2048，不传 `quality`。卡片标题为预设名。
- Agent：`{"prompt":"<模板>","ratio":"…","size":"…","reference_asset_ids":["<原图>"]}`。要把宫格图拆成单格时，用 `ifytv canvas tool split`。

### 风格与镜头预设

网页把选择存在卡片 `metadata.stylePreset` 和 `metadata.cameraShot` 上，生成时依次追加到提示词末尾，各段之间空一行，已包含的段不重复追加（`lib/canvas/canvas-shot-style.ts:withShotAndStyle`）。Agent 直接把文字写进 `prompt`。

- 风格段：`画面风格：{风格文案}`

  | id | 名称 | 风格文案 |
  | --- | --- | --- |
  | `cinematic` | 电影感 | 电影感画面：电影级布光与调色，宽银幕构图，高级感的明暗对比，真实质感 |
  | `documentary` | 纪实摄影 | 纪实摄影风格：自然光，真实生活场景，抓拍感，色彩克制 |
  | `commercial` | 商业广告 | 高端商业广告摄影：干净背景，精致布光，产品质感突出，色彩明亮通透 |
  | `filmRetro` | 复古胶片 | 复古胶片风格：暖色调，轻微褪色，胶片颗粒与漏光，90 年代氛围 |
  | `cyberpunk` | 赛博朋克 | 赛博朋克风格：霓虹灯光，雨夜湿润反光的街道，高对比的青色与品红色调，未来都市 |
  | `noir` | 黑色电影 | 黑色电影风格：黑白高反差，硬朗侧光与长阴影，悬疑氛围 |
  | `guochaoGold` | 国风颜彩鎏金 | 中式美学国风：颜彩配色、鎏金描边，传统纹样点缀，典雅华贵 |
  | `inkWash` | 水墨 | 中国水墨画风格：墨色浓淡渲染，大面积留白，写意笔触，宣纸质感 |
  | `gongbi` | 工笔重彩 | 工笔重彩风格：细腻勾线，矿物颜料的饱和色彩，绢本质感 |
  | `wuxia` | 古风武侠 | 古风武侠电影感：雾气山林、飘逸衣袂，青绿与暖金色调，侠气写意 |
  | `anime` | 日系动画 | 日系动画风格：清晰线条，赛璐璐上色，明亮通透的天空与光影 |
  | `ghibli` | 治愈手绘 | 温暖手绘动画风格：水彩背景，柔和自然光，田园治愈氛围 |
  | `comic` | 美式漫画 | 美式漫画风格：粗黑描边，网点阴影，强烈的色块对比与动势 |
  | `watercolor` | 水彩插画 | 水彩插画风格：通透的水彩晕染，纸张纹理，柔和的色彩边缘 |
  | `flat` | 扁平插画 | 扁平插画风格：简洁几何形状，干净的纯色块，少量渐变 |
  | `pixel` | 像素风 | 像素艺术风格：16-bit 复古游戏像素画，有限调色板，清晰像素边缘 |
  | `pixar3d` | 3D 动画 | 3D 动画电影风格：圆润可爱的角色造型，柔和全局光照，细腻材质 |
  | `clay` | 黏土定格 | 黏土定格动画风格：手捏黏土质感，指纹细节，柔和棚拍光 |
  | `lowpoly` | 低多边形 | 低多边形 3D 风格：几何切面，简洁配色，干净的光影 |
  | `isometric` | 等距微缩 | 等距视角 3D 微缩场景：精致小场景，柔和阴影，明快配色 |

- 镜头段：`摄影参数：{机身}，{镜头}，{焦距}，{光圈}。`，未选的项跳过，什么都没选时不加这一段。

  | 组 | 取值与文案 |
  | --- | --- |
  | 机身 | 电影机：ARRI Alexa 电影摄影机拍摄，电影级宽容度与色彩；RED：RED 数字电影机拍摄，锐利高动态范围；全画幅：全画幅无反相机拍摄，真实细腻；胶片：35mm 胶片相机拍摄，Kodak Portra 质感、细腻颗粒；中画幅：中画幅相机拍摄，层次丰富、过渡柔和；手机：手机拍摄，日常随拍质感；运动相机：运动相机拍摄，超广视角、沉浸感；无人机：无人机航拍，高空俯瞰视角 |
  | 镜头 | 定焦：定焦镜头；变形宽银幕：变形宽银幕镜头，椭圆焦外与横向炫光；广角：广角镜头，空间感强；长焦：长焦镜头，背景压缩；微距：微距镜头，极近距离细节；鱼眼：鱼眼镜头，强烈桶形畸变；移轴：移轴镜头，微缩模型效果；老镜头：复古老镜头，柔和低对比与光晕 |
  | 焦距 | 14/24/35/50/85/135/200，写作 `{n}mm 焦距` |
  | 光圈 | 1.4/2/2.8/4/5.6/8/16，写作 `光圈 f/{n}（{景深}）`。f≤2 为 浅景深、背景强烈虚化；f≤4 为 适中景深、背景轻微虚化；其余为 大景深、前后景都清晰 |

### 反推提示词

网页建一张文本卡和一张配置卡，用文本模型把图片作为输入（`project.tsx`，反推入口）。Agent 是视觉模型，直接下载图片自己写提示词，结果写进文本卡（`node.create` 的 `kind:"text"`，标题 `反推提示词`，从原图卡连线），不调生成。网页的任务说明 `canvas.projectPage.reversePreset`，仅供参考：

```
请根据参考图片反推一段适合用于 AI 生图的提示词。\n\n要求：\n1. 只输出提示词正文，不要解释。\n2. 覆盖主体、构图、风格、光线、色彩、材质、镜头和氛围。\n3. 尽量写成可直接用于生图模型的完整提示词。
```

## 视频卡工具

### 模式映射

网页的 `normalizeVideoGatewayMode`（`services/api/video.ts`）：`first_last_frame` 不变，`motion` 映射为 `image_to_video`，`omni`、`edit`、`extend` 映射为 `omni`，其余（含 `text`）映射为 `text_to_video`。提交前再按参考图调整（`video.ts:videoBillingParams`）：`first_last_frame` 没有参考图时降为 `text_to_video`；`text_to_video` 带参考图时升为 `image_to_video`。首尾帧只取前两张图。网页的视频和音频参考各最多 3 条。所选模型的 `input_schema` 不支持对应模式时，换模型再提交。

### 去字幕与去图标

- 智能擦除模板 `canvas.videoErase.smartPrompt.subtitle` 和 `canvas.videoErase.smartPrompt.icon`：

  ```
  请去除这段视频画面中出现的所有字幕（含台词字幕、标题字与说明文字）：自动定位全部字幕区域，把字幕完全擦除并把被字幕遮挡的画面内容自然补全。严格保持原视频的人物、动作、构图、运镜、光影、色调、画幅比例、时长与音频完全不变，不要添加任何新的文字、水印或图形。
  ```

  ```
  请去除这段视频画面中出现的所有图标（含台标、Logo、水印、角标与贴纸图形）：自动定位全部图标区域，把图标完全擦除并把被图标遮挡的画面内容自然补全。严格保持原视频的人物、动作、构图、运镜、光影、色调、画幅比例、时长与音频完全不变，不要添加任何新的文字、水印或图形。
  ```

- 框选擦除模板 `canvas.videoErase.boxPrompt.subtitle` 和 `canvas.videoErase.boxPrompt.icon`：

  ```
  请只擦除这段视频中以下指定区域内的字幕：\n{{regions}}\n把指定区域内的字幕完全去除，并把被字幕遮挡的画面内容自然补全；指定区域以外的画面必须与参考视频完全一致。严格保持原视频的人物、动作、构图、运镜、光影、色调、画幅比例、时长与音频不变，不要添加任何新的文字、水印或图形。
  ```

  ```
  请只擦除这段视频中以下指定区域内的图标（台标、Logo、水印、角标、贴纸等）：\n{{regions}}\n把指定区域内的图标完全去除，并把被图标遮挡的画面内容自然补全；指定区域以外的画面必须与参考视频完全一致。严格保持原视频的人物、动作、构图、运镜、光影、色调、画幅比例、时长与音频不变，不要添加任何新的文字、水印或图形。
  ```

- `{{regions}}` 每个区域一行，格式为 `{序号}. {方位}（水平 {左}%–{右}%、垂直 {上}%–{下}%）`，百分比取整（`lib/canvas/canvas-video-erase.ts:describeVideoEraseRegion`）。方位按区域中心所在的三等分格取 `canvas.videoErase.positions`：画面左上方、画面上方、画面右上方、画面左侧、画面中部、画面右侧、画面左下方、画面下方、画面右下方。宽或高小于 1.5% 的框忽略。没有有效框时改用智能擦除模板。例：`1. 画面下方（水平 30%–70%、垂直 62%–78%）`。
- 网页（`project.tsx:eraseVideoNode`）：模式 `edit`（即 `omni`），`videos` 只有源视频，不带图片。时长取模型支持的时长中不小于源视频的最短一档（允许 0.5 秒误差），源视频超过最长档时不提交，提示先裁短。比例取与源画幅最接近的、模型支持的比例。分辨率按源视频短边定档：≤540 为 480，≤840 为 720，其余为 1080，再取模型支持的最接近档。
- Agent：源视频超长时先用 `ifytv canvas tool trim` 裁短。`{"mode":"edit","prompt":"…","duration":…,"ratio":"…","resolution":"…","dialogue_mode":"external_track","video_asset_ids":["<源视频>"]}`。

### 局部重绘

- 提示词（`services/api/video-tools-service.ts:executeVideoRepaint`，硬编码英文，三段以空格连接）：

  ```
  Video Inpainting / Regional Edit from {起}s to {止}s: {用户描述} seamless blend with surroundings, natural lighting and temporal continuity, cinematic quality
  ```

  起止秒保留一位小数，用户描述必填。
- 网页：模式 `edit`（即 `omni`）。`images` 依次为关键帧截图（选区内当前时刻的 PNG）、涂抹蒙版（透明底上 `rgba(239,68,68,0.75)` 的笔刷，与图片蒙版的约定相反）。`videos` 为源视频：时长在 2–15 秒时整段发送，超过 15 秒时按选区截一段 2–14.5 秒的切片（`prepareReferenceVideoSlice`）。`duration` 只有 5 或 10 秒，未指定时选区 ≥8 秒取 10，否则取 5。比例按宽高比推断（`video-repaint-modal.tsx`）：≥2.05 为 21:9，≥1.45 为 16:9，≥1.15 为 4:3，≥0.85 为 1:1，≥0.65 为 3:4，其余为 9:16。生成后可把原片前段、新片段、原片后段拼成整段（`compositeInpaintedFullVideo`），新片段按自身实际时长整段使用。
- Agent：
  1. `ifytv canvas tool frame` 截关键帧。蒙版按上述约定自己画。源视频超过 15 秒时用 `ifytv canvas tool slice` 截参考切片。三者都上传挂接。
  2. `{"mode":"edit","prompt":"…","duration":5,"ratio":"…","dialogue_mode":"external_track","image_asset_ids":["<关键帧>","<蒙版>"],"video_asset_ids":["<源视频或切片>"]}`。
  3. 用户要整段时，用 `ifytv canvas tool trim` 切出前段和后段，再用 `ifytv canvas tool concat` 按 前段、新片段、后段 拼接，上传后挂到新视频卡。

### 智能续写

- 提示词（`video-tools-service.ts:executeVideoExtension`，硬编码英文，空格连接）：

  ```
  Continuous extension shot continuing precisely from the anchor frame: {用户描述，空时为 smooth continuous camera trajectory, forward narrative progression} seamless cinematic flow, perfect visual consistency with preceding action
  ```

- 网页：模式 `motion`（即 `image_to_video`）。`images` 只有源视频尾帧（末尾前约 0.05 秒）。`videos` 为源视频：2–15 秒时整段发送，超过 15 秒时截最后约 5 秒。`duration` 为 3、5 或 10 秒（限定在 3–10）。比例推断规则同 `inferVideoRatio`：≥2.05 为 21:9，≥1.45 为 16:9，≥1.15 为 4:3，0.85–1.15 为 1:1，≥0.65 为 3:4，≥0.45 为 9:16，其余为 9:21。结果可作为新卡，或与原片拼接（`video-extend-modal.tsx` 的 `concatenate`）。
- Agent：
  1. `ifytv canvas tool last-frame` 取尾帧。源视频超过 15 秒时用 `ifytv canvas tool slice` 截尾段。上传挂接。
  2. `{"mode":"motion","prompt":"…","duration":5,"ratio":"…","dialogue_mode":"external_track","image_asset_ids":["<尾帧>"],"video_asset_ids":["<源视频或尾段>"]}`。站点在 `image_to_video` 下若拒绝 `video_asset_ids`，去掉视频参考再报价。
  3. 需要拼接时，用 `ifytv canvas tool concat` 按 原片、续写 拼接后上传挂接。

### 动作迁移

- 提示词（`video-tools-service.ts:executeVideoMotionTransfer`，硬编码英文，空格连接，补充为空时整段省略）：

  ```
  Motion transfer: Adopt the precise character movements, dynamic pacing and camera trajectory from Video 1, while rendering the exact visual appearance, identity, clothing and style from Image 1. Additional details: {补充} cinematic masterpiece, smooth organic motion, perfect anatomical coherence
  ```

- 网页：模式 `omni`。`images` 只有人物图。`videos` 为动作参考视频：2–15 秒时整段发送，超过 15 秒时截取 0 至 min(时长, 14.5) 秒。`duration` 为 3、5 或 10 秒。比例按动作视频推断（`inferVideoRatio`）。`source` 为 `editor-motion-transfer`。
- Agent：动作视频超过 15 秒时用 `ifytv canvas tool slice` 截 ≤14.5 秒，上传挂接。`{"mode":"omni","prompt":"…","duration":5,"ratio":"…","dialogue_mode":"external_track","image_asset_ids":["<人物图>"],"video_asset_ids":["<动作片段>"]}`。

### 画质增强（超分模型）

- 网页（`project.tsx:upscaleVideoNode`，`lib/canvas/canvas-video-upscale.ts`）：在用途为 `upscale` 的视频模型上提交。模式 `omni`，`prompt` 为 `canvas.videoUpscale.prompt`，即 `画质升级`（网关要求提示词非空，模型不看）。`videos` 只有源视频，不带图片。`duration` 为源视频秒数减 0.05 后向上取整，上限为模型的 `duration.max`（未声明时为 60 秒），超过上限 0.5 秒以上时不提交、提示先裁短。`resolution` 为目标档位，只能选比源视频短边高的档（`2K` 按 1440 计，`4K` 按 2160 计），并受原视频所用模型的档位限制。`ratio` 取模型支持的比例中与源画幅最接近的一档。结果放在右侧新卡，标题为 `画质升级 · {档位}`，`metadata.videoUpscale` 记录来源卡、原模型和档位。
- Agent：
  1. `ifytv capabilities search --kind model --purpose upscale --produces video` 找模型，用 `capabilities get` 读 `input_schema` 的档位和时长上限。
  2. 源视频超长时先 `ifytv canvas tool trim`。
  3. 契约中的最小输入：`{"video_asset_ids":["<源视频>"],"resolution":"<目标档>"}`，免填 `dialogue_mode`。若 `input_schema` 还要求 `mode`、`duration`、`ratio`、`prompt`，按网页的值填：`omni`、源时长向上取整、最接近比例、`画质升级`。

## 本地工具速查

| 场景 | 子命令 |
| --- | --- |
| 图片裁剪、旋转、翻转、拆宫格、缩放 | `crop`、`rotate`、`flip`、`split`、`resize` |
| 按蒙版抠图（不调模型） | `cutout --mask` |
| 扩图垫图、蒙版重绘合成 | `pad-for-outpaint`、`merge-masked-edit` |
| 视频截帧、尾帧、裁时长、裁画面 | `frame`、`last-frame`、`trim`、`crop` |
| 参考切片、拼接、镜头切分 | `slice`、`concat`、`scenes` |
| 分离音轨、人声与伴奏 | `extract-audio`、`stems` |

参数以各子命令的 `--help` 为准。产物一律 `canvas upload` 加 `asset.attach` 挂到对应类型的卡上。

## 技能卡分析

网页「分析」卡（`skill`）把连进来的卡交给平台分析模型，结果写回卡上的 `analysis`、`analysisHistory` 和 `activeAnalysisId`（`lib/canvas/canvas-skill-analysis.ts`）。Agent 用 `node.create` 建 `kind:"skill"` 的卡，用 `connection.create` 把文本、图片、视频、音频卡连到它，再执行：

```sh
ifytv canvas analyze --project "$PROJECT" --node "$SKILL_NODE" --revision "$REVISION" --request-id "$ANALYZE_REQUEST" --authorization-id "$AUTH" --json
```

- 需要设备的媒体生成授权和画布编辑权限。按账号计每分钟请求数和每小时分析次数，与网页共用额度。
- 站点读取连入卡的文本、提示词、图片（单张 4 MB 以内，最多 12 张）和音频转写。视频不抽关键帧，只发送卡上的提示词。
- 回执 `skill_analysis.analysis` 含 `summary`、`subject` 和 `dimensions[].suggestions[]`（`title`、`recommendation`、`promptPatch`）。用户选中的 `promptPatch` 由 Agent 追加到目标卡的提示词后再报价生成。
- 同一请求 UUID 重发返回原结果，不再计次。
