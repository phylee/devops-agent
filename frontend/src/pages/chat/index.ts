import { external, enabled, registerAgents } from './agents';
import { createComposer, modelDrafts, imeComposing } from './composer';
import { changes, expandCommand, mentions } from './shortcuts';
import { chatHeader, chatItem, taskActions, taskListControls } from './history';
import { messageView } from './messages';
import { report, button, modal, pruneActions } from '../../components/dialog';
import { api, dialog, backend } from '../../api/client';
import { esc, pre, el, empty, hydratePickers } from '../../components/ui';
import { session, viewIdentity } from '../../state/view';

import { statusClass, statusLabel } from './render';
import { type BuildSource } from '../../utils/delivery';
import { inspectBuild, render } from '../../state/navigation';
import { rebuild } from '../build/index';

import { buildDrafts, chatDrafts, incidentDrafts } from './drafts';
import { StaleViewError } from '../../api/view_scope';

let currentTask: any = null,
  refreshTimer: any;
let refreshFlight: { view: string; result: Promise<void> } | undefined;

const { messageRows, threadMessages, loadOlder, liveTail, chatEmpty } = messageView(
  () => currentTask,
  refreshMsgs
);
let sending = false;
const { prepareComposer, composer, agentPicker, selectedModel, selectedAgent, updateModels, clearAgentDraft } = createComposer(sendTask);
let pendingRefresh = false,
  pollTimer: any;
function contextUsage(h: any) {
  return h?.Limit ? Math.min(100, Math.ceil((h.Used * 100) / h.Limit)) + '%' : '';
}
async function showContext(t: any, compact = false) {
  const h = await api().ChatContext(t.Project, t.ID, compact);
  const canCompact = !t.ArchivedAt && t.Status !== '运行中' && h.Through < h.Total;
  modal(
    '会话上下文',
    '<div class="row"><b>历史文本占用 ' +
      contextUsage(h) +
      '</b><small>' +
      h.Used.toLocaleString() +
      ' / ' +
      h.Limit.toLocaleString() +
      ' 字节</small></div>' +
      '<progress class="contextMeter" value="' +
      h.Used +
      '" max="' +
      h.Limit +
      '"></progress>' +
      '<p>已完成 ' +
      h.Total +
      ' 条消息，' +
      h.Through +
      ' 条已纳入摘要。只统计历史文本，不含系统提示、当前请求和工具输出。</p>' +
      (h.Summary ? '<h3>本地摘要</h3>' + pre(h.Summary) : '') +
      '<p>压缩会提取较早的目标、文件和结论，可能省略细节。原始消息仍可查看，无需调用模型。</p>' +
      (canCompact ? button('压缩上下文', () => showContext(t, true), 'primary') : '') +
      (compact ? '<p role="status">已更新上下文，下一轮对话生效。</p>' : '')
  );
}
function threadStatus(t: any) {
  const running = t.Status === '运行中',
    msgs = t.Messages || [],
    last = msgs[msgs.length - 1];
  const controls = external(t.AgentID) ? [] : [button(('上下文 ' + contextUsage(t.History)).trim(), () => showContext(t), 'quiet')];
  if(session.project.Git) controls.push(button('工作区变更',()=>changes(t.Project),'quiet'));
  if (t.BuildSource) {
    const source: BuildSource = t.BuildSource;
    controls.push(button('来源构建', () => inspectBuild(source.URL)));
    if (!running && !t.ArchivedAt) controls.push(button('重新构建', () => rebuild(source)));
  }
  if (running)
    controls.push(
      button('取消', async () => {
        await api().Cancel(t.ID);
        await refreshMsgs();
      })
    );
  else if (!t.ArchivedAt && enabled(t.AgentID) && last?.Role === 'user')
    controls.push(
      button('继续', async () => {
        await api().ResumeWithModel(t.ID, selectedModel());
        await refreshMsgs();
      })
    );
  else if (!external(t.AgentID) && !t.ArchivedAt && last?.Role === 'assistant')
    controls.push(
      button(
        '重新生成',
        async () => {
          await api().Regenerate(t.Project, t.ID, selectedModel(), (t.MessageOffset || 0) + msgs.length);
          await refreshMsgs();
          scrollThread();
        },
        'quiet'
      )
    );
  return (
    '<div class="runState"><span class="dot ' +
    statusClass(t.Status) +
    '"></span><span class="runLabel">' +
    esc(statusLabel(t.Status)) +
    '</span>' +
    (t.Skill ? '<span class="pill">Skill · ' + esc(t.Skill) + '</span>' : '') +
    '</div><div class="actions">' +
    controls.join('') +
    '</div>' +
    (t.Problem ? '<p class="danger">' + esc(t.Problem) + '</p>' : '')
  );
}
function scrollThread() {
  const box = el('chatThread');
  if (box) box.scrollTop = box.scrollHeight;
}
async function tasksPage() {
  const path = session.project.Path;
  const [result, models, defaults, registry] = await Promise.all([
    api().TaskSummaries(path, session.archivedChats, session.taskOffset),
    api().Models(),
    api().Settings(),
    api().ACPAgents(),
  ]);
  registerAgents(registry.Agents || [], registry.Default);
  const tasks: any[] = result.Items;

  if (!session.newChat && !session.showChats && !session.activeChat && tasks.length)
    session.activeChat = tasks[0].ID;
  const current =
    session.activeChat && !session.newChat && !session.showChats
      ? await api().TaskView(path, session.activeChat)
      : null;
  currentTask = current;
  const bindComposer = prepareComposer(path, models, current, defaults, registry.Revision);
  const view = el('view');
  if (!session.newChat && !session.showChats && current) {
    view.innerHTML =
      '<div class="chatPage">' +
      chatHeader() +
      '<div class="thread" id="chatThread">' +
      threadMessages(current) +
      '</div><div id="runBar" class="runBar">' +
      threadStatus(current) +
      '</div>' +
      (current.ArchivedAt || !enabled(current.AgentID)
        ? '<div class="composerBar">' + agentPicker(false, true) + '<p class="agentNote">' +
          (current.ArchivedAt ? '恢复归档后可继续对话。' : '此 Agent 已停用或删除，会话仅供查看。') + '</p></div>'
        : composer(current.Status === '运行中')) +
      '</div>';
  } else if (!session.newChat && (session.showChats || tasks.length)) {
    session.showChats = true;
    const body = tasks.length
      ? '<div class="chatList"><div class="listMeta">最近对话 · ' +
        tasks.length +
        '</div>' +
        tasks
          .map(
            (t) =>
              '<div class="historyEntry">' +
              chatItem(t) +
              '<div class="actions">' +
              taskActions(t) +
              '</div></div>'
          )
          .join('') +
        '</div>'
      : empty('还没有对话', '从一个目标开始，Agent 会直接读写本地文件并持续记住上下文。');
    view.innerHTML =
      '<div class="chatPage">' +
      chatHeader() +
      taskListControls(result.HasMore) +
      '<div class="thread list" id="chatThread">' +
      body +
      '</div></div>';
  } else {
    view.innerHTML =
      '<div class="chatPage">' +
      chatHeader() +
      '<div class="thread" id="chatThread">' +
      chatEmpty() +
      '</div>' +
      composer(false, true) +
      '</div>';
  }
  if (registry.Problem && el('goal')) el('goal').insertAdjacentHTML('beforebegin', '<small class="danger">' + esc(registry.Problem) + '</small>');
  hydratePickers(view);
  schedulePoll();
  bindComposer();
  const send = el<HTMLButtonElement>('sendBtn');
  if (send) send.disabled = !!current && current.Status === '运行中' && !session.newChat;
  if (!session.showChats) scrollThread();
  if (current) {
    const box = el('chatThread');
    box.onscroll = () => {
      if (box.scrollTop < 60) loadOlder().catch(report);
    };
  }
}
async function sendTask() {
  if (!session.project) {
    report('请先选择项目');
    return;
  }
  if (sending || (currentTask?.Status === '运行中' && !session.newChat)) return;
  const box = el<HTMLTextAreaElement>('goal');
  if (!box) return;
  const original=box.value;
  let goal = original.trim();
  if (!goal) {
    report('先描述要改什么');
    return;
  }
  if (el<HTMLInputElement>('chatAgent')?.disabled) return;
  const chosenAgent = selectedAgent();
  const command = expandCommand(goal);
  if (command.key==='diff'||command.key==='compact') {
    if(command.key==='diff') await changes(session.project.Path);
    else if(currentTask&&!external(chosenAgent)&&currentTask.Status!=='运行中') await showContext(currentTask,true);
    else throw '仅可压缩空闲的内置 Agent 会话';
    box.value=''; box.dispatchEvent(new Event('input')); return;
  }
  if(!external(chosenAgent))goal=command.goal;
  const files=external(chosenAgent)?[]:mentions(goal,session.project.Files||[]);
  const chosen = selectedModel();
  const mode = external(chosenAgent) ? '' : command.mode || el<HTMLInputElement>('chatMode')?.value || 'develop';
  const path = session.project.Path,
    id = session.activeChat,
    stamp = viewIdentity(),
    draftKey = path + '|' + (id || 'new'),
    incident = incidentDrafts.get(path) || '';
  if(command.mode && !external(chosenAgent)) {
    const input=el<HTMLInputElement>('chatMode');
    if(input){input.value=mode;input.dispatchEvent(new Event('change'));el('chatMode_btn').textContent=mode==='read'?'只读':'计划';}
  }
  const build = buildDrafts.get(path);
  sending = true;
  box.value = '';
  box.style.height = '';
  chatDrafts.delete(draftKey);
  try {
    // The mutation belongs to the captured project/session even if navigation occurs.
    const created = id
      ? (await (mode ? backend().SendMode(id, goal, chosen, mode, files) : backend().SendWithModel(id, goal, chosen)), id)
      : await backend().Create({
          AgentID: chosenAgent, Mode: mode,
          ModelID: chosen,
          Project: path,
          Goal: goal,
          Files: files,
          Skill: '',
          IncludeChanges: false,
          IncidentID: incident,
          BuildSource: build?.source,
          BuildEvidence: build?.evidence || '',
        });
    if (!id && buildDrafts.get(path) === build) {
      buildDrafts.delete(path);
      incidentDrafts.delete(path);
      clearAgentDraft(path);
      modelDrafts.delete(draftKey);
      modelDrafts.delete(draftKey + '|' + chosenAgent);
    }
    if (id && viewIdentity() === stamp) {
      await refreshMsgs().catch(report);
      if (viewIdentity() === stamp) {
        scrollThread();
        box.focus();
      }
      return;
    }
    if (viewIdentity() !== stamp) return;
    session.activeChat = created;
    session.newChat = false;
    session.showChats = false;
    session.archivedChats = false;
    await render();
    el<HTMLTextAreaElement>('goal')?.focus();
  } catch (e) {
    if (!(e instanceof StaleViewError)) {
      chatDrafts.set(draftKey, original);
      if (viewIdentity() === stamp) {
        box.value = original;
        box.dispatchEvent(new Event('input'));
      }
    }
    throw e;
  } finally {
    sending = false;
  }
}
function schedulePoll() {
  clearTimeout(pollTimer);
  if (
    session.page === 'tasks' &&
    !session.showChats &&
    session.activeChat &&
    currentTask?.ID === session.activeChat &&
    currentTask?.Status === '运行中'
  ) {
    pollTimer = setTimeout(() => refreshMsgs().catch(report).finally(schedulePoll), 5000);
  }
}
function taskChanged(id?: string) {
  if (session.page !== 'tasks' || (!session.showChats && id && id !== session.activeChat)) return;
  pendingRefresh = true;
  if (dialog().open) return;
  // A steady stream of events must not postpone the refresh indefinitely.
  if (refreshTimer) return;
  refreshTimer = setTimeout(() => {
    refreshTimer = undefined;
    if (pendingRefresh) refreshMsgs().catch(report);
  }, 120);
}
async function refreshMsgs() {
  if (session.page !== 'tasks' || !session.project) return;
  if (dialog().open) {
    pendingRefresh = true;
    return;
  }
  pendingRefresh = false;
  const path = session.project.Path;
  if (session.showChats) {
    await render();
    return;
  }
  if (session.newChat || !session.activeChat) return;
  const view = viewIdentity() + '|' + session.dialogEpoch;
  if (refreshFlight?.view === view) {
    pendingRefresh = true;
    return refreshFlight.result;
  }
  const flight = { view, result: refreshTask(path, view) };
  refreshFlight = flight;
  try {
    await flight.result;
  } finally {
    if (refreshFlight === flight) {
      refreshFlight = undefined;
      // Apply the current snapshot before fetching changes that arrived in flight.
      if (pendingRefresh) taskChanged();
    }
  }
}
async function refreshTask(path: string, view: string) {
  let t;
  try {
    t = await api().TaskView(path, session.activeChat);
  } catch (e) {
    if (e instanceof StaleViewError && dialog().open) pendingRefresh = true;
    throw e;
  }
  if (view !== viewIdentity() + '|' + session.dialogEpoch) return;
  const previous = currentTask;
  if (t.AgentModels && JSON.stringify(t.AgentModels) !== JSON.stringify(previous?.AgentModels))
    updateModels(t.AgentModels);
  currentTask = t;
  schedulePoll();
  const box = el('chatThread');
  if (box) {
    const stick = box.scrollHeight - box.scrollTop - box.clientHeight < 100,
      top = box.scrollTop;
    const tail = el('liveTail');
    const count = (previous?.MessageOffset || 0) + (previous?.Messages?.length || 0);
    const start = t.MessageOffset || 0;
    if (!tail || count < start || count > start + t.Messages.length) {
      box.innerHTML = threadMessages(t);
    } else {
      if (count < start + t.Messages.length)
        tail.insertAdjacentHTML(
          'beforebegin',
          messageRows({ ...t, MessageOffset: count, Messages: t.Messages.slice(count - start) })
        );
      if (previous?.Status !== t.Status || previous?.LiveText !== t.LiveText || previous?.Approval?.ID !== t.Approval?.ID || JSON.stringify(previous?.LiveSteps) !== JSON.stringify(t.LiveSteps)) {
        const opened = Array.from(tail.querySelectorAll('details'), (d) => d.open);
        tail.innerHTML = liveTail(t);
        tail.querySelectorAll('details').forEach((d, i) => {
          if (i < opened.length) d.open = opened[i];
        });
      }
    }
    box.scrollTop = stick ? box.scrollHeight : top;
  }
  const bar = el('runBar');
  if (bar) bar.innerHTML = threadStatus(t);
  const sendBtn = el<HTMLButtonElement>('sendBtn');
  if (sendBtn) sendBtn.disabled = t.Status === '运行中';
  const goal = el<HTMLTextAreaElement>('goal');
  if (goal && !imeComposing)
    goal.placeholder = t.Status === '运行中' ? '等待本轮完成…' : '继续描述要改什么，例如：把分页默认值改成 20';
  pruneActions();
}

export { imeComposing, pollTimer, tasksPage, pendingRefresh, taskChanged, sendTask };
