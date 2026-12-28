import { agentName } from './agents';
import { button, modal, notifyUser } from '../../components/dialog';
import { api, dialog } from '../../api/client';
import { esc, pre, el } from '../../components/ui';
import { session } from '../../state/view';
import { icon } from '../../components/appearance';
import { clock, stepsHtml, md } from './render';

export function messageView(getTask: () => any, refreshMsgs: () => Promise<void>) {
  function changeButtons(t: any, turn: number, paths: string[], undone: string[] = []) {
    if (!paths?.length) return '';
    return (
      '<div class="changed" id="changes-' +
      turn +
      '"><span class="changedLabel">改动 ' +
      paths.length +
      ' 个文件</span>' +
      paths
        .map((path) =>
          button(
            (undone?.includes(path) ? '已撤销 · ' : '') + path,
            () => showFileDiff(t, turn, path, paths, undone),
            'fileChip'
          )
        )
        .join('') +
      (!t.ArchivedAt && paths.some((p) => !undone?.includes(p))
        ? button('撤销本轮', () => confirmUndo(t, turn, '', paths, undone), 'quiet danger')
        : '') +
      '</div>'
    );
  }
  async function showFileDiff(t: any, turn: number, path: string, paths: string[], undone: string[]) {
    const diff = await api().FileDiff(t.Project, t.ID, turn, path);
    const lines = diff.Patch.split('\n')
      .map((line: string, i: number) => {
        const kind = line.startsWith('@@')
          ? 'hunk'
          : i < 2
          ? ''
          : line.startsWith('+')
          ? 'added'
          : line.startsWith('-')
          ? 'removed'
          : '';
        return '<span class="' + kind + '">' + esc(line) + '</span>';
      })
      .join('');
    const reason = diff.Undone ? '已撤销此文件的改动' : diff.Blocked;
    modal(
      diff.Kind + ' · ' + path,
      '<pre class="filePatch">' +
        lines +
        '</pre>' +
        (reason
          ? '<p>' + esc(reason) + '</p>'
          : t.ArchivedAt
          ? ''
          : button('撤销此文件', () => confirmUndo(t, turn, path, paths, undone), 'danger'))
    );
    dialog().classList.add('wide');
  }
  function confirmUndo(t: any, turn: number, path: string, paths: string[], undone: string[]) {
    const targets = path ? [path] : paths.filter((p) => !undone?.includes(p));
    modal(
      path ? '撤销此文件' : '撤销本轮改动',
      '<p>以下文件将恢复到本轮开始前的状态，本轮新建的文件将被删除。如果检测到后续改动，将停止撤销。不会撤销外部工具操作。</p>' +
        pre(targets.join('\n')) +
        '<div class="actions">' +
        button('取消', () => dialog().close()) +
        button(
          '确认撤销',
          async () => {
            await api().UndoFiles(t.Project, t.ID, turn, path);
            session.dialogEpoch++;
            dialog().close();
            const row = el('changes-' + turn);
            if (row) row.outerHTML = changeButtons(t, turn, paths, [...new Set([...(undone || []), ...targets])]);
            notifyUser('文件改动已撤销', 'success');
            await refreshMsgs();
          },
          'danger'
        ) +
        '</div>'
    );
  }
  function messageHtml(m: any, latest = false, task: any = null, index = 0) {
    const agent = m.Role !== 'user';
    const files =
      agent && m.Files?.length
        ? m.Recorded
          ? changeButtons(task, index, m.Files, m.Undone)
          : '<div class="changed">' +
            m.Files.map((path: string) => '<span class="fileChip">' + esc(path) + '</span>').join('') +
            '<small>未记录快照，无法自动撤销。可展开执行过程查看变更。</small></div>'
        : '';
    if (agent)
      return (
        '<div class="msgRow agent"><span class="avatar" aria-hidden="true">' +
        icon('terminal') +
        '</span><div class="agentBody"><div class="msgHead"><b>Agent</b>' +
        (m.Stats ? '<small>' + m.Stats.Requests + ' 次请求 · ' + m.Stats.Calls + ' 次工具 · ' + (m.Stats.Millis/1000).toFixed(1) + 's' + (m.Stats.Input || m.Stats.Output ? ' · Token 输入 ' + m.Stats.Input + ' / 输出 ' + m.Stats.Output : '') + '</small>' : '') +
        (m.Regenerated ? '<small>重新生成</small>' : '') +
        '<small>' +
        esc(clock(m.At)) +
        '</small></div>' +
        (m.StepsCount
          ? button('查看执行过程 · ' + m.StepsCount + ' 步', () => showMessageSteps(task.Project, task.ID, index))
          : stepsHtml(m.Steps, latest)) +
        '<div class="md">' +
        md(m.Text) +
        '</div>' +
        files +
        '</div></div>'
      );
    return (
      '<div class="msgRow user"><div class="msg user"><p>' +
      esc(m.Text) +
      '</p>' +
      files +
      '<div class="msgFoot"><small>' +
      esc(clock(m.At)) +
      '</small></div></div></div>'
    );
  }
  function chatEmpty() {
    return (
      '<div class="chatEmpty"><div class="emptyIcon">' +
      icon('terminal') +
      '</div><h2>开始新对话</h2><p class="mono">' +
      icon('folder') +
      esc(session.project.Path) +
      '</p></div>'
    );
  }
  function liveStepsHtml(steps: any[], running: boolean) {
    const label = running ? '正在执行' : '执行已停止';
    return (
      '<div class="msgRow agent"><span class="avatar" aria-hidden="true">' +
      icon('terminal') +
      '</span><div class="agentBody liveSteps"><div class="msgHead"><b>Agent</b><small>' +
      label +
      '</small></div>' +
      stepsHtml(steps, true, true, true) +
      (running ? '<div class="liveHint"><span class="dots"><i></i><i></i><i></i></span>正在处理…</div>' : '') +
      '</div></div>'
    );
  }
  function messageRows(t: any) {
    return (t.Messages || [])
      .map((m: any, i: number) => messageHtml(m, false, t, (t.MessageOffset || 0) + i))
      .join('');
  }
  function threadMessages(t: any) {
    const older = t.MessageOffset
      ? '<div id="older" data-before="' + t.MessageOffset + '">' + button('加载更早消息', loadOlder) + '</div>'
      : '';
    return older + messageRows(t) + '<div id="liveTail">' + liveTail(t) + '</div>';
  }
  async function loadOlder() {
    const task = getTask();
    if (!task) return;
    const box = el('chatThread'),
      marker = el('older');
    if (!marker?.dataset.before || marker.dataset.busy) return;
    marker.dataset.busy = '1';
    try {
      const older = await api().TaskMessages(task.Project, task.ID, Number(marker.dataset.before));
      const height = box.scrollHeight,
        top = box.scrollTop;
      marker.insertAdjacentHTML('afterend', messageRows(older));
      marker.dataset.before = String(older.MessageOffset || 0);
      if (!older.MessageOffset) marker.remove();
      box.scrollTop = top + box.scrollHeight - height;
    } finally {
      delete marker.dataset.busy;
    }
  }
  function liveTail(t: any) {
    const parts: string[] = [];
    if (t.Status !== '运行中' && t.PendingFiles?.length)
      parts.push(
        changeButtons(t, (t.MessageOffset || 0) + (t.Messages || []).length, t.PendingFiles, t.PendingUndone)
      );
    const live = t.LiveSteps || [];
    const plan = [...live].reverse().find(s => s.Kind==='plan' && s.Output);
    if (plan) parts.push('<pre class="agentNote">'+esc(plan.Output)+'</pre>');
    if (live.length) parts.push(liveStepsHtml(live, t.Status === '运行中'));
    if (t.LiveText) parts.push('<div class="msgRow agent"><div class="md">' + md(t.LiveText) + '</div></div>');
    if (t.Approval) {
      const decide = async (allow:boolean) => {
        await api().DecideApproval(t.Project,t.ID,t.Approval.ID,allow);
        await refreshMsgs();
      };
      parts.push('<section class="agentApproval"><b>' + agentName(t.AgentID) + ' 请求' + esc(t.Approval.Kind) +
        '</b><pre>' + esc(t.Approval.Detail) + '</pre><div class="actions">' +
        button('拒绝', () => decide(false)) + button('允许本次', () => decide(true),'primary') + '</div></section>');
    }
    if (t.Status === '运行中' && !live.length && !t.LiveText && !t.Approval)
      parts.push(
        '<div class="msgRow agent"><span class="avatar" aria-hidden="true">' +
          icon('terminal') +
          '</span><div class="typingLine"><span class="dots"><i></i><i></i><i></i></span><small>正在处理…</small></div></div>'
      );
    return parts.join('');
  }
  async function showMessageSteps(path: string, id: string, index: number) {
    const steps = await api().MessageSteps(path, id, index);
    modal('执行过程', stepsHtml(steps, true, true));
  }

  return { messageRows, threadMessages, loadOlder, liveTail, chatEmpty };
}
