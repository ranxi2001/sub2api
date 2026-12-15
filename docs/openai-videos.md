# OpenAI-compatible video upstreams

The OpenAI Videos account capability relays asynchronous video tasks to API Key
upstreams implementing this contract:

| Operation | Method and path |
| --- | --- |
| Create | POST /v1/videos |
| Get status | GET /v1/videos/{id} |
| Download | GET /v1/videos/{id}/content |

The gateway also accepts `POST /v1/videos/generations` for OpenAI groups, as
well as `/videos` and `/videos/generations` without the `/v1` prefix. Both
creation aliases use the same `videos` capability, model checks, task ownership
and billing flow. They do not select the upstream creation path.

For an upstream that creates through `/v1/videos/generations`, set the account's
`credentials.openai_video_create_path` to `/v1/videos/generations` through the
existing admin account API. This is an advanced API setting; there is no new
account editor control. When updating credentials, preserve the account's
other non-secret credential settings, including `openai_capabilities` and model
mappings. The existing API preserves omitted secret fields such as `api_key`.

Only `/v1/videos` and `/v1/videos/generations` are accepted. An absent, null or
empty value retains `/v1/videos`; invalid values reject creation before any
upstream request. Use a root or versioned Base URL (for example,
`https://relay.example` or `https://relay.example/v1`), not the creation URL.
Status and content always use `/v1/videos/{id}` and `/v1/videos/{id}/content`,
including for jobs created through `/generations`. A later change to the
creation setting does not change lookup paths for existing jobs. The gateway
never retries a POST against another path to discover the upstream dialect.

This setting applies to the OpenAI Videos adapter only. Grok, Seedance (Ark),
MiniMax and Qwen's native video adapters retain their existing contracts.
Compatible upstreams must still return a top-level string `id` and use
`status: "completed"` for successful completion; this path setting does not
translate other task response formats.

1. Create an OpenAI **API Key** account. Set its Base URL and upstream key, and
   select **OpenAI Videos** under **Endpoint capabilities**. The capability is
   off by default. Use the root Base URL if the same account also has
   **Seedance (Ark)** enabled.
2. Add the account to a group with media generation permission (**Allow
   image generation**). Set model mappings and configure the model's price in
   the channel linked to the group. Use per-request pricing for a fixed price
   or video pricing for a per-second price. A composite group can route a
   model to OpenAI using its existing model routing.
3. Call the gateway with a key for that group. Send the format the upstream
   supports (JSON or multipart form data). Supply a model and an explicit
   positive integer duration in seconds. A compatible upstream can use
   duration as the field name. Per-second settlement uses the requested
   duration and the existing resolution tiers.

Example JSON body:

    {"model":"video-model","prompt":"Slow waves at sunset","seconds":5,"size":"1280x720"}

The gateway returns its own `video_proxy_...` task ID. If the upstream repeats
the same ID in `task_id`, `request_id`, or the corresponding fields under
`data`, those fields carry the gateway ID on both creation and status replies.
A separate `request_id` used for tracing is not a task ID. Use the top-level
`id` and the original gateway key for status and content. An upstream-native
ID is not a lookup alias: for older responses use the top-level gateway ID
rather than retrying creation. The gateway contacts the account that created the
task.

In standard mode new OpenAI-compatible jobs reserve funds before the paid POST.
The quoted resolution, duration and price are fixed at submission. A per-request
card charges once; a per-second card multiplies by the requested duration. A
missing price or insufficient funds prevents submission. A background node polls
the original provider even if the client disconnects. Success captures the hold
once; an explicit creation rejection, failed task, or explicitly non-billable
cancellation returns it to its original source. Old tasks without holds keep
their original lookup-triggered billing. Simple mode and native video adapters
are not converted. Regional coordinated-funds mode refuses these new jobs until
it has an equivalent durable video reservation.

Use a stable `Idempotency-Key` (or `X-Client-Request-ID`) across submission
retries: a duplicate on the same user/key returns 409 instead of starting
another generation. On a lost acknowledgement, **do not submit a new job**.
The video task detail shows the reserved amount and settlement/refund status.
`review` means the gateway cannot prove whether the upstream accepted the POST;
there is no timeout-based refund or automatic resubmission. Operators can match
the stored public task ID against the `X-Request-ID` sent to the original
provider. Without provider evidence the reservation must remain under review.
During upgrades, drain old gateways before allowing prepaid submissions; keep
a compatible background worker until all outstanding holds are reconciled.

Seedance model names use 720p when no resolution is supplied. Models whose name
contains a 480p, 720p, 1080p or 4k tier use that tier as their default. Explicit
resolution, resolution_name and pixel size take precedence and must agree with
each other; conflicting or unknown tiers are rejected before submission. Configure a
4k tier in the group's or channel's video price card before offering 4K. The
compatible task snapshot, deferred bill and usage record retain that tier.
Legacy xAI resolution defaults and supported configuration tiers are unchanged.
