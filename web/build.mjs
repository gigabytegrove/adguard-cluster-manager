// Builds hashed, self-contained assets into dist. No external requests are made at run time.
import { build } from 'esbuild'
import { execFileSync } from 'node:child_process'
import { createHash } from 'node:crypto'
import { copyFileSync, mkdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs'

rmSync('dist', { recursive: true, force: true })
mkdirSync('dist/assets', { recursive: true })
execFileSync('node_modules/.bin/tailwindcss', ['-i', 'src/app.css', '-o', 'dist/app.tmp.css', '--minify'], { stdio: ['ignore', 'ignore', 'inherit'] })
await build({ entryPoints: ['src/main.tsx'], bundle: true, minify: true, format: 'esm', target: 'es2022', outfile: 'dist/app.tmp.js', jsx: 'automatic', jsxImportSource: 'preact', legalComments: 'none' })
const hashed = (tmp, name, ext) => {
  const b = readFileSync(tmp)
  const f = `assets/${name}-${createHash('sha256').update(b).digest('hex').slice(0, 10)}.${ext}`
  writeFileSync('dist/' + f, b)
  rmSync(tmp)
  return f
}
for (const [p, n] of [['atkinson-hyperlegible-next', 'sans'], ['atkinson-hyperlegible-mono', 'mono']])
  copyFileSync(`node_modules/@fontsource-variable/${p}/files/${p}-latin-wght-normal.woff2`, `dist/assets/${n}.woff2`)
const css = hashed('dist/app.tmp.css', 'app', 'css')
const js = hashed('dist/app.tmp.js', 'app', 'js')
copyFileSync('src/theme.js', 'dist/assets/theme.js')
copyFileSync('src/icon.svg', 'dist/icon.svg')
writeFileSync('dist/index.html', `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="color-scheme" content="light dark">
<title>AdGuard Cluster Manager</title>
<link rel="icon" href="/icon.svg" type="image/svg+xml">
<link rel="preload" href="/assets/sans.woff2" as="font" type="font/woff2" crossorigin>
<link rel="stylesheet" href="/${css}">
<script src="/assets/theme.js"></script>
</head>
<body>
<div id="app"></div>
<noscript>This interface needs JavaScript.</noscript>
<script type="module" src="/${js}"></script>
</body>
</html>
`)
console.log('built', css, js)
