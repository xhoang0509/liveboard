#!/usr/bin/env node
/**
 * check-backlog.mjs — kiểm tra tiến độ backlog trong docs/onchain-roadmap.md
 *
 *   node scripts/check-backlog.mjs              báo cáo tổng quan + việc tồn đọng
 *   node scripts/check-backlog.mjs --next       việc tồn đọng đầu tiên (làm tiếp)
 *   node scripts/check-backlog.mjs --epic E9    chỉ một epic (E1..E9)
 *   node scripts/check-backlog.mjs --verify     đối chiếu ✅ với bằng chứng trong code;
 *                                               exit 1 nếu task đã ✅ mà không thấy bằng chứng
 *   node scripts/check-backlog.mjs --json       xuất JSON (cho script khác / CI)
 *
 * Quy ước trạng thái trong roadmap: "OC-101 ✅" = xong, "OC-102 ◐" = một phần,
 * không ký hiệu = chưa làm. Script chỉ đọc, không tự sửa roadmap.
 */
import { existsSync, readFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

const root = join(dirname(fileURLToPath(import.meta.url)), '..');
const roadmapPath = join(root, 'docs', 'onchain-roadmap.md');
const text = readFileSync(roadmapPath, 'utf8');

const args = new Set(process.argv.slice(2));
const epicFilter = (() => {
  const a = process.argv.find((x) => x.startsWith('--epic='));
  const i = process.argv.indexOf('--epic');
  return (a ? a.split('=')[1] : i >= 0 ? process.argv[i + 1] : '') || '';
})();

/* ------------------------------------------------------------ parse roadmap */

const tasks = [];
let epic = '';
for (const line of text.split('\n')) {
  const h = line.match(/^###\s+Epic\s+(E\d+)\s+—\s*(.+)$/);
  if (h) {
    epic = h[1];
    continue;
  }
  const m = line.match(/^\|\s*(OC-\d+)\s*(✅|◐)?\s*\|([^|]*)\|([^|]*)\|([^|]*)\|([^|]*)\|/);
  if (m) {
    tasks.push({
      id: m[1],
      status: m[2] === '✅' ? 'done' : m[2] === '◐' ? 'partial' : 'pending',
      title: m[3].trim(),
      size: m[4].trim(),
      pri: m[5].trim(),
      deps: m[6].trim(),
      epic,
    });
  }
}

/* ------------------------------------------------------- bằng chứng trong code */
// Mỗi task đã ✅ phải trỏ được tới code thật. Thêm entry khi task đổi trạng thái.
const EVIDENCE = {
  'OC-101': [['internal/chain/chain.go', 'type Source interface']],
  'OC-102': [['internal/chain/rpc.go', 'func (c *rpcClient) call']],
  'OC-103': [['internal/chain/evm.go', 'parseEVMBlock']],
  'OC-104': [['internal/chain/btc.go', 'parseBTCBlock']],
  'OC-105': [['internal/chain/btc.go', '/mempool']],
  'OC-110': [['internal/chain/replay.go', 'NewReplayETH']],
  'OC-201': [['internal/labels/labels.go', 'func (s *Set) Resolve']],
  'OC-202': [['internal/labels/seed.json', '"confidence"']],
  'OC-301': [['internal/analytics/analytics.go', 'func percentile']],
  'OC-302': [['internal/chain/btc.go', 'adjustedVolume']],
  'OC-303': [['internal/analytics/analytics.go', '1.4826']],
  'OC-304': [
    ['internal/analytics/analytics.go', 'func (t *Tracker) Flows'],
    ['internal/server/server.go', 'handleOnchainFlow'],
  ],
  'OC-306': [['internal/analytics/analytics.go', 'percentile(st.amountList(), 0.99)']],
  'OC-307': [
    ['internal/stablecoin/stablecoin.go', 'applyLlama'],
    ['internal/server/server.go', '/api/onchain/stablecoins'],
  ],
  'OC-401': [['internal/server/server.go', 'chain.stats']],
  'OC-402': [['internal/server/server.go', 'whale.tx']],
  'OC-403': [
    ['internal/server/server.go', 'handleOnchainHealth'],
    ['internal/server/server.go', 'handleOnchainWhales'],
  ],
  'OC-404': [['internal/server/server.go', 'handleOnchainHealth']],
  'OC-501': [['internal/stablecoin/stablecoin.go', 'maxSamples']],
  'OC-601': [['web/src/App.tsx', 'OnchainPanel']],
  'OC-602': [['web/src/components/OnchainPanel.tsx', 'tx/s']],
  'OC-603': [['web/src/components/OnchainPanel.tsx', 'Ví cá mập']],
  'OC-605': [['web/src/components/OnchainPanel.tsx', 'Stablecoin']],
  'OC-606': [['web/src/components/OnchainPanel.tsx', 'đang học baseline']],
  'OC-607': [['web/src/App.tsx', "selectSymbol(sym + 'USDT')"]],
  'OC-609': [['web/src/components/ChartPanel.tsx', 'ind-toggles']],
  'OC-604': [['web/src/components/OnchainPanel.tsx', 'Netflow']],
  'OC-305': [
    ['web/src/runtime.ts', 'liveCvd'],
    ['web/src/components/TradeTape.tsx', 'CVD'],
  ],
  'OC-701': [['internal/chain/testdata/eth_block.json', null], ['internal/chain/testdata/btc_block.json', null]],
  'OC-702': [['internal/chain/parse_test.go', 'TestParseEVMBlockFixture']],
  'OC-703': [['internal/analytics/analytics_test.go', 'TestNetFlowDirection']],
  'OC-801': [['Makefile', 'dev-chain:']],
  'OC-802': [['Makefile', 'dev-chain-replay:']],
  'OC-803': [['README.md', '## Nguồn dữ liệu']],
  'OC-806': [['scripts/check-backlog.mjs', 'check-backlog']],
  'OC-901': [['web/src/components/MarketBreadth.tsx', 'market-breadth']],
  'OC-902': [['web/src/components/OrderBook.tsx', 'imbalance']],
  'OC-903': [['web/src/components/TickerWall.tsx', 'screener']],
  'OC-904': [['web/src/App.tsx', 'URLSearchParams']],
  'OC-905': [['web/src/components/OnchainPanel.tsx', 'whale-detail']],
  'OC-906': [['internal/reserve/reserve.go', 'func (t *Tracker) Snapshot']],
  'OC-907': [['web/src/components/OnchainPanel.tsx', 'depeg']],
  'OC-908': [['web/src/components/OnchainPanel.tsx', 'oc-compare']],
  'OC-909': [['web/src/lib/watchlist.ts', 'liveboard-watchlist']],
  'OC-910': [['web/src/components/CommandPalette.tsx', 'command-palette']],
  'OC-911': [['web/src/components/ChartPanel.tsx', 'compare']],
  'OC-912': [['web/src/App.tsx', 'tvMode']],
  'OC-913': [['web/public/manifest.webmanifest', null]],
  'OC-914': [['web/src/lib/alerts.ts', 'liveboard-alerts']],
  'OC-915': [['web/src/components/AlertsPanel.tsx', 'lý do']],
  'OC-916': [['internal/analytics/analytics.go', 'RuleStats']],
  'OC-917': [['docs/spike-results.md', 'funding']],
  'OC-918': [['internal/chain/btc.go', 'dormant']],
  'OC-919': [['internal/perp/perp.go', 'func (t *Tracker) Snapshot']],
  'OC-1001': [['docs/spike-results.md', 'OC-1001']],
  'OC-1002': [['internal/vnstock/vnstock.go', 'func (t *Tracker) Board()']],
  'OC-1003': [['web/src/components/VnPanel.tsx', 'vn-board']],
  'OC-1004': [['web/src/components/VnChart.tsx', 'vn-chart']],
  'OC-1005': [['web/src/components/VnPanel.tsx', 'vn-foreign-flow']],
  'OC-1006': [['web/src/components/VnPanel.tsx', 'vn-sectors']],
  'OC-1010': [['internal/vnstock/profile.go', 'ParseQuoteSnapshot']],
  'OC-1011': [['internal/vnstock/profile.go', 'ParseFinancials']],
  'OC-920': [['internal/btcmetrics/btcmetrics.go', 'func (t *Tracker) Current()']],
  'OC-502': [['internal/storage/storage.go', 'CREATE TABLE IF NOT EXISTS indicator']],
  'OC-503': [['internal/server/server.go', '/api/onchain/btc-metrics/history']],
  'OC-807': [['web/src/lib/theme.ts', 'liveboard-theme']],
  'OC-922': [['web/src/lib/dca.ts', 'liveboard-dca']],
  'OC-923': [['web/src/lib/backtest.ts', 'runBacktest']],
  'OC-924': [['internal/btcmetrics/puell.go', 'miners-revenue']],
};

const fileCache = new Map();
function readRel(p) {
  if (!fileCache.has(p)) {
    const abs = join(root, p);
    fileCache.set(p, existsSync(abs) ? readFileSync(abs, 'utf8') : null);
  }
  return fileCache.get(p);
}

function evidenceOk(id) {
  const checks = EVIDENCE[id];
  if (!checks) return null; // chưa khai báo bằng chứng
  return checks.every(([file, needle]) => {
    const body = readRel(file);
    return body !== null && (needle === null || body.includes(needle));
  });
}

/* ------------------------------------------------------------------ tổng hợp */

const ids = new Set(tasks.map((t) => t.id));
const duplicates = tasks.filter((t, i) => tasks.findIndex((x) => x.id === t.id) !== i).map((t) => t.id);

const depUnknown = [];
for (const t of tasks) {
  for (const d of t.deps.split(/[,\s]+/).filter(Boolean)) {
    const depId = /^\d{3}$/.test(d) ? `OC-${d}` : d;
    if (/^OC-\d+$/.test(depId) && !ids.has(depId)) depUnknown.push(`${t.id} -> ${depId}`);
  }
}

function summarize(list) {
  const s = { total: list.length, done: 0, partial: 0, pending: 0 };
  for (const t of list) s[t.status]++;
  s.pct = s.total ? Math.round(((s.done + s.partial * 0.5) / s.total) * 100) : 0;
  return s;
}

const scoped = epicFilter ? tasks.filter((t) => t.epic === epicFilter.toUpperCase()) : tasks;
const summary = summarize(scoped);
const open = scoped.filter((t) => t.status !== 'done');

const problems = [];
const suggestions = [];
if (args.has('--verify')) {
  for (const t of tasks) {
    const ok = evidenceOk(t.id);
    if (t.status === 'done' && ok === false) problems.push(`${t.id}: đã đánh ✅ nhưng không tìm thấy bằng chứng trong code`);
    if (t.status === 'done' && ok === null) problems.push(`${t.id}: đã đánh ✅ nhưng chưa khai báo bằng chứng trong script này`);
    if (t.status !== 'done' && ok === true) suggestions.push(`${t.id}: đã có bằng chứng trong code — cân nhắc đánh ✅`);
  }
}

/* -------------------------------------------------------------------- output */

if (args.has('--json')) {
  console.log(JSON.stringify({
    summary,
    duplicates,
    depUnknown,
    problems,
    suggestions,
    tasks: scoped,
    open,
  }, null, 2));
  process.exit(args.has('--verify') && (problems.length || duplicates.length) ? 1 : 0);
}

if (args.has('--next')) {
  const label = epicFilter ? `epic ${epicFilter.toUpperCase()}` : 'toàn backlog';
  if (!open.length) {
    console.log(`Không còn task mở trong ${label}.`);
  } else {
    console.log(`Task tiếp theo (${label}, còn ${open.length} task chưa ✅):`);
    for (const t of open.slice(0, 5)) {
      console.log(`  ${t.id} [${t.status === 'partial' ? '◐ một phần' : 'chưa làm'}] ${t.title} (${t.epic}, ${t.size}, P${t.pri.replace(/^P/, '')}${t.deps ? `, phụ thuộc ${t.deps}` : ''})`);
    }
  }
  process.exit(0);
}

const icon = { done: '✅', partial: '◐ ', pending: '⬜' };
console.log(`Backlog: ${summary.total} task — ✅ ${summary.done} · ◐ ${summary.partial} · ⬜ ${summary.pending} · tiến độ ~${summary.pct}%`);
console.log('');

const epics = [...new Set(scoped.map((t) => t.epic))];
for (const e of epics) {
  const inEpic = scoped.filter((t) => t.epic === e);
  const s = summarize(inEpic);
  console.log(`${e}: ${s.done}/${s.total} ✅ (${s.partial} một phần, ${s.pending} chưa làm)`);
  for (const t of inEpic.filter((x) => x.status !== 'done')) {
    console.log(`  ${icon[t.status]} ${t.id} ${t.title}`);
  }
}

if (duplicates.length) console.log(`\n⚠ Trùng ID: ${[...new Set(duplicates)].join(', ')}`);
if (depUnknown.length) console.log(`⚠ Phụ thuộc không tồn tại: ${depUnknown.join('; ')}`);
if (args.has('--verify')) {
  if (suggestions.length) console.log(`\nGợi ý đối chiếu code:\n${suggestions.map((x) => '  ' + x).join('\n')}`);
  if (problems.length) {
    console.log(`\nVẤN ĐỀ:\n${problems.map((x) => '  ' + x).join('\n')}`);
  } else {
    console.log('\nVerify: mọi task ✅ đều có bằng chứng trong code.');
  }
}

process.exit(args.has('--verify') && (problems.length || duplicates.length) ? 1 : 0);
