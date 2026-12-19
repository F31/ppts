# PPTS 0.6.20

修复录音后提示「自动识别失败，请手动填写录音对应的文字」的问题根因定位与提示体验。

## 问题原因

- 线上平台默认 `env` ASR 网关的 API Key 仍是早期由环境变量 `PPTS_TTS_API_KEY` 播种时写入的旧密钥（该密钥已失效）；后来在「设置 → 模型服务」更新 TTS 网关密钥时，独立 ASR 网关不会跟着变化，因此转写请求被上游拒绝：`401 Token is invalid.`。
- 前端此前把 `asr_failed` 一律呈现为「自动识别失败，请手动填写录音对应的文字」，用户无法知道是网关密钥问题还是识别失败。

## 修复内容

- 线上已同步平台 `env` ASR 网关密钥为当前可用的 SiliconFlow Key，并同步更新 `/etc/ppts/config.env` 中的 `PPTS_TTS_API_KEY`。
- 后端转写接口新增错误分类：
  - `asr_auth_failed`（502）：ASR 网关上游返回 401/403；
  - `asr_not_configured`（503）：没有可用独立 ASR 网关；
  - `asr_failed`（502）：其它上游或识别错误。
- 克隆向导按错误码展示提示，并在鉴权失败/未配置时显示「去模型服务」按钮直达 `/settings/models`；新增中英文文案（1829 / 1829 对等）。
- ASR 适配器引入 `UpstreamStatusError` 与 `IsAuthError` 做类型化判定，并补充 Go 与前端门禁测试。

## 验证

- Go：`go build ./...`、核心包测试全部通过（含新增 `TestUpstreamStatusErrorAndAuthClassification`、`TestVoiceCloneTranscribeClassifiesASRErrors`）。
- 前端：`npm run build`、`cloneaudio:test`（6/6）、`i18n:check` 通过。
- 线上：直接使用网关存储密钥调用 `https://api.siliconflow.cn/v1/audio/transcriptions`（`FunAudioLLM/SenseVoiceSmall`）返回 200 并得到转写文本；同步后数据库 ASR 网关密钥解密校验与 TTS 网关一致。

## 升级

- 替换 `ppts-api` / `ppts-worker` 二进制并重启服务即可，无需数据库迁移。
