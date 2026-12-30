# Model-specific usage rules for custom interfaces

In the custom interface editor, add rules under “Usage rules by model”: enter comma-separated model names, choose request, quantity or tokens, and configure the corresponding fields and conversion. The advanced editor also accepts a JSON array. Each entry contains `models` and a `usage` object with the same fields as the default usage rule. For example:

```json
[
  {"models":["video-a"],"usage":{"kind":"units","unit":"second","response_path":"duration_ms","divide":1000,"request_path":"seconds"}},
  {"models":["text-a"],"usage":{"kind":"tokens","input_path":"usage.input","cached_path":"usage.cached","output_path":"usage.output"}},
  {"models":["image-a"],"usage":{"kind":"request"}}
]
```

Matching is exact and case-sensitive; a model may occur only once. The name is the billing model after API key model mapping and before account upstream mapping. Unmatched models use the default rule. `divide` scales response quantities and `request_divide` scales request quantities; defaults use the final billing unit. Async tasks retain the selected usage rule at submission. Older unfinished tasks without a snapshot continue to use the current default rule.

The editor trial uses the model in its sample request directly. When an API key maps the model, enter the mapped billing model in the sample. Prices remain configured in Global model settings. The server rejects invalid names, duplicates and invalid usage fields when saving.
