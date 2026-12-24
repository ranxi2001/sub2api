# Responses 历史工具图片预算

长会话会在后续请求中反复带上截图。即使传输层启用了压缩，接收方也可能按解压后的 JSON 大小拒绝请求。网关可在转发前对**指定客户端 API Key** 记录预警，或把部分旧的工具截图换成较小的预览。默认关闭。

## 先观察，再小范围开启

在现有 `gateway` 下加入以下配置，按部署方式重启网关。示例中的 `101` 是虚构的**客户端 API Key 数字 ID**，不要填密钥本身、用户 ID 或上游账号 ID。

```yaml
gateway:
  responses_history_images:
    mode: "warn"
    enable_deepseek: false
    omit_old_images: false
    warn_mib: 60
    compact_mib: 80
    max_mib: 96
    api_key_ids: ["101"]
```

- `off` 完全关闭，无须配置 ID。`warn` 和 `compact` 必须列出至少一个 ID。未列出的 Key 不受影响。YAML 请使用带引号且无前导零的十进制正整数字符串。环境变量示例为 `GATEWAY_RESPONSES_HISTORY_IMAGES_API_KEY_IDS=101,202`。
- 以网关完成入站解码及前置处理后的 JSON 字节计量，1 MiB = 1,048,576 字节。阈值必须满足 `0 < warn_mib < compact_mib < max_mib <= 256`。
- `warn` 在请求达到 60 MiB 时写日志并设置响应头，不缩图，也不因图片预算拒绝请求。客户端不一定显示该响应头。
- 确认使用者接受旧图细节损失后再将模式改为 `compact`。达到 60 MiB 时预警，达到 80 MiB 时按图片字节数从大到小尝试缩图，降到 80 MiB 以下即停止。默认情况下，剩余大小 **超过** 96 MiB 时不转发，即使请求没有合适的图片或受保护不能改写。正好 96 MiB 可以继续。
- 回滚时改回 `"off"` 并重启。无需数据库迁移。客户端历史、原图及本地文件不会被更改。

## DeepSeek 与大量历史截图

两个开关默认均为 `false`，只对 `api_key_ids` 中列出的客户端 Key 生效。

- `enable_deepseek` 将策略扩展到 DeepSeek 分组。先用 `warn` 观察请求大小。改写要求分组内可调度的候选账号及实际选中账号均支持 DeepSeek 原生 Responses，协议为 `responses` 或 `adaptive`。OpenAI 分组内的模型映射仍按 OpenAI 分组规则处理。
- `omit_old_images` 允许在 `compact` 模式下省略图片，**对名单中的 OpenAI 和已启用的 DeepSeek 分组都有效**。请仅列出接受丢失旧截图细节的 Key。网关先缩图，仍超过 `max_mib` 时按输入顺序从最早的图片开始，将整张旧工具图片替换成说明省略原因的 `input_text`。达到上限以内即停止。若保护内容本身超限，仍会在本地返回 413。

例如，若已确认上游接收上限为 32 MiB，可以从 `warn_mib: 20`、`compact_mib: 24`、`max_mib: 28` 开始试用，为协议转换预留空间。按实际出站大小调整，示例值不代表供应商的固定限额。对应环境变量为 `GATEWAY_RESPONSES_HISTORY_IMAGES_ENABLE_DEEPSEEK` 和 `GATEWAY_RESPONSES_HISTORY_IMAGES_OMIT_OLD_IMAGES`。关闭相应开关后重启即可单独回滚。

## 范围与限制

处理 OpenAI 分组和显式启用的 DeepSeek 分组普通 HTTP Responses 请求，支持流式及非流式。WebSocket 入口、复合分组、独立生图与视频读取、原生或旧版会话压缩不走该逻辑。不会触发摘要、自动重放或放宽续接、归属及故障转移规则。

仅考虑 `input` 中可按 `call_id` 与已结束调用配对的 `function_call_output`、`custom_tool_call_output`。只处理其 `output` 数组里 `input_image` 的内联 PNG/JPEG 地址。保留最近一次含图的整批工具结果，包括并行调用。用户消息、文本、加密项、外部 URL、文件引用均不改写。遇到未完成调用、歧义配对或引用项时放弃改写。含转义的图片对象会跳过。缩图会跳过动画 PNG、带 EXIF 的图片以及无法安全解码的图片。省略按内联地址和图片对象结构判断，无需额外解码，因此也可能省略未缩图的旧图。含额外字段的图片对象不会被整项省略。

识别到签名或摘要头、已恢复的上下文、非空值的会话指针时不缩图。预检可调度账号时，只要存在透传、Gateway 或 Excel BPS 等不兼容候选，整组本次请求都放弃改写，即使最终可能选到其他账号。缩图后若实际选中的账号已不兼容，在发出该次请求前停止并返回临时错误。正常换号沿用同一份缩图结果。

预览最长边 768 像素，保持宽高比和原格式，JPEG 质量 80。仅采用更小的结果。**小字、像素级差异、颜色和透明边缘等细节可能丢失**，对需要反复查看原图的任务建议使用 `warn`。缩图需要额外 CPU、内存和候选账号查询，可能增加首字延迟、改变上游缓存命中和实际用量。单图 Base64 解码后至多 12 MiB、单边至多 8192 像素、至多 1600 万像素。单请求至多尝试缩小 32 张，累计解码至多 6400 万像素。每个进程最多同时执行两个缩图任务，临时缓冲估算与输出纳入已启用的请求体内存预算。

## 排查

查看响应头 `X-Responses-History-Images` 和日志事件 `openai.responses_history_images`。新增的日志字段只有 `outcome`、`before_bytes`、`after_bytes`、`images_reduced` 和 `images_omitted`。没有改写时，大小和计数指原包及零张。被省略的图片不重复计入缩图次数。

| 结果 | 含义 |
| --- | --- |
| `warn` | 已达到预警线，本次只观察 |
| `compacted` | 采用较小的历史预览 |
| `omitted` | 缩图后仍超限，已将部分旧工具图片替换为文字标记 |
| `protected` / `route_skipped` | 请求或候选通道不允许改写 |
| `unchanged` | 没有可用的缩图结果 |
| `busy` | 缩图任务已满，原包仍在上限内，直接放行 |
| `too_large` | 超过本地上限，未发上游。返回 HTTP 413、`error.code=responses_history_too_large`、`X-Should-Retry: false` |

遇到上述 413，请减少图片或用文字摘要开新会话，不要原样重复提交。任务已满且原包超限、内存预算不足时会返回临时 503，可稍后重试。这类早期错误可能没有图片预算响应头。

本功能不减少从客户端到网关的上传量，不能处理反向代理或网关在读取阶段就拒绝的请求。后续模型映射、协议转换及上游计量仍可能改变实际大小，需为上游限制预留余量。若目标是减少入站上传，请让工具一开始就只返回较小的预览并保存原图路径。
