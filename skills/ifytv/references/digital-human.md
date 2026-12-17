# 数字人与灵感库

数字人口播和灵感一键替换与网页共用同一账号、同一套建单、预扣和结算。设备路由在 `/api/v1/cli/digital-human/*`、`/api/v1/cli/inspiration/*` 和 `/api/v1/cli/inspiration-swap/*`，计费 Key 由站点取设备绑定的视频 Key，命令行不传 Key。除灵感库浏览外，都需要授权页的媒体生成勾选项，缺少时返回 `media_authorization_required`，请用户同意后 `ifytv auth logout` 再重新授权。

站点返回 `quote.executable: false` 时，价格仅供参考，当前渠道无法锁定费用上限。此时 CLI 显示 `estimate_only`，暂停新任务。已经受理的任务仍可按原请求号重放回执，沿用原规格和原报价，报价过期也可续查。

## 数字人口播

| 步骤 | 命令 | 说明 |
| --- | --- | --- |
| 选形象 | `dh avatars [--mine]` | 平台形象或自己的形象。`image_url` 用设备凭据读取。 |
| 新建形象 | `dh avatar-create --name 名称 --image 人物图 [--voice 音色ID]` | PNG、JPEG、WebP，长边至少 512 像素，最多 5 个。网页同样不做活体或实名核验。 |
| 上传音频 | `dh audio --file 音频` | MP3、WAV、M4A、OGG、FLAC，返回 `audio_id`，用音频驱动时代替文案。 |
| 报价 | `dh estimate --spec 规格` | 只读规格里的计价字段，返回分段、预计秒数、`price`、`hold_price` 和 `quote`。 |
| 建单 | `dh create --spec 规格 --quote-id … --currency … --budget-units … --request-id UUID` | 用户同意报价后提交。 |
| 续查 / 取消 | `dh status [--task UUID]` / `dh cancel --task UUID` | 不带 `--task` 列最近 50 个任务。只有尚未开始的任务能取消。 |
| 取回 | `dh download --task UUID --out 文件` / `dh attach --task UUID --project … --revision N [--node 卡ID] --request-id UUID` | `attach` 下载成片后暂存并挂到新视频卡或指定卡。 |

规格示例（`script` 与 `audio_id` 二选一）：

```json
{"avatar_id":"a1","script":"大家好，今天介绍……","mode":"standard","ratio":"9:16","duration_seconds":30,"name":"新品口播","action_prompt":"微笑，右手展示商品","voice_id":"可选"}
```

- `mode` 为 `standard` 或 `pro`，`ratio` 为 `9:16`、`16:9`、`1:1`，`duration_seconds` 为 4–60 秒的成片上限，文案最多 1000 字。
- 预扣按所选时长上限，结束后按实际生成秒数结算并退回差额。可执行报价的 `max_units` 是批准预算的依据，单位 `USD_1E8`（1e-8 美元）。
- 成片多段时网页会在浏览器里合成，设备不参与，站点约 10 分钟后在服务器兜底合成，所以设备发起的任务可能在 99% 停留更久。完成后自动存入个人素材库。

## 灵感库

| 步骤 | 命令 | 说明 |
| --- | --- | --- |
| 浏览 | `inspiration tags` / `inspiration videos [--query --ad --duration --sort --tag --offset]` | 每页 24 条。`--ad` 取 `goods`、`game`、`local`、`brand`、`none`，`--duration` 取 `short`、`medium`、`long`。 |
| 详情 | `inspiration videos --id N` | 含镜头拆解、台词和替换项，媒体地址用设备凭据读取。 |
| 一键替换报价 | `inspiration swap-estimate --spec 规格` | 规格 `{"video_id":7,"replace":"product","model":"可选"}`，`replace` 为 `product`、`character` 或 `both`。 |
| 一键替换建单 | `inspiration swap --spec 规格 --quote-id … --currency … --budget-units … --request-id UUID` | 规格另加 `product_image` / `character_image`（相对规格文件的本地路径，≤10 MB，长边 ≥300 像素），可选 `product_name`、`character_desc`、`voice`（`original` 或 `clone`）、`subtitles`、`lines`。 |
| 续查 / 取回 | `inspiration swap-status [--task UUID]` / `inspiration download …` / `inspiration attach …` | 一键替换没有取消。 |
| 复刻到画布 | `inspiration remix --id N --project … --revision N --request-id UUID` | 不收费，需要该项目的编辑和挂载素材权限。 |

`remix` 按网页复刻模板的规则把原视频按镜头切成 4–15 秒的段，在画布建「怎么用」说明卡、「替换设定」卡、一张可选参考图卡，每段建原画面图卡、脚本卡和视频卡并连线，视频卡预设画幅和秒数。操作分批提交，每批不超过 64 条，请求键由 `--request-id` 派生。中途失败用同一 `--request-id` 和回执前的 `--revision` 重跑，已提交的建卡与连线批次按回执重放，原画面会重新上传并挂接。与网页模板的差别：

- 不写网页专用的复刻元数据，画布上没有「AI 改写脚本」「恢复原脚本」和续拍提示。改写脚本由 Agent 自己完成后用 `canvas edit` 写回脚本卡。
- 带货类视频不区分商品图和模特图卡，统一为一张参考图卡。
- 分段是网页算法的简化版，个别边界可能与网页导入结果不同。

生成各段视频按 [直接操作卡片](../SKILL.md#直接操作卡片) 的单卡报价与生成进行，每段都要先给用户看报价。
