#!/usr/bin/env node
/**
 * check-layout.mjs — kiểm tra cấu trúc workspace agycal.
 *
 * Luật được kiểm (xem AGENTS.md §1):
 *  1. File luật/trạng thái bắt buộc phải có ở gốc repo.
 *  2. Không có bản sao luật/trạng thái ở chỗ khác (`_tasks/`, thư mục con,
 *     `AGENTS.local.md`, `MEMORY.<agent>.md`...).
 *  3. `_tasks/` chỉ chứa đúng các thư mục con đã định nghĩa.
 *  4. Chỉ một git repo, ở gốc — không có repo lồng bên trong.
 *  5. Mọi link markdown tương đối phải trỏ tới file/dir có thật.
 *  6. Mọi file markdown phải ghi rõ tác giả (`**Tác giả**: ...`) ở đầu file.
 *
 * Tác giả: Buffy (Codebuff) — 2026-10-29 (bản gốc agymem)
 *          Devin (Devin) — 2026-11-30 (port sang agycal; repo này không có
 *          tài liệu upstream nên mọi .md đều phải qua cả hai bước kiểm)
 *
 * Dùng: node tools/check-layout.mjs [--root <dir>]
 * Thoát: 0 = pass, 1 = có lỗi, 2 = lỗi khi chạy chính script.
 */
import fs from 'node:fs';
import path from 'node:path';

const SKIP_DIRS = new Set([
  '.git',
  '.freebuff',
  // Source upstream để tham chiếu khi audit — gitignore, không thuộc workspace.
  'vendor',
  // Môi trường build / cache: không phải file của repo.
  '.venv',
  '__pycache__',
  '.pytest_cache',
  '.ruff_cache',
  '.mypy_cache',
  'node_modules',
  '.pnpm-store',
  '.yarn',
  'dist',
  'build',
  'out',
  '.next',
  'coverage',
  '.tmp',
  'tmp',
]);

// Tài liệu của upstream Calnode (Apache-2.0) được giữ nguyên văn: không gán tác
// giả agent và không kiểm link tương đối, vì chúng trỏ theo layout của upstream.
// Tài liệu do agent trong repo này viết thì vẫn phải qua cả hai bước kiểm.
const UPSTREAM_PATHS = [
  /^docs\//, // trừ docs/DECISIONS.md + docs/SETUP-INFO.md — xem DOCS_OWNED
  /^audit\//,
  /^frontend\//,
  /^internal\//,
  /^cmd\//,
  /^packaging\//,
  /^signatures\//,
  /^\.github\//,
  /^scripts\//,
];
const UPSTREAM_ROOT_DOCS = new Set([
  'AUDIT.md',
  'CHANGELOG.md',
  'CLA.md',
  'CLAUDE.md',
  'CONTRIBUTING.md',
  'DEPLOY.md',
  'README.upstream.md',
  'SECURITY.md',
  'TRADEMARK.md',
]);

// Ngoại lệ trong docs/: file repo này tự viết.
const DOCS_OWNED = new Set(['docs/DECISIONS.md', 'docs/SETUP-INFO.md']);

function isUpstreamDoc(file) {
  if (DOCS_OWNED.has(file)) return false;
  if (UPSTREAM_ROOT_DOCS.has(file)) return true;
  return UPSTREAM_PATHS.some((re) => re.test(file));
}

// File luật/trạng thái: bắt buộc, chỉ được nằm ở gốc repo.
const ROOT_REQUIRED = [
  'AGENTS.md',
  'AGENTS-DEV.md',
  'ARCHITECTURE.md',
  'README.md',
  'OWNER-PROFILE.md',
  'WORKSPACE-STATUS.md',
  'MEMORY.md',
  'project-tracker.yaml',
  'docs/DECISIONS.md',
];

// Tên file luật/trạng thái — xuất hiện ở đâu ngoài gốc là lỗi.
const STATE_NAMES = new Set([
  'AGENTS.md',
  'MEMORY.md',
  'OWNER-PROFILE.md',
  'WORKSPACE-STATUS.md',
  'project-tracker.yaml',
]);

// Mẫu tên file luật/memory tự chế của từng agent (AGENTS.local.md, MEMORY.claude.md...).
const AGENT_SPECIFIC = [/^AGENTS[._-]local\.md$/i, /^MEMORY[._-].+\.md$/i];

// Ngoại lệ có chủ đích: mẫu sổ tay, không phải sổ thật.
const ALLOWED_STATE_PATHS = new Set(['_tasks/templates/MEMORY.template.md']);

const TASKS_ALLOWED = new Set([
  'templates',
  'research',
  'plans',
  'playbooks',
  'memory',
  'archive',
]);

const args = process.argv.slice(2);
if (args.includes('--help') || args.includes('-h')) {
  console.log('Dùng: node tools/check-layout.mjs [--root <dir>]');
  process.exit(0);
}
const rootFlag = args.indexOf('--root');
const root = path.resolve(rootFlag > -1 ? args[rootFlag + 1] ?? '.' : process.cwd());

const errors = [];
const toPosix = (p) => p.split(path.sep).join('/');
const rel = (abs) => toPosix(path.relative(root, abs)) || '.';

function fail(file, message) {
  errors.push(file ? `${file}: ${message}` : message);
}

function walk(dir, out = []) {
  let entries;
  try {
    entries = fs.readdirSync(dir, { withFileTypes: true });
  } catch (err) {
    fail(rel(dir), `không đọc được thư mục: ${err.message}`);
    return out;
  }
  for (const entry of entries) {
    if (entry.name === '.git') {
      if (dir !== root) fail(rel(dir), 'có git repo lồng bên trong (chỉ được có một repo ở gốc)');
      continue;
    }
    if (SKIP_DIRS.has(entry.name)) continue;
    const abs = path.join(dir, entry.name);
    if (entry.isDirectory()) walk(abs, out);
    else if (entry.isFile()) out.push(abs);
    else if (entry.isSymbolicLink()) out.push(abs);
  }
  return out;
}

if (!fs.existsSync(root)) {
  console.error(`Không thấy thư mục: ${root}`);
  process.exit(2);
}

const allFiles = walk(root);
const relFiles = allFiles.map(rel);

// 1. File bắt buộc ở gốc.
for (const required of ROOT_REQUIRED) {
  const abs = path.join(root, required);
  if (!fs.existsSync(abs)) fail(required, 'thiếu file luật/trạng thái bắt buộc ở gốc repo');
  else if (!fs.statSync(abs).isFile()) fail(required, 'phải là file, không phải thư mục');
}

// 2. Không có bản sao / file luật riêng của từng agent.
for (const file of relFiles) {
  const base = path.basename(file);
  const dir = path.posix.dirname(file);
  if (ALLOWED_STATE_PATHS.has(file)) continue;

  if (STATE_NAMES.has(base) && dir !== '.') {
    fail(
      file,
      `luật/trạng thái chỉ được nằm ở gốc repo — chuyển về ./${base} (AGENTS.md §0.3, §1)`,
    );
    continue;
  }
  const isAgentSpecific = AGENT_SPECIFIC.some((re) => re.test(base));
  if (isAgentSpecific) {
    fail(file, 'không được tạo luật/memory riêng cho từng agent — gộp vào file chính');
  }
}

// 3. `_tasks/` chỉ chứa các thư mục con đã định nghĩa, không có file rời.
const tasksDir = path.join(root, '_tasks');
if (!fs.existsSync(tasksDir)) {
  fail('_tasks/', 'thiếu thư mục _tasks (research/plans/playbooks/memory/archive/templates)');
} else {
  for (const entry of fs.readdirSync(tasksDir, { withFileTypes: true })) {
    const relPath = `_tasks/${entry.name}`;
    if (entry.isDirectory()) {
      if (!TASKS_ALLOWED.has(entry.name)) {
        fail(relPath, `thư mục không thuộc layout (chỉ có: ${[...TASKS_ALLOWED].join(', ')})`);
      }
    } else {
      fail(relPath, 'file rời trong _tasks/ — đặt vào thư mục con tương ứng');
    }
  }
}

// 4. Link markdown tương đối phải trỏ tới file/dir có thật.
const LINK_RE = /\[[^\]]*\]\(\s*([^)\s]+)(?:\s+"[^"]*")?\s*\)/g;
let mdFiles = 0;
let linksChecked = 0;
let linksSkipped = 0;

for (const abs of allFiles.filter((f) => f.endsWith('.md'))) {
  if (isUpstreamDoc(rel(abs))) {
    linksSkipped += 1;
    continue;
  }
  mdFiles += 1;
  const file = rel(abs);
  let text;
  try {
    text = fs.readFileSync(abs, 'utf8');
  } catch (err) {
    fail(file, `không đọc được file: ${err.message}`);
    continue;
  }

  // Bỏ code fence (``` / ~~~) và inline code: đó là ví dụ, không phải link thật.
  const lines = text.split(/\r?\n/);
  let inFence = false;
  lines.forEach((line, index) => {
    if (/^\s*(```|~~~)/.test(line)) {
      inFence = !inFence;
      return;
    }
    if (inFence) return;
    const withoutCode = line.replace(/`[^`]*`/g, '');

    for (const match of withoutCode.matchAll(LINK_RE)) {
      const rawTarget = match[1];
      if (/^(https?:|mailto:|tel:|#|\/\/)/i.test(rawTarget)) {
        linksSkipped += 1;
        continue;
      }
      // Placeholder trong template / ví dụ (YYYY-MM-DD, <topic>, {name}).
      if (/YYYY|MM-DD|<[^>]*>|\{[^}]*\}/.test(rawTarget)) {
        linksSkipped += 1;
        continue;
      }
      const targetNoAnchor = rawTarget.split('#')[0];
      if (!targetNoAnchor) {
        linksSkipped += 1;
        continue;
      }
      let decoded = targetNoAnchor;
      try {
        decoded = decodeURIComponent(targetNoAnchor);
      } catch {
        /* giữ nguyên nếu không decode được */
      }
      const resolved = decoded.startsWith('/')
        ? path.join(root, decoded.slice(1))
        : path.resolve(path.dirname(abs), decoded);
      linksChecked += 1;
      if (!fs.existsSync(resolved)) {
        fail(`${file}:${index + 1}`, `link gãy -> ${rawTarget}`);
      }
    }
  });
}

// 5. Mọi file markdown phải ghi rõ tác giả ngay đầu file.
const AUTHOR_RE = /^\*\*Tác giả\*\*:\s*(.+)$/m;
const AUTHOR_WINDOW = 40;
let authorsChecked = 0;

for (const abs of allFiles.filter((f) => f.endsWith('.md'))) {
  const file = rel(abs);
  if (isUpstreamDoc(file)) continue;
  let head;
  try {
    head = fs.readFileSync(abs, 'utf8').split(/\r?\n/).slice(0, AUTHOR_WINDOW).join('\n');
  } catch {
    continue;
  }
  authorsChecked += 1;
  const match = head.match(AUTHOR_RE);
  if (!match) {
    fail(file, `thiếu dòng \`**Tác giả**: ...\` trong ${AUTHOR_WINDOW} dòng đầu (AGENTS.md §9)`);
  } else if (!match[1].replace(/[\s·|—-]+$/g, '').trim()) {
    fail(file, 'dòng `**Tác giả**` để trống — ghi tên agent/tool đã viết file');
  }
}

const summary = {
  root: toPosix(root),
  files: allFiles.length,
  markdown: mdFiles,
  linksChecked,
  linksSkipped,
  authorsChecked,
};

if (errors.length > 0) {
  console.error(`FAIL — ${errors.length} lỗi layout`);
  for (const err of errors) console.error(`  ✗ ${err}`);
  console.error(
    `Đã quét ${summary.files} file (${summary.markdown} markdown), ${summary.linksChecked} link tương đối.`,
  );
  process.exit(1);
}

console.log(
  `PASS — layout đúng: ${summary.files} file (${summary.markdown} markdown), ` +
    `${summary.linksChecked} link tương đối OK, ${summary.linksSkipped} link ngoài/placeholder bỏ qua, ` +
    `${summary.authorsChecked} file có dòng tác giả.`,
);
