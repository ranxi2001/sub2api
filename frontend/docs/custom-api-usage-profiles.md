# 自定义接口的模型用量规则

管理员可在自定义接口编辑器的「按模型设置用量规则」中添加规则，填写逗号分隔的模型名，选择按次、数量或 Token，并填写对应来源与换算。也可展开高级编辑区直接填写 JSON 数组。每项的 `models` 是计费模型名列表，`usage` 的字段与上方默认用量规则相同。例如：

```json
[
  {"models":["video-a"],"usage":{"kind":"units","unit":"second","response_path":"duration_ms","divide":1000,"request_path":"seconds"}},
  {"models":["text-a"],"usage":{"kind":"tokens","input_path":"usage.input","cached_path":"usage.cached","output_path":"usage.output"}},
  {"models":["image-a"],"usage":{"kind":"request"}}
]
```

模型名精确匹配、区分大小写；一个模型只能出现一次。匹配对象是提交时经过 API Key 模型映射后的计费模型，账号上游模型映射不会改变选中的规则。未匹配时使用默认规则。`divide` 只转换响应中的数量，`request_divide` 只转换请求中的数量；默认值已经是最终计价单位。异步任务保存提交时的用量规则，后来修改配置不会更改其用量读取。升级前尚未完成的旧任务没有快照，仍按当前默认规则读取。

编辑器试算直接使用样例请求中的模型名；如果实际请求使用 API Key 映射，请在试算样例中填写映射后的计费模型。价格仍在全局模型配置中设置。保存时服务端验证模型名、重复项和用量字段；无效规则不会保存。
