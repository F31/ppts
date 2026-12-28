// 全量扫描门禁：禁止在 React setState updater 函数体内读取 currentTarget。
// React 19 在合成事件派发结束后把 currentTarget 置 null，updater 延后执行再读必抛错。
// 自包含词法扫描（剥离注释/字符串、正确解析模板 ${} 表达式与配对括号）：
//   - 已提前 `const v = e.currentTarget.value` 再传进 updater 的写法在 updater 范围之外，不误报。
//   - 字符串/注释里出现 "currentTarget" 字样不会误报。
import { readFileSync, readdirSync, statSync } from 'node:fs';
import { join, relative, dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

const __dir = dirname(fileURLToPath(import.meta.url));
const SRC = join(__dir, 'src');

function listSourceFiles(dir) {
  const out = [];
  for (const name of readdirSync(dir)) {
    const p = join(dir, name);
    if (statSync(p).isDirectory()) out.push(...listSourceFiles(p));
    else if (/\.(ts|tsx)$/.test(p)) out.push(p);
  }
  return out.sort();
}

// 产出非注释/非纯字符串的代码 token（字符串作为单个 token，模板字符串拆成 ${ expr } 片段递归 token 化）
function tokenize(src) {
  const tokens = [];
  let i = 0, n = src.length;
  const push = (type, text, pos) => tokens.push({ type, text, pos });

  function scanTemplate(startPos) {
    // 已进入反引号内部，扫描到未转义 ` 或 ${...}
    while (i < n) {
      const ch = src[i];
      if (ch === '\\') { i += 2; continue; }
      if (ch === '`') { i++; return; }
      if (ch === '$' && src[i + 1] === '{') {
        push('punct', '${', i);
        i += 2;
        scanCode(true); // 直到匹配的 }
        continue;
      }
      i++;
    }
  }

  function scanCode(inTemplateExpr) {
    let braceDepth = 0;
    while (i < n) {
      const ch = src[i];
      if (/\s/.test(ch)) { i++; continue; }
      if (ch === '/' && src[i + 1] === '/') {
        while (i < n && src[i] !== '\n') i++;
        continue;
      }
      if (ch === '/' && src[i + 1] === '*') {
        i += 2;
        while (i < n && !(src[i] === '*' && src[i + 1] === '/')) i++;
        i += 2;
        continue;
      }
      if (ch === "'" || ch === '"') {
        const start = i; const q = ch; i++;
        while (i < n && src[i] !== q) { if (src[i] === '\\') i++; i++; }
        i++;
        push('string', src.slice(start, i), start);
        continue;
      }
      if (ch === '`') {
        const start = i; i++;
        scanTemplate(start);
        push('string', '<template>', start);
        continue;
      }
      if (ch === '{') { braceDepth++; push('punct', '{', i++); continue; }
      if (ch === '}') {
        if (inTemplateExpr && braceDepth === 0) { push('punct', '}', i++); return; }
        braceDepth--; push('punct', '}', i++); continue;
      }
      if (ch === '=' && src[i + 1] === '>') { push('punct', '=>', i); i += 2; continue; }
      if (/[A-Za-z_$]/.test(ch)) {
        const start = i;
        while (i < n && /[\w$]/.test(src[i])) i++;
        push('ident', src.slice(start, i), start);
        continue;
      }
      if (/[0-9]/.test(ch)) {
        const start = i;
        while (i < n && /[\w.]/.test(src[i])) i++;
        push('num', src.slice(start, i), start);
        continue;
      }
      push('punct', ch, i++);
    }
  }
  scanCode(false);
  return tokens;
}

const OPEN = { '(': ')', '[': ']', '{': '}', '${': '}' };

function matchPair(tokens, idx) {
  const close = OPEN[tokens[idx].text];
  let depth = 0;
  for (let j = idx; j < tokens.length; j++) {
    const t = tokens[j].text;
    if (t in OPEN) depth++;
    else if (t === ')' || t === ']' || t === '}') {
      depth--;
      if (depth === 0) return j;
    }
  }
  return -1;
}

export function findUnsafeUpdaters(sourceText, label = 'sample.tsx') {
  const tokens = tokenize(sourceText);
  const hits = [];
  const lineOf = (pos) => sourceText.slice(0, pos).split('\n').length;

  for (let i = 0; i < tokens.length - 1; i++) {
    const t = tokens[i];
    if (t.type !== 'ident' || !/^set[A-Z]/.test(t.text)) continue;
    if (tokens[i + 1].text !== '(') continue;
    const callClose = matchPair(tokens, i + 1);
    if (callClose < 0) continue;
    // 只检查调用参数第一层（深度 1）里的 updater 箭头函数
    let depth = 0;
    for (let j = i + 2; j < callClose; j++) {
      const tok = tokens[j].text;
      if (tok in OPEN) {
        depth++;
        // `({ ... })` 对象括号也属于参数体内部，这里只看 `(` 的函数体标记即可
        continue;
      }
      if (tok === ')' || tok === ']' || tok === '}') { depth--; continue; }
      if (tok === '=>' && depth === 0) {
        // updater 箭头：body 是 { ... } 块或单行表达式直到参数逗号/结束
        let bodyStart = j + 1, bodyEnd = bodyStart;
        if (tokens[bodyStart]?.text === '{') {
          bodyEnd = matchPair(tokens, bodyStart);
          j = bodyEnd;
        } else {
          let d2 = 0;
          while (bodyEnd < callClose) {
            const t2 = tokens[bodyEnd].text;
            if (t2 in OPEN) d2++;
            else if (t2 === ')' || t2 === ']' || t2 === '}') {
              if (d2 === 0) break;
              d2--;
            } else if (t2 === ',' && d2 === 0) break;
            bodyEnd++;
          }
          j = bodyEnd - 1;
        }
        for (let k = bodyStart; k < bodyEnd; k++) {
          if (tokens[k].type === 'ident' && tokens[k].text === 'currentTarget') {
            hits.push(`${label}:${lineOf(tokens[k].pos)}`);
          }
        }
      }
    }
  }
  return hits;
}

if (process.argv.includes('--self-test')) {
  const cases = [
    [`setX((p) => ({ ...p, a: e.currentTarget.value }))`, 1, '单行对象 updater'],
    [`setX((s) => { s.x = e.currentTarget.checked; return s; })`, 1, '块级 updater'],
    [`const v = e.currentTarget.value; setX((p) => ({ ...p, a: v }))`, 0, '提前取值'],
    [`// setX(p => e.currentTarget.value)\nsetX(p => p + 1)`, 0, '注释干扰'],
    [`setX((p) => ({ ...p, a: "currentTarget" }))`, 0, '字符串干扰'],
    [`setX((p) => ({ ...p, a: \`\${e.currentTarget.value}\` }))`, 1, '模板表达式内 currentTarget']
  ];
  for (const [code, expected, label] of cases) {
    const got = findUnsafeUpdaters(code).length;
    if (got !== expected) { console.error(`self-test failed (${label}): expected ${expected}, got ${got}`); process.exit(1); }
  }
  console.log('updater-current-target-check self-test OK (6 cases)');
}

const isMainModule = process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url);
if (!process.argv.includes('--self-test') && isMainModule) {
  const allHits = [];
  for (const file of listSourceFiles(SRC)) {
    allHits.push(...findUnsafeUpdaters(readFileSync(file, 'utf8'), relative(__dir, file)));
  }
  if (allHits.length > 0) {
    console.error(`FAIL setState updater 内读取 currentTarget（${allHits.length} 处），必须先同步取出值再传给 updater：`);
    for (const h of allHits) console.error('  ' + h);
    process.exit(1);
  }
  console.log('OK setState updater 无 currentTarget 读取（全 src TS/TSX 扫描）');
}
