# 使用 Codex OAuth 读取 MP4

适用于只会发送 Files 上传和 Responses 服务端视频引用的客户端。默认关闭。先在只有一个合格账号的试点分组验证模型权限、画面和原声。

## 选择通道

| 请求 | 行为 |
| --- | --- |
| 开启桥接的 OpenAI 专组，有合格 OAuth 账号且没有 API Key 和托管连接 | 上传 MP4 时自动使用网关暂存。可用 `X-Sub2API-Video-Backend: native` 保留原 Files 路径 |
| 混合组或复合组 | 默认保留已有 Files 路径。上传 MP4 时显式传 `X-Sub2API-Video-Backend: codex` 才选择桥接 |
| 普通 Files、客户端执行的 `video_read`、独立 WAV、DeepSeek 文件 | 沿用原有通道。不要给这些上传加 `codex` 选择头 |

同一密钥绑定多个分组时，上传请显式传 `X-Sub2API-Video-Backend: codex`。网关在已授权且具备视频桥接能力的分组中选择，读取时还会检查请求模型。没有可用分组时直接报错，不会把视频转交其他 Files 通道。未指定通道或指定 `native` 时保留原有路由。

网关用单独的 `file-cvx-` ID 标识临时文件，并验证用户和 API Key 归属。找不到文件时不会将引用转发到其他提供方。显式请求桥接但桥接未开启时返回 404。

## 启用和回滚

1. 选择能调用目标模型的直连 OpenAI OAuth 账号，确认有 `chatgpt_account_id`，关闭账号透传。PAT、Agent Identity、影子账号、插件接管、托管连接、SIWC、Excel BPS、Prism、动态请求代理不适用。避免混用具备不同音频权限的账号。
2. 在管理后台账号创建、编辑或批量编辑中启用「Codex 视频读取桥接」。也可以在渠道里设置。优先级依次是账号 `extra.codex_video_read_bridge`、渠道 OpenAI 平台设置、全局 `gateway.codex_video_read_bridge_enabled`。未覆盖即继承，上层的明确配置优先。
3. 初次使用在「视频原声」中保留「仅画面」。画面验证通过后再对单个测试账号试用原声。须分别验证独立 WAV 和视频中只有声音才能回答的问题。
4. 停用时先关闭账号上的原声与桥接，取消渠道覆盖，确认全局关闭。已上传的临时文件仍可由原调用方删除。没有新增数据库迁移。

## OpenAI API Key 上游的自动探测

在账号的「Codex 视频读取桥接」中选择「自动探测」并保存。API Key 账号默认禁用，不继承渠道或全局开关。手动启用和禁用的账号不会自动探测。批量编辑时每个账号独立记录结果。

- 新建、切换到自动模式或更换上游地址、密钥后，在后台探测。正常每 24 小时复查一次。遇到连接失败、超时、429 或 5xx 时保留上次结论，30 分钟后重试。首次结果未知时不启用桥接。
- 「立即探测」使用已保存的账号。尚未保存自动模式时只预览结果，不改变调度。修改连接信息后应先保存。
- 探测仅向 HTTPS 上游发送带有 `X-Sub2API-Video-Backend: codex` 的空 `POST /v1/files` 请求，不上传文件或调用模型。只有识别到视频暂存接口的特定参数校验响应才视为入口开放。实际调度仍需支持 Responses，具体模型能否读懂视频要单独验证。

## 视频原声

管理员可在直连 OpenAI OAuth 账号的创建、编辑和批量编辑页选择模式。批量编辑需勾选「视频原声」才会更新。账号的 `extra.codex_video_read_audio` 沿用原布尔值，新增字符串 `"auto"`。旧账号不自动切换。

| 模式 | 存储值 | 带音轨 | 确认无音轨 |
| --- | --- | --- | --- |
| 仅画面 | 未配置或 `false` | 只读画面 | 只读画面 |
| 自动识别 | `"auto"` | 读取画面和原声 | 仅请求画面，告知模型没有音轨 |
| 必须包含原声 | `true` | 读取画面和原声 | 缺少原声时返回 422 |

网关在暂存时检查 MP4 轨道信息。自动识别只在明确无音轨时切换到画面模式，返回的 `video_read_call.modalities` 为 `["frames"]`。轨道信息不明确时仍请求原声。音频缺失、损坏或全零静音不会触发重试或静默切换。需要核对原声时请选择「必须包含原声」。

各实例应先升级再启用自动识别。旧版本把 `"auto"` 视为未开启原声，回滚前请将使用自动识别的账号改回所需的布尔模式。

## 请求示例

用同一个网关 Key 上传、读取、删除。下面的示例要求 Bash、curl 和 jq。请预先将可信网关的地址（含 `/v1`）及专用 Key 放在环境变量 `BASE` 与 `KEY` 中。不要在终端开启命令跟踪。

```bash
set -euo pipefail
file_id=$(curl -fsS "$BASE/files" \
  -H "Authorization: Bearer $KEY" \
  -H "X-Sub2API-Video-Backend: codex" \
  -F purpose=user_data -F file=@clip.mp4 |
  jq -er '.id | select(test("^file-cvx-[0-9a-f]{32}$"))')
cleanup() {
  curl -fsS -X DELETE "$BASE/files/$file_id" -H "Authorization: Bearer $KEY" >/dev/null
}
trap cleanup EXIT
jq -n --arg id "$file_id" '{
  model: "gpt-6.3-astra", stream: false, store: false,
  tools: [{type: "video_read", execution: "server"}],
  input: [{role: "user", content: [
    {type: "input_video_reference", execution: "server", file_id: $id},
    {type: "input_text", text: "按时间顺序描述画面。"}
  ]}]
}' | curl -fsS "$BASE/responses" -H "Authorization: Bearer $KEY" \
  -H "Content-Type: application/json" --data-binary @-
```

仅支持非流式 HTTP、单个视频、一个服务端视频工具和用户文本。不要附加其他工具、前一响应 ID、后台执行或压缩请求。追问可在有效期内重新引用文件，会产生新的上传与推理开销。

## 数据流与边界

- 上传先暂存在当前网关进程，默认有效期 15 分钟。重启即丢失。多副本需按调用 Key 维持实例亲和。单文件 32 MiB，每个调用方 64 MiB，暂存总计 128 MiB。另有 128 MiB 工作内存预算和 8 个并发读取循环上限。
- 开始推理时，网关验证目标、工作区和凭据，再把原片上传至官方文件服务。即使只读画面，原片也可能包含声音。删除临时文件只清理网关副本。不要记录授权头、视频、音轨或完整文件 ID。
- 模型通过普通函数选择窗口和帧率。网关向官方 `video_understanding.video_view` 请求画面或画面加原声，再通过文字回执和用户消息中的 `input_image`、可选 `input_audio.audio_url` 提交给下一轮。网关合成对外的 `video_read_call`。仅凭这个字段不能证明上游托管模型原生执行了公开的 `video_read`。
- 最多 4 次读取加最终回答，每次最多 12 帧。音轨每次最多 30 秒，接受单个符合要求的 PCM16 WAV。显式分页、缺音轨、全零静音或音频格式不合规会中止视听请求。检查 `audio.start_seconds`、`audio.end_seconds` 和实际答案。现有画面审核不覆盖语音内容。
- 上传原片字节后不再换账号重放。各轮独立计价，有正式用量的已执行轮次在后续失败或断线时仍可能计费。出现模型无权访问的错误时，先用同一账号完成纯文本预检，上传成功不能替代推理验收。
