# PPTS 0.6.14

修复声音克隆上传样本格式：浏览器录音转成标准 WAV 后再提交，解决上游返回 400「Only wav/mp3/pcm/opus are supported.」。

## 问题与原因

- 创建克隆音色时提示：`上游克隆上传失败：tts: siliconflow http 400: {"code":20082,"message":"Only wav/mp3/pcm/opus are supported."}`。
- 原因：浏览器 `MediaRecorder` 默认录出 `audio/webm;codecs=opus`（Safari 为 m4a），前端此前把原始录音直接作为样本上传；SiliconFlow 自定义音色接口只接受 wav / mp3 / pcm / opus 容器，不识别 webm 容器。
- 语音识别接口本身支持 webm，因此参考文本自动识别正常，只有创建克隆时失败。

## 修复内容

- 新增 `web/src/voiceSampleAudio.ts`：创建音色前，对非 wav/mp3 的样本使用 Web Audio 解码，混合为单声道并重采样到 16 kHz，编码为标准 PCM16 WAV（`sample.wav`，`audio/wav`）。
- wav / mp3 样本保持原样上传；webm / ogg / m4a 录音与上传文件统一转换为 WAV。
- 转换失败时提示「样本音频格式转换失败，请重新录制或上传 wav / mp3 文件」，不再提交原始 webm 触发上游 400。
- 新增前端门禁 `voice-clone-audio-check.mjs`（WAV 编码头与采样值、混音/重采样、向导接线断言），已接入 `npm run build`。

## 升级与部署

- 无数据库迁移、无接口变更；仅更新前端静态资源并重启服务，刷新页面即可。

## 回滚

使用 v0.6.13 二进制与对应前端资源替换即可。
