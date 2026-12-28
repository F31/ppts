// 全站共享的 HTTP helper 与请求头偏好设置

import { requestJSON } from '../core';
import { ClientIdentity, identityHeaders, languageHeader } from './identity';
export const DOWNLOAD_TIMEOUT_MS = 120_000;

export async function connectJSON<T>(identity: ClientIdentity, procedure: string, body: unknown, extraHeaders?: Record<string, string>, timeoutMs?: number, signal?: AbortSignal): Promise<T> {
  return requestJSON<T>({
    method: 'POST',
    url: procedure,
    headers: { 'Content-Type': 'application/json', ...identityHeaders(identity), ...languageHeader(identity), ...extraHeaders },
    body,
    label: procedure,
    timeoutMs,
    signal
  });
}

export async function getJSON<T>(identity: ClientIdentity, path: string, timeoutMs?: number, signal?: AbortSignal): Promise<T> {
  return requestJSON<T>({
    method: 'GET',
    url: path,
    headers: { ...identityHeaders(identity), ...languageHeader(identity) },
    label: `GET ${path}`,
    timeoutMs,
    signal
  });
}

export async function putJSON<T>(identity: ClientIdentity, path: string, body: Record<string, unknown>, signal?: AbortSignal): Promise<T> {
  return requestJSON<T>({
    method: 'PUT',
    url: path,
    headers: { ...identityHeaders(identity), ...languageHeader(identity), 'Content-Type': 'application/json' },
    body,
    label: `PUT ${path}`,
    signal
  });
}

export async function patchJSON<T>(identity: ClientIdentity, path: string, body: Record<string, unknown>, signal?: AbortSignal): Promise<T> {
  return requestJSON<T>({
    method: 'PATCH',
    url: path,
    headers: { ...identityHeaders(identity), ...languageHeader(identity), 'Content-Type': 'application/json' },
    body,
    label: `PATCH ${path}`,
    signal
  });
}

export async function postJSON<T>(identity: ClientIdentity, path: string, body: Record<string, unknown>, signal?: AbortSignal): Promise<T> {
  return requestJSON<T>({
    method: 'POST',
    url: path,
    headers: { ...identityHeaders(identity), ...languageHeader(identity), 'Content-Type': 'application/json' },
    body,
    label: `POST ${path}`,
    signal
  });
}

export async function deleteJSON<T>(identity: ClientIdentity, path: string, signal?: AbortSignal): Promise<T> {
  return requestJSON<T>({
    method: 'DELETE',
    url: path,
    headers: { ...identityHeaders(identity), ...languageHeader(identity) },
    label: `DELETE ${path}`,
    signal
  });
}
