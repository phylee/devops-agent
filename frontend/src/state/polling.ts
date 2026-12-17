import {
  runRow,
  historyTable,
  historyRow,
  runKey,
  running,
  stateText,
  runState,
  queued,
} from '../components/history';
import { button, modal, pruneActions, notifyUser } from '../components/dialog';
import { inspectBuild, showBuildLogs } from './navigation';
import { pre, el, esc } from '../components/ui';
import { session, viewIdentity } from './view';
import { StaleViewError, scopedClient } from '../api/view_scope';
import { type Pipeline } from '../types/pipeline';
import { backend } from '../api/client';

function selectPipeline(value: Pipeline | undefined) {
  currentPipeline = value;
}
function selectJob(path: string, ci: any) {
  const key = queueKey(path, ci);
  queues = queuesByJob.get(key) || new Map();
  queuesByJob.set(key, queues);
}

function buildRows(rows: any[]) {
  const body = rows
    .map((r) => {
      const ref = r.html_url || String(r.id),
        name = r.display_title || r.name;
      const title = '#' + r.id + (name && name !== '#' + r.id ? ' · ' + name : '');
      return runRow(r, title, button('结果', () => inspectBuild(ref)) + button('日志', () => showBuildLogs(ref)));
    })
    .join('');
  return historyTable('构建 / 分支', queueRows() + body, '暂无构建记录');
}
function pipelineRows(rows: any[]) {
  return historyTable(
    '流水线 / 分支',
    queueRows() +
      rows
        .map((r, i) => {
          const number = '#' + (r.id ?? r.number ?? i + 1),
            name = r.display_title || r.name || r.title || r.display_name;
          const title = name === number ? number : (name || '流水线') + ' ' + number;
          return runRow(
            r,
            title,
            button('查看详情', () => modal(title, pre(JSON.stringify(r, null, 2))))
          );
        })
        .join(''),
    '暂无流水线记录'
  );
}
let historyTimer: ReturnType<typeof setTimeout>,
  historySeq = 0,
  historyRows: any[] = [];
type JenkinsWatch = { id: number; branch: string; number: number; state: string; failedSince?: number };
const queuesByJob = new Map<string, Map<number, JenkinsWatch>>();
let queues = new Map<number, JenkinsWatch>();
function queueKey(path: string, ci: any) {
  return JSON.stringify([path, ci.URL, ci.Job, !!ci.Multibranch]);
}
function queueRows() {
  return [...queues.values()]
    .reverse()
    .filter((q) => q.state !== 'running')
    .map((q) => historyRow('队列 #' + q.id + (q.number ? ' → 构建 #' + q.number : ''), q.branch, q.state, '', ''))
    .join('');
}
function trackJenkins(branch: string, location: string, target = queues) {
  const id = Number(/\/queue\/item\/(\d+)\/?$/.exec((location || '').split(/[?#]/, 1)[0])?.[1]);
  if (Number.isSafeInteger(id) && id > 0) {
    target.set(id, { id, branch, number: 0, state: '排队中' });
    if (target !== queues) return id;
    const box = el(session.page === 'build' ? 'buildRuns' : 'pipelineRuns');
    box.innerHTML = session.page === 'build' ? buildRows(historyRows) : pipelineRows(historyRows);
    pruneActions();
  } else {
    if (target !== queues) return;
    notifyUser('Jenkins 已受理，但未返回有效队列 ID，无法精确跟踪。请核对构建历史。', 'warn');
  }
  clearTimeout(historyTimer);
  historySeq++;
  historyTimer = setTimeout(loadBuildRuns, 2200);
  return id;
}

// A fast build may already be in history before its queue item is read.
// Check queue_id first and never infer a Jenkins match from a branch name.
async function reconcileQueues(client: any, path: string, rows: any[], seq: number) {
  const matches = await Promise.all(
    [...queues.values()].map(async (q) => {
      const exact = rows.find((r) => r.queue_id === q.id);
      if (exact) return { q, item: { Run: exact, State: exact.status } };
      try {
        const item = currentPipeline
          ? await client.PipelineQueue(
              path,
              currentPipeline.ID,
              currentPipeline.Revision,
              q.id,
              q.branch,
              q.number
            )
          : await client.JenkinsQueue(path, q.id, q.branch, q.number);
        return { q, item };
      } catch (e) {
        if (e instanceof StaleViewError) throw e;
        return { q, item: { State: 'error', error: String(e) } };
      }
    })
  );
  if (seq !== historySeq) throw new StaleViewError();
  const notices: string[] = [];
  for (const { q, item } of matches) {
    const r = item.Run;
    if (r) {
      if (!rows.some((row) => row.queue_id === q.id)) {
        const idx = rows.findIndex((row) => runKey(row) === runKey(r));
        if (idx < 0) rows.push(r);
        else rows[idx] = r;
      }
      q.failedSince = undefined;
      q.number = r.id;
      q.state = 'running';
      if (!running(r)) {
        queues.delete(q.id);
        notices.push('队列 #' + q.id + ' → 构建 #' + r.id + ' · ' + stateText(runState(r)));
      }
    } else if (item.State === 'cancelled') {
      queues.delete(q.id);
      notices.push('队列 #' + q.id + ' 已取消');
    } else if (item.State === 'queued') {
      q.failedSince = undefined;
      q.state = '排队中';
    } else {
      q.number = item.Number || q.number;
      q.state =
        item.State === 'starting'
          ? '等待构建记录'
          : item.State === 'missing'
          ? '队列记录已过期，正在核对历史'
          : '队列查询失败，正在重试';
      q.failedSince ??= Date.now();
      if (Date.now() - q.failedSince >= 120000) {
        queues.delete(q.id);
        notices.push('队列 #' + q.id + ' 无法确认，请手动核对历史。' + (item.error || ''));
      }
    }
  }
  if (matches.length) rows.sort((a, b) => Date.parse(b.created_at) - Date.parse(a.created_at) || b.id - a.id);
  return notices;
}
let pendingRun: { branch: string; known: Set<string>; until: number } | undefined;
function resetHistory() {
  clearTimeout(historyTimer);
  historySeq++;
  historyRows = [];
  pendingRun = undefined;
  currentPipeline = undefined;
  queues = new Map();
}
function trackSubmission(branch: string) {
  pendingRun = { branch, known: new Set(historyRows.map(runKey)), until: Date.now() + 120000 };
  clearTimeout(historyTimer);
  historySeq++;
  historyTimer = setTimeout(loadBuildRuns, 2200);
}
async function loadBuildRuns() {
  if (!session.project || !['build', 'pipeline'].includes(session.page)) return;
  clearTimeout(historyTimer);
  const path = session.project.Path,
    seq = ++historySeq,
    build = session.page === 'build',
    box = el(build ? 'buildRuns' : 'pipelineRuns');
  let delay = 0;
  try {
    const client = scopedClient(backend(), viewIdentity);
    const tracking = queues.size > 0;
    if (!build && (!currentPipeline || (currentPipeline.Kind === 'http' && currentPipeline.HTTP?.WebhookOnly)))
      return;
    let rows: any[],
      historyError = '';
    try {
      rows =
        (await (build
          ? client.BuildRuns(path)
          : client.PipelineRuns(path, currentPipeline!.ID, currentPipeline!.Revision))) || [];
    } catch (e) {
      if (!tracking || e instanceof StaleViewError) throw e;
      historyError = '历史列表暂时不可用，已单独查询队列。' + String(e);
      rows = historyRows.filter((r) => !queues.has(r.queue_id));
    }
    if (seq !== historySeq) return;
    const messages = tracking ? await reconcileQueues(client, path, rows, seq) : [];
    if (seq !== historySeq) return;
    const watch = pendingRun;
    const hit =
      watch &&
      rows.find(
        (r) =>
          !watch.known.has(runKey(r)) &&
          (!watch.branch ||
            !(r.head_branch || r.branch || r.ref) ||
            [r.head_branch, r.branch, r.ref].includes(watch.branch))
      );
    if (watch && !hit && Date.now() >= watch.until) {
      notifyUser('两分钟内未找到匹配记录，请手动刷新历史核对结果。', 'warn');
    }
    if (hit || (watch && Date.now() >= watch.until)) pendingRun = undefined;
    const finished = rows.find(
      (r) => !running(r) && historyRows.some((prev) => runKey(prev) === runKey(r) && running(prev))
    );
    if (!tracking && (finished || (hit && runState(hit) && !running(hit)))) {
      const r = finished || hit;
      messages.push(
        (build ? '构建' : '流水线') + ' #' + (r.id ?? r.number ?? r.name ?? '') + ' · ' + stateText(runState(r))
      );
    }
    if (messages.length) {
      const message = messages.join('，');
      notifyUser(
        message,
        /失败|错误|超时/i.test(message) ? 'error' : /已取消|无法确认/i.test(message) ? 'warn' : 'info'
      );
      if (document.hidden && typeof Notification !== 'undefined' && Notification.permission === 'granted') {
        try {
          new Notification('DevOps Agent', { body: message });
        } catch {}
      }
    }
    historyRows = rows;
    delay =
      pendingRun || [...queues.values()].some((q) => q.state !== 'running') || rows.some(queued)
        ? 5000
        : rows.some(running)
        ? 10000
        : 0;
    box.innerHTML =
      (historyError ? '<p class="danger">' + esc(historyError) + '</p>' : '') +
      (pendingRun ? '<small>等待新记录，正在自动刷新…</small>' : '') +
      (build ? buildRows(rows) : pipelineRows(rows));
    pruneActions();
  } catch (e) {
    if (seq !== historySeq || e instanceof StaleViewError) return;
    if (!historyRows.length) box.innerHTML = '<p class="danger">' + esc(e) + '</p>';
    else notifyUser('历史刷新失败，保留上次结果。' + String(e), 'error');
    if (queues.size || (pendingRun && Date.now() < pendingRun.until) || historyRows.some(running)) delay = 10000;
  }
  if (delay && seq === historySeq) historyTimer = setTimeout(loadBuildRuns, delay);
}
let currentPipeline: Pipeline | undefined;

export {
  resetHistory,
  historyRows,
  queues,
  trackJenkins,
  trackSubmission,
  loadBuildRuns,
  selectJob,
  selectPipeline,
};
