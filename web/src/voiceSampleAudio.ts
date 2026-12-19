// 声音克隆样本上传前的格式归一。
//
// 浏览器录音默认产出 webm/opus（Safari 为 m4a），而部分语音网关（如硅基流动兼容接口）
// 只接受 wav/mp3/pcm/opus 容器，直接上传 webm 会返回 400 "Only wav/mp3/pcm/opus are supported."。
// 这里用 Web Audio 解码样本，混成单声道并重采样到 16 kHz，再编码为标准 PCM16 WAV；
// 纯函数部分不依赖 DOM，方便在 Node 门禁里单测。

export const CLONE_SAMPLE_RATE = 16000;

export function encodeWavPcm16(samples: Float32Array, sampleRate: number): Uint8Array {
  if (!Number.isFinite(sampleRate) || sampleRate <= 0) {
    throw new Error('invalid wav sample rate');
  }
  const dataBytes = samples.length * 2;
  const out = new Uint8Array(44 + dataBytes);
  const view = new DataView(out.buffer);
  const writeAscii = (offset: number, text: string) => {
    for (let i = 0; i < text.length; i++) out[offset + i] = text.charCodeAt(i);
  };
  writeAscii(0, 'RIFF');
  view.setUint32(4, 36 + dataBytes, true);
  writeAscii(8, 'WAVE');
  writeAscii(12, 'fmt ');
  view.setUint32(16, 16, true);
  view.setUint16(20, 1, true); // PCM
  view.setUint16(22, 1, true); // mono
  view.setUint32(24, sampleRate, true);
  view.setUint32(28, sampleRate * 2, true);
  view.setUint16(32, 2, true);
  view.setUint16(34, 16, true);
  writeAscii(36, 'data');
  view.setUint32(40, dataBytes, true);
  for (let i = 0; i < samples.length; i++) {
    const s = Math.max(-1, Math.min(1, samples[i]));
    view.setInt16(44 + i * 2, s < 0 ? Math.round(s * 0x8000) : Math.round(s * 0x7fff), true);
  }
  return out;
}

// mixToMonoResampled 把多声道 PCM 混为单声道并线性重采样到目标采样率。
export function mixToMonoResampled(
  channels: Float32Array[],
  inputRate: number,
  targetRate = CLONE_SAMPLE_RATE
): Float32Array {
  if (channels.length === 0) throw new Error('empty audio channels');
  if (!Number.isFinite(inputRate) || inputRate <= 0 || !Number.isFinite(targetRate) || targetRate <= 0) {
    throw new Error('invalid audio sample rate');
  }
  const frames = Math.min(...channels.map((c) => c.length));
  if (frames === 0) throw new Error('empty audio samples');
  const mono = new Float32Array(frames);
  const scale = 1 / channels.length;
  for (const channel of channels) {
    for (let i = 0; i < frames; i++) mono[i] += channel[i] * scale;
  }
  if (inputRate === targetRate) return mono;
  const outFrames = Math.max(1, Math.round((frames * targetRate) / inputRate));
  const out = new Float32Array(outFrames);
  const ratio = inputRate / targetRate;
  for (let i = 0; i < outFrames; i++) {
    const pos = i * ratio;
    const i0 = Math.floor(pos);
    const frac = pos - i0;
    if (i0 >= frames - 1) {
      out[i] = mono[frames - 1];
    } else {
      out[i] = mono[i0] + (mono[i0 + 1] - mono[i0]) * frac;
    }
  }
  return out;
}

function decodeAudio(ctx: AudioContext, data: ArrayBuffer): Promise<AudioBuffer> {
  return new Promise((resolve, reject) => {
    try {
      const maybe = ctx.decodeAudioData(data, resolve, reject);
      if (maybe && typeof maybe.then === 'function') {
        maybe.then(resolve, reject);
      }
    } catch (err) {
      reject(err);
    }
  });
}

function extensionOf(file: File): string {
  return (file.name.split('.').pop() ?? '').toLowerCase();
}

/**
 * prepareCloneSample 返回可直接上传给克隆接口的样本：
 * wav/mp3 原样保留（上游原生支持），webm/ogg/m4a 等容器转成 16 kHz 单声道 PCM16 WAV。
 */
export async function prepareCloneSample(file: File): Promise<File> {
  const ext = extensionOf(file);
  if (ext === 'wav' || ext === 'mp3') return file;
  const AudioCtor =
    window.AudioContext ??
    (window as unknown as { webkitAudioContext?: typeof AudioContext }).webkitAudioContext;
  if (!AudioCtor) throw new Error('web audio unavailable');
  const ctx = new AudioCtor();
  try {
    const decoded = await decodeAudio(ctx, await file.arrayBuffer());
    const channels: Float32Array[] = [];
    for (let i = 0; i < decoded.numberOfChannels; i++) channels.push(decoded.getChannelData(i));
    const mono = mixToMonoResampled(channels, decoded.sampleRate);
    const wav = encodeWavPcm16(mono, CLONE_SAMPLE_RATE);
    const wavBuffer = new ArrayBuffer(wav.byteLength);
    new Uint8Array(wavBuffer).set(wav);
    return new File([wavBuffer], 'sample.wav', { type: 'audio/wav' });
  } finally {
    try {
      void ctx.close().catch(() => undefined);
    } catch {
      // 某些旧浏览器 close 可能抛错，忽略即可。
    }
  }
}
