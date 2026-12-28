import type { GatewayKind, GatewayProtocol } from './api';

// 协议目录由后端 /api/model-gateways/catalog 下发；这里只保留与后端一致的兜底副本，
// 供目录接口请求失败时表单仍可操作。纯数据模块，不包含组件逻辑。
export const fallbackProtocols: GatewayProtocol[] = [
  {
    id: 'cosyvoice', kind: 'tts', labelKey: 'gateway.providerCosyVoice', hintKey: 'gateway.providerCosyVoiceHint',
    capabilities: ['tts.synthesize', 'voice_clone.reference'],
    defaults: { baseUrl: 'http://127.0.0.1:50000', model: 'Fun-CosyVoice3-0.5B', voice: '' }
  },
  {
    id: 'custom_http', kind: 'tts', labelKey: 'gateway.providerCustomHttp', hintKey: 'gateway.providerCustomHttpHint',
    capabilities: ['tts.synthesize'],
    defaults: {
      baseUrl: '', model: '', voice: '',
      options: {
        path: '/v1/audio/speech', method: 'POST', requestFormat: 'json',
        requestTemplate: '{"model":"{{model}}","input":"{{text}}","voice":"{{voice}}","response_format":"wav","speed":"{{speed}}"}',
        responseType: 'binary', responsePath: ''
      }
    }
  },
  {
    id: 'openai_compatible', kind: 'llm', labelKey: 'gateway.protocolLlmOpenAI', hintKey: 'gateway.protocolLlmOpenAIHint',
    capabilities: ['llm.generate', 'llm.vision'], defaults: { baseUrl: '', model: 'Qwen/Qwen2.5-7B-Instruct', voice: '' }
  },
  {
    id: 'custom_http', kind: 'asr', labelKey: 'gateway.protocolAsrCustomHttp', hintKey: 'gateway.protocolAsrCustomHttpHint',
    capabilities: ['asr.transcribe'],
    defaults: {
      baseUrl: '', model: '', voice: '',
      options: {
        path: '/v1/audio/transcriptions', method: 'POST', requestFormat: 'multipart',
        requestTemplate: '{"model":"{{model}}"}', fileField: 'file',
        responseType: 'json_text', responsePath: 'text'
      }
    }
  }
];

export const defaultGatewayModelByKind: Record<GatewayKind, string> = {
  tts: 'FunAudioLLM/CosyVoice2-0.5B',
  llm: 'Qwen/Qwen2.5-7B-Instruct',
  asr: 'FunAudioLLM/SenseVoiceSmall'
};
