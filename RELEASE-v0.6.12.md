# PPTS 0.6.12

模型服务 TTS 网关支持声音克隆配置与硅基流动远端自定义音色，克隆音色可直接用于配音试听与合成。

## 新增与变化

- **TTS 网关支持协议选择**：「设置 → 模型服务」中 TTS 新增 Provider 下拉：硅基流动（`siliconflow`，支持声音克隆）、本地 CosyVoice（`cosyvoice`，零样本参考音频）、OpenAI 兼容（`openai_compatible`，仅预置音色）。新建默认硅基流动、`https://api.siliconflow.cn`、模型 `FunAudioLLM/CosyVoice2-0.5B`；切换到本地 CosyVoice 时自动填入 `http://127.0.0.1:50000` 与 `Fun-CosyVoice3-0.5B`，并显示各协议的说明与能力标签。
- **能力判定统一**：网关新增统一 provider 归一逻辑，旧配置中地址指向 `*.siliconflow.cn` 的 `openai_compatible` 行按硅基流动协议生效，保存时自动归一为 `siliconflow`。列表卡片标注「支持声音克隆 / 仅预置音色」，探活结果附带克隆能力。
- **远端克隆音色**：使用硅基流动网关创建克隆音色时，通过 `POST {baseUrl}/v1/uploads/audio/voice` 上传样本与参考文本，返回的 `speech:...` uri 保存为 `voice_clones.remote_voice_id`；试听与配音合成时直接作为 `voice` 参数传入，无需每次拼接参考音频。本地 CosyVoice 保持零样本参考音频模式。
- **不支持时明确反馈**：当前 TTS 网关不支持声音克隆时，克隆页面与向导会显示提示及「去模型服务」入口；创建返回 `clone_unsupported`，上传失败返回 `clone_upload_failed`，不会静默回退到预置音色。

## API 与数据

- 新增数据库迁移：`migrations/0059_voice_clone_remote.sql`、`migrations/sqlite/0025_voice_clone_remote.sql`。为 `voice_clones` 增加 `remote_voice_id`，并将 `model_gateways` 中指向硅基流动地址的 TTS 行 provider 归一为 `siliconflow`。
- `GET /api/voice-clones` 响应新增 `capability: {supported, provider?, mode?}`，`mode` 为 `remote`（远端自定义音色）或 `zero_shot`（CosyVoice 参考音频）。
- `VoiceClone` 返回新增 `remoteVoiceId`（可选）。
- 语音试听接口接入克隆音色解析：远端音色直接指定 `voice`，CosyVoice 注入参考音频。

## 升级与部署

- 部署时自动执行迁移 0059 / 0025，无需手工操作；刷新浏览器页面即可看到模型服务与克隆页面更新。
- 使用克隆音色的前提：TTS 网关使用有效的硅基流动 API Key，且账户余额充足（余额不足时合成接口返回 402）。自动识别参考文本同样使用该 Key 的 SenseVoice 能力。

## 回滚

使用 v0.6.11 二进制替换即可；新增字段与 provider 归一值对旧版本兼容（旧版本忽略 `remote_voice_id`）。
