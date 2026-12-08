-- Migration: 410_channel_monitor_stream_probe
--
-- 渠道监控新增「流式探测」开关。
--
-- 背景：部分上游（例如只实现了流式的 Responses 兼容服务）会直接拒绝非流式
-- 请求（HTTP 400 请求被拒绝），导致监控把健康的渠道误判为 error。开启后探活
-- 请求带 stream=true，回包按 SSE 解析文本。
--
-- 默认 false，保持存量监控行为不变。

ALTER TABLE channel_monitors
  ADD COLUMN IF NOT EXISTS stream BOOLEAN NOT NULL DEFAULT FALSE;

COMMENT ON COLUMN channel_monitors.stream IS
  'probe request uses streaming (SSE); needed by upstreams that reject non-stream requests';
