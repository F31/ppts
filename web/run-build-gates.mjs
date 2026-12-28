#!/usr/bin/env node
// 并行运行 package.json 中已有的独立门禁脚本（脚本名以 package.json 为唯一来源，不复制命令内容）。
// 并发 4：每个子进程输出独立缓冲，结束时完整输出或失败时完整回放，避免并行日志交错难读。
import { spawn } from 'node:child_process';
import { readFileSync } from 'node:fs';

const gateNames = [
  'contrast',
  'updater:check',
  'typecheck:strict',
  'i18n:check',
  'scroll:test',
  'api:check',
  'route:check',
  'artifact-share:check',
  'core:test',
  'readcache:test',
  'polling:test',
  'freeze:test',
  'fps:test',
  'playerclock:test',
  'animation:test',
  'batch:test',
  'telemetry:test',
  'script:test',
  'visibility:test',
  'preview:test',
  'report:test',
  'anchors:test',
  'ttsmodel:test',
  'compare:test',
  'focus:test',
  'pronunciation:test',
  'focuspreview:test',
  'gateway:test',
  'cloneaudio:test',
  'probe:test',
  'localauth:test',
  'oneclick:test',
  'narration:test',
  'jobstep:test',
  'projectstatus:test',
  'slidepreload:test',
  'scriptexport:test',
  'playbacktiming:test'
];

const pkg = JSON.parse(readFileSync(new URL('./package.json', import.meta.url), 'utf8'));
for (const name of gateNames) {
  if (!pkg.scripts || !pkg.scripts[name]) {
    console.error(`run-build-gates: missing script "${name}" in package.json`);
    process.exit(2);
  }
}

const npmBin = process.platform === 'win32' ? 'npm.cmd' : 'npm';
const concurrency = Number(process.env.PPTS_CHECK_CONCURRENCY || 4) || 4;
const startedAll = Date.now();
let cursor = 0;
let failed = 0;
const durations = new Map();

function runOne(name) {
  return new Promise((resolve) => {
    const started = Date.now();
    const child = spawn(npmBin, ['run', '--silent', name], {
      cwd: process.cwd(),
      env: process.env,
      stdio: ['ignore', 'pipe', 'pipe']
    });
    let out = '';
    const append = (chunk) => {
      if (out.length < 512 * 1024) out += chunk.toString();
    };
    child.stdout.on('data', append);
    child.stderr.on('data', append);
    child.on('error', (err) => {
      durations.set(name, Date.now() - started);
      out += `\nspawn error: ${err.message}\n`;
      failed += 1;
      console.error(`✗ ${name}\n${out}`);
      resolve();
    });
    child.on('close', (code) => {
      durations.set(name, Date.now() - started);
      if (code === 0) {
        console.log(`✓ ${name} (${Date.now() - started}ms)`);
      } else {
        failed += 1;
        console.error(`✗ ${name} (exit ${code})\n${out}`);
      }
      resolve();
    });
  });
}

async function worker() {
  while (cursor < gateNames.length) {
    const next = gateNames[cursor];
    cursor += 1;
    await runOne(next);
  }
}

await Promise.all(Array.from({ length: Math.min(concurrency, gateNames.length) }, () => worker()));

if (failed > 0) {
  console.error(`\nrun-build-gates: ${failed}/${gateNames.length} gate(s) failed in ${Date.now() - startedAll}ms`);
  process.exit(1);
}
console.log(`\nrun-build-gates: all ${gateNames.length} gates passed in ${Date.now() - startedAll}ms (concurrency=${concurrency})`);
