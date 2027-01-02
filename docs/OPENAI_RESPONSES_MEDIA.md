# GPT-6.3 Astra 音视频理解

使用原生 `POST /v1/responses`，模型为 `gpt-6.3-astra`。模型目录的 `input_modalities` 声明音频，不用添加 `video` 模态。混用仅 Chat 的账号时，目录保守地不宣布音频能力，部分客户端会在发送前将音频换成文字占位符。需要音频的客户端应使用纯 Responses 分组，并确认上游实际支持该能力。开启强制上下文计数的 Key 仍会拒绝无法用本地文本计数器核实的多媒体。

- [音频](https://developers.openai.com/api/docs/guides/audio-understanding)：消息内容使用 `{"type":"input_audio","audio_url":"data:audio/mpeg;base64,..."}`，或用 `file_id` 代替 `audio_url`。`...` 需替换为完整数据。Chat 用户消息的 `input_audio.data` + `format`（wav、mp3）可转换为 Responses。不会把含音视频的 Responses 请求降级成只有文字的 Chat 请求。
- [客户端视频](https://developers.openai.com/api/docs/guides/tools-video-understanding)：声明 `tools:[{"type":"video_read","execution":"client"}]`，用户内容带 `{"type":"input_video_reference","execution":"client","video_id":"demo"}`。客户端负责解码视频。按返回顺序回应 `video_metadata_call` 和 `video_read_call`，用相同 `call_id` 返回对应的 `_output`，包含所需元数据、帧、音轨或无法读取的原因。无状态时从第一轮开始设置 `store:false`、`include:["reasoning.encrypted_content"]`，按序回放完整输出。
- 托管视频：普通 OpenAI 分组中用支持 Files 和原生 Responses 的同一 API Key 账号。先 `POST /v1/files`（multipart `purpose=user_data`、一个非空 `file`），再将工具和引用的 `execution` 改为 `server`，用返回的 `file_id` 替换 `video_id`。文件列表、详情、内容、删除走同一 Files 路由；仅引用当前用户在网关上传的文件。多文件要属于同一账号及上游。请用对应分组，使用后删除。上游上传结果未知时保留配额，切勿自动重发。OAuth 订阅、Chat 回退及动态多协议账号不用作 Files 存储，优先使用客户端视频、内联音频。
- WS 分块：在同一连接和 `stream_id` 内发 `content_part_buffer.create`（`buffer_id`、`content.type=input_audio`、`content.format`），再依次 `.append` 独立 Base64 块，逐次等待 `.created` / `.appended`。`response.create` 的 user 内容用 `{"type":"content_part_buffer_reference","buffer_id":"demo"}` 消费一次，未用缓冲可 `.delete`。网关在准入前组装成内联音频，不向池化连接转发缓冲控制帧。重连后缓冲失效。

文件默认沿用网关 Files 限制（单文件 100 MiB、按用户限量，OpenAI 与 DeepSeek 的 Redis 索引和预留分开）。WS 单控制事件 512 KiB、每块解码后 256 KiB、单录音 data URL 50 MiB、连接缓冲预算 64 MiB、最多 16 个活动缓冲、空闲 5 分钟过期。实际请求还受反代、网关消息体和上游限制，编码录音时长与格式由上游校验。升级前后的节点混跑及回滚时，旧版不能访问新文件索引或完成新协议回放。

### 上游媒体能力与故障切换

上游明确以 HTTP 400 拒绝 video_read 或原生音频时，网关记录该账号、模型和能力。每个 gateway 独立记忆 15 分钟，最多保留 4096 个条目。首次、可独立执行的请求可以尝试组内其他账号。能力记录到期后原线路可重新参与选择，文本流量继续沿原路由调度。上游明确拒绝音轨时，单独记录音轨能力；模型回答中的自述、只有画面正确、429 或连接异常都不能确认某条线路的音频能力。已绑定文件、已有工具回执或依赖上游状态的续轮保留原账号约束。

OpenAI Files 上传遇到 404、405、501 或供应商明确要求为标准 Files 上传填写模型名时会尝试其他可用的原生账号。文件详情、下载、删除和媒体引用沿用上传时的账号及来源。上传超时或结果未知时保留预留并向客户端返回错误。已知不兼容的账号之外没有可用候选时，请检查该分组供应商的具体接口能力。

### 按账号关闭音频输入

已知某个 OpenAI 账号或中转不支持录音时，可在新建、编辑或批量编辑账号中关闭「允许音频输入」（`extra.audio_input_disabled=true`，默认不写入，即允许）。它和上面的自动学习互补：自动学习要先被上游拒绝一次，15 分钟后失效，且不处理带历史回答的续轮；开关立即生效，重启后仍在，对续轮同样有效。

- 只识别 `input` / `messages` 内的 `input_audio` 内容块，包括 `file_id` 引用和 WS 分块拼成的录音。文字、图片、文件、客户端视频及其音轨不受影响。影子账号单独设置，不跟随母账号。
- 会话原本绑定在已关闭的账号时，本次请求改用组内其他账号，绑定随之迁移：录音通常留在后续历史里，迁移后的会话才能继续命中同一账号的缓存。
- 支持该模型的账号全部关闭，或其余账号都在 15 分钟内被上游明确拒绝过音频时，返回 HTTP 400 `invalid_request_error`，WebSocket 以 1008 关闭。只要还有账号可以接收音频，即使正在限流，仍按原有 503 / 429 处理。
- HTTP `previous_response_id` 属于已关闭的账号时返回 400，需要去掉它并重发完整上下文。WebSocket 沿用 `previous_response_not_found`。
- Codex 模型目录仅在支持该模型的账号全部关闭后去掉 `audio`，不因单个账号关闭而变化。

### 验收

验收可使用带随机口令的短录音和两段不同颜色的合成 MP4。分别检查内联音频是否答对口令、客户端视频是否按顺序返回 metadata/read 调用并答对颜色、read 回执包含音轨后是否答对口令，以及上传后服务端能否凭 file_id 读出同样的内容并完成删除。
