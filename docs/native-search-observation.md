# Native search observations (not a billing ledger)

Filter the gateway's structured logs by `component=gateway.native_search_observation`.
A row describes evidence from one forwarding attempt/WS turn, not a settled
client request. Logs may be sampled or expire. Missing evidence is not proof of
zero upstream cost. Do not sum different units, failed attempts or retries as
wallet charges.

| Platform | Unit / evidence | Meaning |
| --- | --- | --- |
| OpenAI Responses | `call / completed_call_ids` | Distinct completed `web_search_call` IDs observed, with a completed response. An incomplete stream, missing identity or saturation yields `lower_bound`. Declarations, custom function calls and failed items don't count. |
| Qwen | `intent / intent_only` | Cumulative `usage.plugins.search.count` or `usage.x_tools.{search,web_search}.count`; can be positive after rate limiting without a successful search. |
| Qwen | `request / request_count_only` | `tool_usage.web_search.num_requests` or `usage.server_tool_use.web_search_requests`; repeated counters within an attempt aren't added. Not a supplier receipt. |
| Gemini 2.5 | `grounded_prompt / observed` | At least one nonempty Google Search query or web grounding source, once per attempt, not per citation. |
| Gemini 3+ | `unique_query / lower_bound` | Number of distinct visible, nonempty queries, possibly zero for a grounded response. Google can omit uncited queries. |
| Other Gemini model version | `grounding_signal / unknown_model_family` | A search occurred but the billing unit is unknown. |

Observation uses raw response hooks on native or bridged HTTP and the observed
OpenAI WebSocket turn paths. It is not a traffic coverage guarantee: opaque
relays or non-native protocols without these fields, browser/CLI-local tools,
and supplier-side searches absent from responses cannot be measured this way.
Account platform identifies the configured route, not independent verification
of the supplier. Existing independent search, emulated search, Grok billing and
DeepSeek tools are outside this change. No database, price, quota, wallet,
subscription or client API changes.

At most 128 SHA-256 keys per attempt are held in memory for deduplication.
Neither keys nor raw IDs, search terms, source URLs, request or response bodies
are added to the diagnostic log. `capped=true` means additional identities were
not retained. Absence of a row for a mere declaration is intentional.
