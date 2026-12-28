#!/usr/bin/env node
/**
 * api-contract-check —— 前端 HTTP 契约门禁。
 *
 * 守护四条不变量（都源于真实缺陷）：
 *
 * 1) 网络请求只允许出现在 api/*.ts / auth.ts / core.ts。散落在页面组件里的 fetch 会各自发明错误处理，
 *    而 apiError.ts 的 isNotFound / isUnimplemented / describeApiError 依赖 instanceof ConnectError——
 *    一处自制 Error 就会让探测容错、功能未启用提示静默失效（A26）。
 * 2) 每个发起 fetch 的函数，必须把失败交给 httpConnectError / connectErrorFrom（唯一解析实现），
 *    或显式标注 `// fetch-ok: <理由>`（限外部端点：OIDC IdP、对象存储签名 URL 等）。
 * 3) api.ts 里同一个函数出现 fetch 又出现 `throw new Error(` —— 说明又写了一份自制错误，直接拦。
 *    （auth.ts 不在此列：它对接外部 OIDC IdP，响应不是本项目的 {code,message} 契约，
 *     但仍必须逐处标注 `// fetch-ok: 理由`。）
 * 4) 前端 REST 路径必须在 Go 路由表里真实存在。前后端各抄一份路径字符串，
 *    少一个 `/api` 前缀就是 404，而且只在 UI 上出现（脚本验收走完整路径，看不见）。
 *
 * 用法：node api-contract-check.mjs
 */
import { readFileSync, readdirSync, statSync } from 'node:fs';
import { join, relative } from 'node:path';

const ROOT = process.cwd();
const SRC = join(ROOT, 'src');
// ALLOWED_FILES 是「允许发起网络请求的文件」（相对 src 的路径）。
//
// P2-C1 起加入 core.ts：它是全站唯一的请求出口（超时/重试/错误归一），
// api.ts 的 helper 已经不再自己调 fetch。若不允许它，门禁会把收口本身判成违规。
// P2-C2 起改为路径集合：api.ts 已按域拆到 api/<domain>.ts，按 basename 判定会放过同名文件。
const ALLOWED_FILES = new Set(['api.ts', 'auth.ts', 'core.ts']);

// apiDirFiles 列出 src/api/ 下的所有 .ts（P2-C2 拆分后的域文件）。
// 采用递归扫描而非硬编码清单：新增域文件时无需记得同步这里，
// 清单过期正是这类门禁最常见的失效方式。
function apiDirFiles() {
  const dir = join(SRC, 'api');
  const out = [];
  try {
    for (const name of readdirSync(dir)) {
      if (/\.ts$/.test(name)) out.push(`api/${name}`);
    }
  } catch {
    // 目录不存在（尚未拆分的分支）：留空即可，后续检查按实际文件走。
  }
  return out;
}
const ALLOWED_API_PATHS = new Set(apiDirFiles());

// 分享播放器（src/sharePlayer/）是**独立 IIFE 构建**的产物：vite.share.config.ts 把它
// 打成 file:// 下可直接双击播放的经典脚本，不能 import 站内 core.ts/api.ts（会引入
// Connect、鉴权与站内运行时，直接破坏 V14 自包含与「断网可播」）。
//
// 因此它有且仅允许有一处自带 fetch——V20 在线观看埋点。白名单按**具体文件**给，
// 不按目录放宽：新增文件仍会被拦。错误处理契约没有被豁免：下面仍要求逐处
// `// fetch-ok: 理由`，且 share-telemetry-check.mjs 静态钉住「只有一处 + 失败静默」。
const SHARE_PLAYER_FETCH_FILES = new Set(['sharePlayer/main.ts']);

function walk(dir) {
  const out = [];
  for (const name of readdirSync(dir)) {
    const p = join(dir, name);
    const st = statSync(p);
    if (st.isDirectory()) out.push(...walk(p));
    else if (/\.(ts|tsx)$/.test(name)) out.push(p);
  }
  return out;
}

// 顶层/缩进两格以内的函数声明起始行（api.ts / auth.ts 的导出函数均写在第 0 列）。
const FN_START = /^(?:export\s+)?(?:async\s+)?function\s+\w+|^  (?:export\s+)?(?:async\s+)?(?:const|let|function)\s+\w+.*=>\s*\{?\s*$/;

function splitFunctions(lines) {
  // 返回 [{ start, end, name }]
  const fns = [];
  lines.forEach((line, i) => {
    if (FN_START.test(line)) {
      const m = line.match(/function\s+(\w+)/) || line.match(/(?:const|let)\s+(\w+)/);
      fns.push({ start: i, name: m ? m[1] : `<anonymous:${i + 1}>` });
    }
  });
  fns.forEach((fn, idx) => {
    fn.end = idx + 1 < fns.length ? fns[idx + 1].start : lines.length;
  });
  return fns;
}

const errors = [];
const files = walk(SRC);

for (const file of files) {
  const rel = relative(SRC, file).split('\\').join('/');
  const lines = readFileSync(file, 'utf8').split(/\r?\n/);
  const base = rel.split('/').pop();

  const fetchLines = [];
  lines.forEach((l, i) => {
    if (/\bfetch\s*\(/.test(l)) fetchLines.push(i);
  });
  if (fetchLines.length === 0) continue;

  // 不变量 1：只允许在请求层（core.ts / api.ts / api/<domain>.ts / auth.ts）发起请求，
  // 外加分享播放器那一处显式白名单（见 SHARE_PLAYER_FETCH_FILES 的理由）。
  const sharePlayerFetch = SHARE_PLAYER_FETCH_FILES.has(rel);
  if (sharePlayerFetch && fetchLines.length !== 1) {
    errors.push(`${rel}: 分享播放器只允许一处埋点 fetch，实际 ${fetchLines.length} 处（第 ${fetchLines.map((i) => i + 1).join(', ')} 行）。`);
    continue;
  }
  const isApiLayer = ALLOWED_API_PATHS.has(rel) || ALLOWED_FILES.has(rel) || sharePlayerFetch;
  if (!isApiLayer) {
    errors.push(`${rel}: 不允许在组件/页面里直接调用 fetch（第 ${fetchLines.map((i) => i + 1).join(', ')} 行）。所有网络请求必须走 core.ts/api.ts，以保证错误处理契约一致（参见 httpConnectError）。`);
    continue;
  }

  const fns = splitFunctions(lines);
  for (const lineNo of fetchLines) {
    const fn = fns.filter((f) => lineNo >= f.start && lineNo < f.end).pop();
    if (!fn) {
      errors.push(`${rel}:${lineNo + 1} 的 fetch 不在任何函数体内，无法判定错误处理契约。`);
      continue;
    }
    const body = lines.slice(fn.start, fn.end);
    const bodyText = body.join('\n');
    const delegated = /httpConnectError\s*\(|connectErrorFrom\s*\(/.test(bodyText);
    const marked = /\/\/\s*fetch-ok:/.test(bodyText);
    if (!delegated && !marked) {
      errors.push(`${rel}:${fn.start + 1} 的 ${fn.name}() 发起了 fetch 但既未把失败交给 httpConnectError/connectErrorFrom，也没有 \`// fetch-ok: 理由\` 标注。`);
    }
    // 不变量 3：同一函数里 fetch + throw new Error = 自制错误实现。
    // 约束 core.ts / api.ts / api/<domain>.ts（对接自家后端，错误契约必须唯一）；
    // auth.ts 是与外部 IdP 通信的豁免项。
    if (base !== 'auth.ts' && /throw\s+new\s+Error\s*\(/.test(bodyText)) {
      errors.push(`${rel}:${fn.start + 1} 的 ${fn.name}() 同时出现 fetch 与 throw new Error——自制 HTTP 错误会让 isNotFound/isUnimplemented 静默失效，请改用 httpConnectError。`);
    }
  }
}

// 不变量 2b：信封解析实现只允许一份（防止有人复制出新分支）。
// P2-C2：原来只硬读 src/api.ts，拆分后该文件里的 helper 已迁走，
// 若继续只扫它就变成了永远绿的无效门禁 —— 改为扫描请求层的所有文件。
{
  let total = 0;
  const where = [];
  for (const target of ['core.ts', 'api.ts', ...ALLOWED_API_PATHS]) {
    const full = join(SRC, target.split('/').join('/'));
    let text = '';
    try {
      text = readFileSync(full, 'utf8');
    } catch {
      continue;
    }
    const hits = text.match(/\(\s*await\s+\w+\.json\(\)\s*\)\s*as\s*\{\s*code\?:/g) || [];
    if (hits.length > 0) {
      total += hits.length;
      where.push(`${target}(${hits.length})`);
    }
  }
  if (total > 1) {
    errors.push(`请求层发现 ${total} 份 {code,message} 信封解析实现 [${where.join(', ')}]，应只剩 core.ts connectErrorFrom 里的一份。`);
  }
}

// 不变量 4：前端调用的 REST 路径必须能在后端路由表里找到。
//
// 起因（真实缺陷）：createArtifactExport 的 REST 分支把请求发到 `/projects/{id}/exports`，
// 后端注册的却是 `/api/projects/{projectId}/exports` → UI 导出 MP4 / HTML 成品包必然 404。
// 脚本验收用的是完整路径，所以从 M6-1 起一直没被任何门禁或人工步骤发现。
//
// 归一规则：模板变量 ${...} 与 Go 的 {param} 都折成 `*`；但只有「紧跟 / 的变量」算路径段，
// 拼在段尾的（如 `animation-options${query}`）是查询串后缀，直接丢弃。
function normaliseRoute(path) {
  return path
    .replace(/(^|\/)\$\{[^}]*\}/g, (_, pre) => `${pre}*`)
    .replace(/\$\{[^}]*\}/g, '')
    .replace(/\{[^}]+\}/g, '*')
    .replace(/\*+$/, '')
    .split('?')[0]
    .replace(/\/$/, '');
}

{
  const GO_API = join(ROOT, '..', 'internal', 'api');
  const routes = new Set();
  let parsed = 0;
  try {
    for (const name of readdirSync(GO_API)) {
      if (!name.endsWith('.go') || name.endsWith('_test.go')) continue;
      const src = readFileSync(join(GO_API, name), 'utf8');
      for (const m of src.matchAll(/mux\.Handle(?:Func)?\(\s*"(?:(?:GET|POST|PUT|PATCH|DELETE) )?([^"]+)"/g)) {
        routes.add(normaliseRoute(m[1]));
        parsed += 1;
      }
    }
  } catch (e) {
    errors.push(`无法读取后端路由表（${GO_API}）：${e.message}。门禁不能静默通过。`);
  }
  // 解析崩了会让下面的"全部命中"变成假绿：用数量下限兜住。
  if (parsed > 0 && parsed < 80) {
    errors.push(`只从后端解析到 ${parsed} 条路由（预期 100+），路由表解析可能已失效，先修门禁本身。`);
  }
  if (parsed === 0 && errors.length === 0) {
    errors.push('后端路由表解析为空，路径校验形同虚设。');
  }

  // 只看本仓库自己的 REST 端点：以 /api 或顶层资源名开头。
  const PATH_LITERAL = /[`'"](\/(?:api\/)?(?:projects|tags|folders|members|auth|ppts|shared|library)\/[^`'"]*)[`'"]/g;
  for (const target of ALLOWED_API_PATHS) {
    const src = readFileSync(join(SRC, target), 'utf8');
    for (const m of src.matchAll(PATH_LITERAL)) {
      const normalised = normaliseRoute(m[1]);
      if (!routes.has(normalised)) {
        errors.push(`src/${target}: 调用的 ${m[1]} 在后端没有对应路由（归一后 ${normalised}）。多半是漏了前缀或改了一侧路径，UI 上会直接 404。`);
      }
    }
  }
}

// 不变量 5：单页动效的每个 URL 都必须带 scope 查询串。
//
// 真实缺陷：previewAnimation 的 POST 少了 queryOf(scope)，服务端按
// (sourceRevisionNo=0, language=zh-CN) 找**已保存的规格**，而规格存在 rev1 的键下，
// 于是页面点「预览这一页」恒返回 no_animation；用 curl 手工补上查询串却能渲出 MP4。
// 这类「前后端各自抄一份复合键」的偏差，类型系统与不变量 4 的路径校验都看不见。
{
  const animPath = join(SRC, 'api', 'animation.ts');
  const animSrc = readFileSync(animPath, 'utf8');
  for (const m of animSrc.matchAll(/`\$\{basePath\(scope\)\}([^`]*)`/g)) {
    if (!m[1].includes('queryOf(scope')) {
      errors.push(`src/api/animation.ts: 单页动效 URL 少了 queryOf(scope)：${m[0]}。服务端按 (sourceRevisionNo, language) 找规格，漏掉会报 no_animation。`);
    }
  }
}

// 不变量 6：apiError.ts 的数据化错误码映射表引用的 i18n 文案 key 必须同时存在于 zh/en 词典。
//
// 数据表里的 key 是普通字符串而非 t('...') 调用，i18n-check 的「引用不存在 key」检查只扫
// t() 实参，漏报这里；一旦写错 key，界面会原样显示 err.xxx。
{
  const errPath = join(SRC, 'apiError.ts');
  const errSrc = readFileSync(errPath, 'utf8');
  const block = errSrc.match(/const CODE_MESSAGE_KEYS[\s\S]*?\n\};/);
  if (!block) {
    errors.push('src/apiError.ts: 未找到 CODE_MESSAGE_KEYS 映射表，契约门禁解析可能已失效。');
  } else {
    const keys = [...block[0].matchAll(/'([a-z][A-Za-z0-9_.]*)'/g)]
      .map((m) => m[1])
      .filter((k) => k.includes('.'));
    if (keys.length < 30) {
      errors.push(`src/apiError.ts: 只解析到 ${keys.length} 条错误文案 key（预期 30+），映射表解析可能已失效。`);
    }
    const zh = JSON.parse(readFileSync(join(SRC, 'i18n', 'zh.json'), 'utf8'));
    const en = JSON.parse(readFileSync(join(SRC, 'i18n', 'en.json'), 'utf8'));
    for (const key of new Set(keys)) {
      if (!(key in zh) || !(key in en)) {
        errors.push(`src/apiError.ts: CODE_MESSAGE_KEYS 引用的 i18n key「${key}」在 zh.json/en.json 缺失，界面会原样显示该 key。`);
      }
    }
  }
}

// 不变量 7：后端只返回 code（没有 message）的错误，必须在前端 CODE_MESSAGE_KEYS/CODE_ALIASES 有映射。
//
// 否则英文界面会落到兜底文案或原样显示裸 code；新增接口时也容易忘记补本地化。
{
  const errSrc = readFileSync(join(SRC, 'apiError.ts'), 'utf8');
  const known = new Set();
  for (const blockRe of [/const CODE_ALIASES[\s\S]*?\n\};/, /const CODE_MESSAGE_KEYS[\s\S]*?\n\};/]) {
    const m = errSrc.match(blockRe);
    if (!m) continue;
    for (const hit of m[0].matchAll(/^\s*([a-z0-9_]+)\s*:/gm)) known.add(hit[1]);
  }
  const GO_API = join(ROOT, '..', 'internal', 'api');
  const unmapped = new Map();
  let names = [];
  try {
    names = readdirSync(GO_API).filter((n) => n.endsWith('.go') && !n.endsWith('_test.go'));
  } catch (e) {
    errors.push(`无法读取后端 API 目录做错误码映射检查：${e.message}。`);
  }
  for (const name of names) {
    const lines = readFileSync(join(GO_API, name), 'utf8').split(/\r?\n/);
    for (let i = 0; i < lines.length; i++) {
      const m = lines[i].match(/"code"\s*:\s*"([a-z0-9_]+)"/);
      if (!m) continue;
      const block = lines.slice(i, i + 4).join('\n');
      if (block.includes('"message"') || block.includes('"rule"')) continue;
      if (!known.has(m[1])) {
        if (!unmapped.has(m[1])) unmapped.set(m[1], `${name}:${i + 1}`);
      }
    }
  }
  for (const [code, where] of unmapped) {
    errors.push(`后端错误码「${code}」只返回 code 无 message（${where}），但前端 apiError 未映射；请在 CODE_MESSAGE_KEYS/CODE_ALIASES 补文案或让后端返回可读 message。`);
  }
}

if (errors.length > 0) {
  console.error(`FAIL：API 契约检查未通过（${errors.length} 项）\n`);
  for (const e of errors) console.error(' - ' + e);
  process.exit(1);
}
console.log('OK：前端 HTTP 契约检查通过（请求集中在 api/*.ts/auth.ts/core.ts，错误处理统一走 Connect 契约）。');
