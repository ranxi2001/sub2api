export default {
  install: '安装客户端', officialDocs: '官方安装说明', launch: '配置后，在项目目录的新终端启动：',
  title: '接入中心', description: '选择客户端和现有 Key，查看对应配置，或导入本机 CC Switch。',
  chooseClient: '1 · 选择客户端', chooseKey: '2 · 选择 API Key', configure: '3 · 配置客户端',
  clients: { claude: 'Claude Code', codex: 'Codex', gemini: 'Gemini CLI', ccswitch: 'CC Switch' },
  clientHints: { claude: '终端编程助手', codex: '终端与编辑器', gemini: '终端编程助手', ccswitch: '本机配置管理' },
  createKey: '创建 Key', search: '搜索 Key 名称', searchButton: '搜索', loading: '正在加载 Key 与接入设置…',
  loadError: '暂时无法加载接入信息，请重试。', retry: '重试', empty: '没有找到 Key。可创建新 Key，或调整搜索条件。',
  keyLabel: 'API Key', selectKey: '请选择可用 Key', noGroup: '未绑定分组', unavailable: '当前客户端不可用',
  previous: '上一页', next: '下一页', page: '第 {page} / {pages} 页',
  compatibility: '停用、到期、额度耗尽、未绑定分组或协议不匹配的 Key 无法配置。客户端列表依据 Key 主分组能力；模型可用性仍以该 Key 实际授权为准。',
  manageKeys: '管理 Key、分组与额度', group: '主分组 / 协议',
  multiGroup: '此 Key 绑定多个分组。示例按主分组协议生成，实际调度与模型权限由服务器决定。',
  importClient: '导入的客户端类型', importConsent: '点击导入将把此 Key 和接入地址交给本机 CC Switch，请仅在可信设备上操作。',
  import: '导入 CC Switch', importHelp: '浏览器无法确认是否成功打开。若没有响应，请确认已安装 CC Switch、允许打开应用，或使用下方手动配置。',
  manual: '查看手动配置', selectHint: '先选择兼容的可用 Key。没有匹配项时，请到 Key 管理页检查分组或创建 Key。',
  secretHint: '配置内容包含密钥，请勿截图分享。接入中心不会发送模型测试请求。'
}
