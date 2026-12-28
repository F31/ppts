import { createDownload, type ClientIdentity } from './api';

// downloadArtifactById 获取短期签名 URL 并触发浏览器下载（不在前端缓存或拼接内部对象键）。
export async function downloadArtifactById(identity: ClientIdentity, artifactId: string, format: string, fileTitle?: string): Promise<void> {
  const { signedUrl } = await createDownload(identity, artifactId, 3600);
  const ext = format === 'web_project' || format === 'html_bundle' ? 'zip' : format === 'ARTIFACT_FORMAT_MP4' ? 'mp4' : format || 'bin';
  const link = document.createElement('a');
  link.href = signedUrl;
  const safeTitle = (fileTitle || '').replace(/[\\/:*?"<>|]/g, '_').trim();
  link.download = `${safeTitle || artifactId}.${ext}`;
  link.rel = 'noopener';
  document.body.appendChild(link);
  link.click();
  link.remove();
}
