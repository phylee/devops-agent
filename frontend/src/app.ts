import { initAppearance } from './components/appearance';
import { report, dismissNotice, actions, button } from './components/dialog';
import { imeComposing, pollTimer, tasksPage, pendingRefresh, taskChanged } from './pages/chat/index';
import { closePickers, el, header, empty } from './components/ui';
import { dialog } from './api/client';
import {
  removeProject,
  toggleProject,
  pick,
  openPage,
  openProject,
  renderRepos,
  repos,
  active,
  resolveRepos,
} from './state/projects';
import { session } from './state/view';
import { resetHistory } from './state/polling';
import { buildPage, inspectBuild, showBuildLogs } from './pages/build/index';
import { deployPage } from './pages/deploy/index';
import { pipelinePage } from './pages/pipeline/index';
import { opsPage } from './pages/observe/index';
import { settings } from './pages/settings/index';
import { skillPage } from './pages/skills/index';
import { serverPage } from './pages/mcp/index';
import { installNavigation } from './state/navigation';

installNavigation({ render, inspectBuild, showBuildLogs });
initAppearance();
async function toggleFullscreen() {
  const rt = (window as any).runtime;
  try {
    if (rt?.WindowFullscreen) {
      if (rt.WindowIsFullscreen && (await rt.WindowIsFullscreen())) rt.WindowUnfullscreen?.();
      else rt.WindowFullscreen?.();
      return;
    }
    if (document.fullscreenElement) await document.exitFullscreen();
    else await document.documentElement.requestFullscreen();
  } catch (e) {
    report('当前窗口不支持全屏');
  }
}
document.addEventListener('keydown', (ev) => {
  if (ev.key === 'F11' || (ev.metaKey && ev.ctrlKey && ev.key.toLowerCase() === 'f')) {
    ev.preventDefault();
    if (!imeComposing) toggleFullscreen().catch(report);
  }
});
document.addEventListener('click', async (ev) => {
  if ((ev.target as Element).id === 'dismissNotice') {
    dismissNotice();
    return;
  }
  closePickers(ev.target as Element);
  const reveal = (ev.target as Element).closest<HTMLButtonElement>('button[data-reveal]');
  if (reveal) {
    const input = el<HTMLInputElement>(reveal.dataset.reveal!);
    const show = input.type === 'password';
    input.type = show ? 'text' : 'password';
    reveal.textContent = show ? '隐藏' : '显示';
    return;
  }
  const b = (ev.target as Element).closest<HTMLButtonElement>(
    'button[data-act],button[data-page],button[data-proj],button[data-remove],button[data-chat],button[data-toggle],#addProject'
  );
  if (!b) return;
  try {
    if (b.dataset.page || b.dataset.proj !== undefined) dismissNotice();
    if (dialog().open && el('dialogError')) el('dialogError').hidden = true;
    b.disabled = true;
    if (b.dataset.remove !== undefined) await removeProject(Number(b.dataset.remove));
    else if (b.dataset.toggle !== undefined) toggleProject(Number(b.dataset.toggle));
    else if (b.dataset.chat !== undefined) {
      session.activeChat = b.dataset.chat;
      session.newChat = false;
      session.showChats = false;
      await render();
    } else if (b.id === 'addProject') await pick();
    else if (b.dataset.page !== undefined && b.dataset.proj !== undefined)
      await openPage(Number(b.dataset.proj), b.dataset.page);
    else if (b.dataset.proj !== undefined) await openProject(Number(b.dataset.proj));
    else if (b.dataset.page) {
      session.page = b.dataset.page;
      await render();
    } else await actions.get(b.dataset.act!)?.();
  } catch (e) {
    report(e);
  } finally {
    b.disabled = false;
  }
});
async function render() {
  resetHistory();
  clearTimeout(pollTimer);
  session.viewEpoch++;
  if (!dialog().open) actions.clear();
  const view = el('view');
  view.innerHTML = '<p>正在读取…</p>';
  renderRepos();
  document.querySelectorAll('[data-page]').forEach((n) => {
    const node = n as HTMLElement;
    const owner = node.dataset.proj;
    const ownerActive = owner === undefined || repos[Number(owner)]?.path === active;
    node.classList.toggle('active', node.dataset.page === session.page && ownerActive);
  });
  const needsProject: Record<string, string> = {
    tasks: '任务工作台',
    build: '构建',
    deploy: '部署',
    pipeline: '流水线',
    ops: '运维',
  };
  if (!session.project && needsProject[session.page]) {
    const hint =
      session.page === 'tasks'
        ? '选择项目后，可与 Agent 连续对话并直接修改本地文件。'
        : '选择项目后可使用构建、部署和运维功能。';
    view.innerHTML =
      header(needsProject[session.page]) + empty('尚未选择项目目录', hint, button('添加项目', pick, 'primary'));
    return;
  }
  await pages[session.page]?.();
}
const pages: Record<string, () => Promise<void>> = {
  tasks: tasksPage,
  build: buildPage,
  deploy: deployPage,
  pipeline: pipelinePage,
  ops: opsPage,
  skills: skillPage,
  servers: serverPage,
  settings,
};
async function start() {
  dialog().addEventListener('cancel', () => {
    session.dialogEpoch++;
  });
  dialog().addEventListener('close', () => {
    if (pendingRefresh && !dialog().open) taskChanged();
  });
  window.runtime?.EventsOn('task:changed', taskChanged);
  await resolveRepos();
  await render();
}
start().catch(report);
