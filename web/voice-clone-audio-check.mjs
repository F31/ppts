#!/usr/bin/env node
/**
 * voice-clone-audio-check —— 克隆样本上传格式归一门禁。
 *
 * 浏览器 MediaRecorder 产出 webm/ogg（Safari 为 m4a），而部分语音网关（如硅基流动兼容接口）
 * 只接受 wav/mp3/pcm/opus，直接上传会返回 400 "Only wav/mp3/pcm/opus are supported."。
 * 这里守住 WAV 编码器、混音/重采样和向导真正调用转换的接线。
 */
import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

const m = await import('./src/voiceSampleAudio.ts');

test('encodeWavPcm16 生成合法的 16-bit 单声道 PCM WAV 头与采样值', () => {
  const samples = new Float32Array([-1, 0, 1, 0.5]);
  const bytes = m.encodeWavPcm16(samples, 16000);
  assert.equal(bytes.length, 44 + samples.length * 2);
  const view = new DataView(bytes.buffer);
  const ascii = (start, len) => String.fromCharCode(...bytes.subarray(start, start + len));
  assert.equal(ascii(0, 4), 'RIFF');
  assert.equal(view.getUint32(4, true), 36 + samples.length * 2);
  assert.equal(ascii(8, 4), 'WAVE');
  assert.equal(ascii(12, 4), 'fmt ');
  assert.equal(view.getUint32(16, true), 16);
  assert.equal(view.getUint16(20, true), 1);
  assert.equal(view.getUint16(22, true), 1);
  assert.equal(view.getUint32(24, true), 16000);
  assert.equal(view.getUint32(28, true), 32000);
  assert.equal(view.getUint16(32, true), 2);
  assert.equal(view.getUint16(34, true), 16);
  assert.equal(ascii(36, 4), 'data');
  assert.equal(view.getUint32(40, true), samples.length * 2);
  assert.equal(view.getInt16(44, true), -32768);
  assert.equal(view.getInt16(46, true), 0);
  assert.equal(view.getInt16(48, true), 32767);
  assert.equal(view.getInt16(50, true), 16384);
});

test('mixToMonoResampled 合并立体声并重采样到 16k，保持时长', () => {
  const left = new Float32Array([1, 0.5, -1, 0]);
  const right = new Float32Array([0, 0.5, 1, 0]);
  const mono = m.mixToMonoResampled([left, right], 48000);
  // 4 帧 @48k -> 约 1.33 帧 @16k，时长约 1.333/16000 == 4/48000
  assert.equal(mono.length, Math.round((4 * 16000) / 48000));
  assert.ok(mono.length >= 1);
  assert.ok(Math.abs(mono[0] - 0.5) < 1e-6, '左右声道应平均为 0.5');
  // 同采样率只混声道，不重采样。
  const same = m.mixToMonoResampled([left, right], 16000);
  assert.equal(same.length, 4);
  assert.deepEqual(Array.from(same), [0.5, 0.5, 0, 0]);
});

test('mixToMonoResampled 拒绝空通道与非法采样率', () => {
  assert.throws(() => m.mixToMonoResampled([], 16000));
  assert.throws(() => m.mixToMonoResampled([new Float32Array(0)], 16000));
  assert.throws(() => m.mixToMonoResampled([new Float32Array(4)], 0));
});

test('试听按钮播放时显示播放状态图标，播放结束后恢复初始状态', () => {
  const src = readFileSync(new URL('./src/pages/SettingsVoiceClones.tsx', import.meta.url), 'utf8');
  assert.match(src, /const \[playingId, setPlayingId\] = useState\(''\)/, '需要独立的播放中状态');
  assert.match(src, /const \[previewLoadingId, setPreviewLoadingId\] = useState\(''\)/, '生成试听与正在播放必须分开');
  assert.match(src, /audio\.onended = finish/, '播放结束必须监听 ended 恢复按钮');
  assert.match(src, /audio\.onerror = finish/, '播放出错也必须恢复按钮');
  assert.match(src, /if \(previewAudioRef\.current === audio\) \{[\s\S]*?setPlayingId\(''\)/, '结束回调必须清除播放状态');
  assert.match(src, /playing \? ' playing' : ''/, '播放中按钮必须切到 playing 样式');
  assert.match(src, /voiceclone-preview-spinner/, '生成试听中必须显示等待状态');
  assert.match(src, /playing \? t\('voiceclone\.playing'\)/, '播放中必须显示对应文案');
  assert.match(src, /voiceclone\.stopPreview/, '播放中再次点击必须能停止试听');
  const css = readFileSync(new URL('./src/styles.css', import.meta.url), 'utf8');
  assert.match(css, /\.voiceclone-preview\.playing/, '播放中按钮必须有高亮样式');
  assert.match(css, /\.voiceclone-preview-spinner/, '生成中必须有无障碍加载指示样式');
});

test('克隆提交前转换样本格式并处理转换失败', () => {
  const src = readFileSync(new URL('./src/pages/SettingsVoiceClones.tsx', import.meta.url), 'utf8');
  assert.match(src, /prepareCloneSample/, '创建音色前必须调用样本格式归一');
  assert.match(src, /sample:\s*uploadSample/, '必须上传转换后的样本而不是原始录音');
  assert.match(src, /voiceclone\.sampleConvertFailed/, '转换失败时必须给出明确提示');
  const helper = readFileSync(new URL('./src/voiceSampleAudio.ts', import.meta.url), 'utf8');
  assert.match(helper, /ext === 'wav' \|\| ext === 'mp3'/, '上游已支持的 wav/mp3 应原样上传');
  assert.match(helper, /new File\(\[wavBuffer\], 'sample\.wav', \{ type: 'audio\/wav' \}\)/, '转换结果必须是 .wav');
});

test('自动识别失败按错误码区分鉴权失败与未配置，并给出模型服务入口', () => {
  const src = readFileSync(new URL('./src/pages/SettingsVoiceClones.tsx', import.meta.url), 'utf8');
  assert.match(src, /code === 'asr_auth_failed' \|\| code === 'asr_not_configured'/, '鉴权失败/未配置必须单独分支');
  assert.match(src, /voiceclone\.asrAuthFailed/, '鉴权失败必须提示去更新 ASR 网关 API Key');
  assert.match(src, /voiceclone\.asrNotConfigured/, '未配置必须提示添加 ASR 网关');
  assert.match(src, /asrNeedsConfig && \([\s\S]*?navigate\('\/settings\/models'\)/, '配置类失败必须提供直达模型服务入口');
  for (const lang of ['zh', 'en']) {
    const dict = JSON.parse(readFileSync(new URL(`./src/i18n/${lang}.json`, import.meta.url), 'utf8'));
    for (const key of ['voiceclone.asrAuthFailed', 'voiceclone.asrNotConfigured']) {
      assert.ok(dict[key] && dict[key].length > 0, `${lang}.json 缺少 ${key}`);
    }
  }
});
