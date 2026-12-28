import { writeFileSync, readdirSync, readFileSync, statSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { gzipSync, brotliCompressSync, constants } from 'node:zlib';
import { join } from 'node:path';
import { defineConfig, type Plugin } from 'vite';
import react from '@vitejs/plugin-react';

// 开发态 API 目标：默认 8080；若被其他服务占用，用 PPTS_DEV_API_TARGET 覆盖（如 8081）。
const API_TARGET = process.env.PPTS_DEV_API_TARGET || 'http://localhost:8080';

// 后端 REST 端点分布在多个顶级路径（不只 /api），Connect RPC 走 /ppts.v1.。
// 这些前缀必须全部代理，否则 dev 模式下 REST 请求会被 Vite 的 SPA fallback 回退成
// index.html（HTML），前端 response.json() 解析时抛「Unexpected token '<'」，
// 表现就是角色信息读取失败、权限判定被放宽（A26）。
const REST_PREFIXES = [
  '/api',
  '/members',
  '/projects',
  '/artifacts',
  '/auth',
  '/jobs',
  '/tags',
  '/folders',
  '/me',
  '/public',
  '/settings',
  '/login',
  '/ppts/object',
  '/healthz',
  '/debug/vars'
];

// 为 JS/CSS 预生成 brotli(.br) 与 gzip(.gz) 旁路文件，Go 静态服务直接按 Accept-Encoding 下发，
// 无需运行期压缩，也不依赖反向代理自身的压缩开关（经 Nginx 反代时 Content-Encoding 原样透传）。
function precompressAssets(): Plugin {
  return {
    name: 'precompress-assets',
    closeBundle() {
      const assetsDir = fileURLToPath(new URL('./dist/assets', import.meta.url));
      for (const entry of readdirSync(assetsDir)) {
        if (!entry.endsWith('.js') && !entry.endsWith('.css')) continue;
        const full = join(assetsDir, entry);
        if (!statSync(full).isFile()) continue;
        const buf = readFileSync(full);
        if (buf.byteLength < 1024) continue;
        writeFileSync(`${full}.br`, brotliCompressSync(buf, { params: { [constants.BROTLI_PARAM_QUALITY]: 9 } }));
        writeFileSync(`${full}.gz`, gzipSync(buf, { level: 9 }));
      }
    }
  };
}

export default defineConfig({
  // 注意：不要在这里 define VITE_ALLOW_DEV_IDENTITY —— 发行版登录页不允许出现开发身份入口。
  // 开发态（vite dev）由 auth.ts 的 import.meta.env.DEV 自动放行；确有联调需要时用
  // `VITE_ALLOW_DEV_IDENTITY=true npm run build` 显式构建。
  build: {
    rolldownOptions: {
      output: {
        codeSplitting: {
          groups: [
            // React 运行时独立分包：业务发版时 vendor 哈希不变，老用户跨版本命中 immutable 缓存。
            { name: 'react-vendor', test: /node_modules[\\/](?:react|react-dom|scheduler)[\\/]/, priority: 20 }
          ]
        }
      }
    }
  },
  plugins: [
    react(),
    {
      // dist/ 里必须始终存在至少一个文件：Go 侧 web/embed.go 用 `//go:embed all:dist`，
      // 目录不存在或为空时 `go build ./...` / `go vet ./...` 直接报
      // "pattern all:dist: no matching files found"。vite build 会清空 outDir，
      // 于是每次构建都会把占位文件删掉，一次 `git add -A` 就会把删除提交上去——
      // 历史上删过四次，CI 的 lint job 因此长期红着（race/test/postgres 等一律被 skip）。
      // 构建结束把占位写回去，删不掉就不会再复发。
      name: 'keep-dist-placeholder',
      closeBundle() {
        // 用 import.meta.url 定位，避免 cwd 不同（npm 在 web/ 下跑，CI 也一样）时写错地方。
        writeFileSync(new URL('./dist/.gitkeep', import.meta.url), '');
      }
    },
    precompressAssets()
  ],
  server: {
    port: 5173,
    proxy: {
      // Connect RPC（过程名以 /ppts.v1. 开头）优先级最高，放在最前。
      '/ppts.v1.': {
        target: API_TARGET,
        changeOrigin: true
      },
      // 其余为原生 REST 端点，按精确前缀代理；顺序不影响行为，Vite 按 key 前缀匹配。
      ...Object.fromEntries(
        REST_PREFIXES.map((prefix) => [prefix, { target: API_TARGET, changeOrigin: true }])
      )
    }
  }
});
