import { session, viewIdentity } from '../../state/view';
import { api, dialog } from '../../api/client';
import { el } from '../../components/ui';
import { modal, button, report } from '../../components/dialog';
import { running } from '../../components/history';

import { historyRows } from '../../state/polling';

function showBuildLogs(input: string) {
  const path = session.project.Path,
    view = viewIdentity();
  let busy = false,
    timer: ReturnType<typeof setTimeout>;
  const active = () => historyRows.some((r) => (r.html_url || String(r.id)) === input && running(r));
  async function refresh() {
    if (busy || viewIdentity() !== view || session.dialogEpoch !== epoch || !dialog().open) return;
    clearTimeout(timer);
    busy = true;
    try {
      const logs = (await api().BuildLogs(path, input)) || [];
      const list = el('logRows');
      logs.forEach((log: any, i: number) => {
        let row = list.children[i] as HTMLDetailsElement;
        if (!row) {
          row = document.createElement('details');
          row.open = true;
          row.append(document.createElement('summary'), document.createElement('pre'));
          list.append(row);
        }
        const text = log.Problem || log.Text || '暂无日志，构建可能尚未开始';
        const title = row.querySelector('summary')!,
          pre = row.querySelector('pre')!;
        const stick = pre.scrollHeight - pre.scrollTop - pre.clientHeight < 60;
        if (title.textContent !== log.Name) {
          title.textContent = log.Name;
          pre.textContent = '';
        }
        const old = pre.textContent || '';
        if (text.startsWith(old)) {
          if (text.length > old.length) pre.append(text.slice(old.length));
        } else pre.textContent = text;
        if (stick) pre.scrollTop = pre.scrollHeight;
      });
      while (list.children.length > logs.length) list.lastElementChild!.remove();
      el('logHint').textContent = active() ? '构建进行中，每 10 秒刷新日志' : logs.length ? '' : '暂无日志';
      if (active()) timer = setTimeout(() => refresh().catch(report), 10000);
    } finally {
      busy = false;
    }
  }
  modal(
    '构建日志',
    '<div class="actions">' +
      button('刷新日志', refresh) +
      '<small id="logHint">正在读取…</small></div><div id="logRows"></div>'
  );
  const epoch = session.dialogEpoch;
  dialog().classList.add('wide');
  return refresh();
}
export { showBuildLogs };
