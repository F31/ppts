# PPTS 0.6.6

修复声音克隆向导点击「开始录制」时报「无法访问麦克风」。根因是服务端安全响应头 `Permissions-Policy` 将 `microphone` 全局禁用（`microphone=()`），浏览器在调用 `getUserMedia` 前就直接拒绝。

## 修复内容

- `Permissions-Policy` 由 `microphone=()` 改为 `microphone=(self)`：仅允许同源页面使用麦克风，其余敏感能力（地理定位、摄像头、支付）保持禁用。
- 录音失败提示按原因区分：
  - 未检测到麦克风设备 → `voiceclone.micNotFound`；
  - 麦克风被其他应用占用 / 无法启动 → `voiceclone.micBusy`；
  - 浏览器权限被拒 → 原 `voiceclone.micDenied`。
- 录制产物的扩展名跟随浏览器实际使用的容器（Chrome/Firefox 的 webm、Safari 的 m4a 等），不再固定为 `.webm`。
- 补充 `TestSecurityHeaders` 断言，防止 `microphone=(self)` 被回退。

## 部署

- 升级后浏览器需重新加载页面以获取新的响应头（必要时强制刷新）。
- 若此前已在浏览器里打开过该页面并尝试录音，可在地址栏站点权限中把麦克风重新设为「允许」。
- 本次无数据模型变更，无需额外迁移处理。

## 回滚

使用 v0.6.5 二进制替换即可。
