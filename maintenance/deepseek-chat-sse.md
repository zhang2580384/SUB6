# DeepSeek 输出格式标准化校验

DeepSeek API Key 的原生 `POST /v1/chat/completions` 流式转发保留一层首事件结构校验。部分 OpenAI 兼容上游会先发送 synthetic 空 `delta`，紧接真实 assistant 首块，却没有用空行分隔两个 SSE 事件。严格客户端会把两份 JSON 合并后解析，报 `Extra data`。HTTP 200、后续有文本或最终出现 `[DONE]` 都不足以证明首事件格式正确。

此兼容行为按平台、账号类型、模型和实际事件结构判断，不依赖供应商域名、账号名称或 ID。SUB6 的回归用例会在以后同步源码时验证这一行为。

## 处理边界

- 仅处理 `deepseek` 平台、`apikey` 账号和 `deepseek-` 前缀模型的原生 Chat Completions 流。
- 默认仅在流的第一行匹配已知的 synthetic 空块，且下一行紧接同模型、不同 ID 的 assistant 空内容首块，并已读到事件结束空行时，删除 synthetic 空块。每一行都必须是完整有效的 JSON，检查数据的 object、choices、delta 和 finish_reason 结构。
- 已正确分隔的空块、正常 assistant 首块、合法多行事件、工具数据、错误事件和其他无法确认的结构按原流扫描规则保留。不对所有相邻 `data:` 行强制插入空行，也不删除任意空块或解析失败的事件。
- 保留后续文本、用量和 `[DONE]`。读取错误、EOF 和客户端取消继续交给原有流处理逻辑；不新增重试，不改变计费或账号状态。

本实现修复已知的首事件边界异常，不是任意 SSE/JSON 损坏的通用修复器，也不改变 Responses、Anthropic 或非流式响应协议。供应商恢复标准输出后，该分支自然透传正常事件，无需关闭兼容逻辑。

## 显式账号和用户范围

未配置以下字段时，保留上述已有自动修复。管理员可在上游账号 `extra`
中设置 `deepseek_chat_stream_prelude_repair=true`，启用兼容更多占位格式的
Flash/Pro 修复。显式 `false` 关闭该账号的首包修复；无效配置也不回退到自动修复。

显式模式仅限 `deepseek` 或 `openai` 平台的 API Key 账号，并按映射后的上游
模型名识别 `deepseek-` 前缀及独立的 `flash`/`pro` 段。它允许开头的心跳注释、
空行，以及没有 model/object/id 元数据或携带 null usage/logprobs 的空占位块。
只有完整空占位 JSON、完整 assistant JSON、结束空行三者连续出现才删除占位行；
保留真实 assistant 块的 ID，不改写后续 ID。正常分隔、多行 JSON、工具调用、
非空用量、未知扩展、第三条 data 行和截断输入不会被当作这一坏首包丢弃。

共享账号可使用 `deepseek_chat_stream_prelude_repair_user_id` 限定到已认证的
API 密钥所属用户。该字段存在时优先于账号开关；null、无效值、不同用户或缺失
认证身份均不会回退到全账号修复。请求中的 user 字段或 X-User-ID 不能选择身份。
支持正整数和十进制整数字符串；超过 `2^53 - 1` 时必须使用字符串。

管理员通过现有 `POST /api/v1/admin/accounts/bulk-update` 按字段合并配置，
再用 `GET /api/v1/admin/accounts/{id}` 核对 `data.extra`。下面全部为虚构 ID：

```json
{
  "account_ids": [201, 202],
  "extra": {
    "deepseek_chat_stream_prelude_repair": false,
    "deepseek_chat_stream_prelude_repair_user_id": "1042"
  }
}
```

取消该用户的修复，可把用户字段置为 null、账号开关保持 false。null 会保留
显式关闭语义；要恢复默认自动模式或启用账号全量模式，需从账号配置中删除用户
范围字段，而非置 null。此 PR 不修改任何线上账号设置，也不新增管理页面按钮。

## 回归与升级

`backend/internal/service/deepseek_chat_sse_test.go` 的 `TestDeepSeekChatSSE*` 用例覆盖多个上游地址、平台及账号类型边界、Flash/Pro、LF/CRLF、正常和异常首事件、工具/错误事件保留、读取错误、取消，以及按完整 SSE 事件解析 JSON 和读取用量。测试属于 `unit` 套件，由主后端 CI 执行。

`openai_chat_stream_prelude_test.go` 还通过真实 Chat Completions 转发入口验证
显式启用、模型映射、单字节读取、同账号其他用户、完整 SSE 事件 JSON、流 ID、
推理/文本/工具内容、用量与 DONE。CI 另对这些路径运行 race 检测。

本次移植基于公开 main `6b96c6e03df0692de41c6ca139c43ddfc278e290`，保留其中
`a7debe2a80a39a9f2fdd51d173c9d6a90e8abacb` 已有自动修复，只补充显式范围和完整事件边界检查；不合并私有历史或
上游提交。没有新依赖、数据库迁移或升级控制器变更。原迁移指纹保持不变，
应用可回滚至保留旧自动修复的基线版本；旧版不会识别新增的显式范围配置。
生产发布和配置启用需要另行安排，本 PR 不代表客户线上已完成验收。

2026-11-29 本地验证：95 个首包专项叶子用例通过；扩大到 Chat Completions、
原生流和 HTTP/2 的回归共 527 个叶子用例通过，0 跳过。输入为虚构本地样本，
未调用客户或生产上游。Linux/race 和完整分发验证以此 PR 最终提交的 CI 为准。

升级候选必须保留 `streamRawChatCompletions` 的校验入口、实现和回归覆盖；仅保留文件但未接入转发链路不算保留修复。已运行此兼容逻辑的站点不得安装缺失该行为的旧正式产物。

移除兼容分支前，需要在获授权的检查中确认相关上游 Flash/Pro 直连流的首事件 JSON、事件分隔和正常终态均符合预期，并单独评审移除变更。上游声称修复、版本号变化或单次 HTTP 200 均不足以作为移除依据。
