import type { PlaybackManifest, SlideSummary } from '../types';
import { getJSON } from './http';
import type { ClientIdentity } from './identity';
import type { NarrationStatus } from './narration';
import type { ProjectParseStatus } from './projects';

export type EditorBootstrapPayload = {
  slides: SlideSummary[] | null;
  revisionNo: number;
  parseStatus: ProjectParseStatus | null;
  render?: { slides?: Array<{ slideId: string; url: string; previewUrl?: string }>; thumbs?: Array<{ slideId: string; url: string }>; renderer?: string };
  narration?: NarrationStatus | null;
  manifest?: PlaybackManifest | null;
  narrationErr?: string;
};

// 编辑器首屏聚合：一次请求返回页面列表（或解析状态）、页图签名 URL 与播放清单（音频为 AAC Web URL）。
export async function getEditorBootstrap(
  identity: ClientIdentity,
  projectId: string,
  revisionNo?: number,
  signal?: AbortSignal
): Promise<EditorBootstrapPayload> {
  const qs = revisionNo && revisionNo > 0 ? `?revision_no=${revisionNo}` : '';
  const data = await getJSON<EditorBootstrapPayload>(
    identity,
    `/projects/${encodeURIComponent(projectId)}/editor-bootstrap${qs}`,
    60_000,
    signal
  );
  return { ...data, revisionNo: Number(data.revisionNo) || 0 };
}

// 配音清单聚合刷新：一次请求返回状态与播放清单（替代原 revision-narration → GetManifest 两跳）。
export async function getWebPlayback(
  identity: ClientIdentity,
  projectId: string,
  revisionNo: number
): Promise<{ status: NarrationStatus; manifest: PlaybackManifest | null }> {
  return getJSON(
    identity,
    `/projects/${encodeURIComponent(projectId)}/revisions/${revisionNo}/web-playback`,
    60_000
  );
}
