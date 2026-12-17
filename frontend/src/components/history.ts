import { esc, fmtTime } from './ui';
const runKey = (r: any) =>
  String(
    r.html_url ??
      r.id ??
      r.number ??
      JSON.stringify([r.name, r.branch, r.created_at || r.createdAt || r.start_time])
  );
const runState = (r: any) => String(r.conclusion || r.status || r.state || r.result || '').toLowerCase();
const queued = (r: any) => ['queued', 'pending', 'waiting', 'requested', '排队中', '等待中'].includes(runState(r));
const running = (r: any) =>
  queued(r) || ['in_progress', 'running', 'building', 'executing', '运行中', '构建中'].includes(runState(r));
const stateNames = new Map(
  Object.entries({
    healthy: '健康',
    degraded: '异常',
    unknown: '证据不足',
    recovered: '已恢复',
    success: '成功',
    succeeded: '成功',
    failure: '失败',
    failed: '失败',
    error: '错误',
    timed_out: '超时',
    cancelled: '已取消',
    canceled: '已取消',
    skipped: '已跳过',
    queued: '排队中',
    pending: '等待中',
    waiting: '等待中',
    requested: '已提交',
    in_progress: '运行中',
    running: '运行中',
    building: '构建中',
    executing: '执行中',
    completed: '已完成',
  })
);
const stateText = (state: string) => stateNames.get(String(state).toLowerCase()) || state || '未知';
function historyTable(label: string, rows: string, emptyText: string) {
  if (!rows) return '<p class="historyEmpty">' + esc(emptyText) + '</p>';
  return (
    '<table class="historyTable"><thead><tr><th scope="col">' +
    esc(label) +
    '</th><th scope="col">状态</th><th scope="col">开始时间</th><th scope="col">操作</th></tr></thead><tbody>' +
    rows +
    '</tbody></table>'
  );
}
function historyRow(title: string, meta: string, state: string, started: string, actions: string, duration = '') {
  const style =
    /^(queued|pending|waiting|requested|in_progress|running|building|executing|运行中|排队中|构建中|等待中|执行中|待核对|待授权|待人工确认)$/i.test(
      state
    )
      ? 'run'
      : /失败|异常|告警|部分完成|failure|failed|error|timed_out/i.test(state)
      ? 'err'
      : /^(success|succeeded|成功|正常|健康|已验证|通过)$/i.test(state)
      ? ''
      : 'muted';
  const stamp = started ? fmtTime(String(started)) : '—';
  return (
    '<tr><th scope="row"><b title="' +
    esc(title) +
    '">' +
    esc(title) +
    '</b>' +
    (meta ? '<small title="' + esc(meta) + '">' + esc(meta) + '</small>' : '') +
    '</th><td><span class="pill ' +
    style +
    '">' +
    esc(stateText(state)) +
    '</span></td><td><time>' +
    esc(stamp) +
    '</time>' +
    (duration ? '<small>' + esc(duration) + '</small>' : '') +
    '</td><td><div class="actions">' +
    actions +
    '</div></td></tr>'
  );
}
function runRow(r: any, title: string, actions: string) {
  const created = r.created_at || r.createdAt || r.start_time;
  const end = running(r) ? Date.now() : Date.parse(r.updated_at || r.finished_at);
  const elapsed = end - Date.parse(created),
    seconds = Math.floor(elapsed / 1000);
  const duration =
    seconds >= 60
      ? Math.floor(seconds / 60) + '分' + (seconds % 60) + '秒'
      : seconds >= 1
      ? seconds + '秒'
      : elapsed >= 0
      ? elapsed + ' 毫秒'
      : '';
  const meta = [
    r.queue_id ? '队列 #' + r.queue_id : '',
    r.head_branch || r.branch || r.ref,
    r.actor?.login || r.author,
    String(r.head_sha || r.sha || '').slice(0, 8),
  ]
    .filter(Boolean)
    .join(' · ');
  return historyRow(title, meta, runState(r), created, actions, duration);
}

export { runKey, runState, queued, running, stateText, historyTable, historyRow, runRow };
