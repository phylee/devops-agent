import { agentName } from './agents';
import { button, confirmAction } from '../../components/dialog';
import { api } from '../../api/client';
import { esc, header } from '../../components/ui';
import { session } from '../../state/view';

import { statusClass, statusLabel, firstUser, firstLine, when } from './render';

import { render } from '../../state/navigation';

function chatHeader() {
  return header(
    '任务工作台',
    button(
      '新对话',
      () => {
        session.newChat = true;
        session.activeChat = '';
        session.showChats = false;
        session.archivedChats = false;
        session.taskOffset = 0;
        return render();
      },
      'primary',
      '',
      'plus'
    ) +
      button(
        '会话历史',
        () => {
          session.showChats = true;
          session.newChat = false;
          session.archivedChats = false;
          session.taskOffset = 0;
          return render();
        },
        '',
        '',
        'history'
      )
  );
}
function chatItem(t: any) {
  const first = firstUser(t) || '未命名会话';
  const preview = t.Status === '运行中' ? 'Agent 正在处理…' : t.Problem || t.Preview || '等待回复';
  return (
    '<button class="chatItem" data-chat="' +
    t.ID +
    '"><span class="chatMain"><span class="chatHead"><b>' +
    esc(firstLine(first, 64)) +
    '</b><span class="pill ' +
    statusClass(t.Status) +
    '">' +
    esc(statusLabel(t.Status)) +
    '</span></span><span class="chatPreview">' +
    esc(firstLine(preview, 110)) +
    '</span><span class="chatMeta">' +
    agentName(t.AgentID) + ' · ' +
    esc(when(t.Updated)) +
    ' · ' +
    t.MessageCount +
    ' 条消息</span></span><span class="chatChevron">›</span></button>'
  );
}
function taskListControls(taskHasMore: boolean) {
  return (
    '<div class="actions">' +
    button(session.archivedChats ? '查看活跃会话' : '查看归档', () => {
      session.archivedChats = !session.archivedChats;
      session.taskOffset = 0;
      session.activeChat = '';
      session.showChats = true;
      session.newChat = false;
      return render();
    }) +
    (session.taskOffset
      ? button('上一页', () => {
          session.taskOffset = Math.max(0, session.taskOffset - 30);
          return render();
        })
      : '') +
    (taskHasMore
      ? button('下一页', () => {
          session.taskOffset += 30;
          return render();
        })
      : '') +
    '</div>' +
    (session.archivedChats ? '<small>归档超过 30 天的会话会在应用启动时清理，待恢复会话除外。</small>' : '')
  );
}
function taskActions(t: any) {
  const path = t.Project,
    id = t.ID;
  return (
    button(t.ArchivedAt ? '恢复会话' : '归档', async () => {
      await api().ArchiveTask(path, id, !t.ArchivedAt);
      session.activeChat = '';
      session.showChats = true;
      await render();
    }) +
    button('删除会话', () =>
      confirmAction('删除会话', '永久删除该会话及执行记录，不会删除项目文件。', async () => {
        await api().DeleteTask(path, id);
        session.activeChat = '';
        session.showChats = true;
      })
    )
  );
}
export { chatHeader, chatItem, taskActions, taskListControls };
