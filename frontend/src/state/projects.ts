import { render } from './navigation';
import { report } from '../components/dialog';
import { api } from '../api/client';
import { StaleViewError } from '../api/view_scope';
import { session } from './view';
import { el, esc } from '../components/ui';
import { projectNav, icon } from '../components/appearance';

type Repo = { path: string; project?: any; error?: string };
let repos: Repo[] = [],
  active = '',
  expanded = new Set<string>();
function storedRepos(): string[] {
  const raw = localStorage.getItem('projects');
  if (raw) {
    try {
      const v = JSON.parse(raw);
      if (Array.isArray(v)) return v.filter((x) => typeof x === 'string');
    } catch {}
  }
  const legacy = localStorage.getItem('project');
  return legacy ? [legacy] : [];
}
function saveRepos() {
  localStorage.setItem('projects', JSON.stringify(repos.map((r) => r.path)));
  if (active) localStorage.setItem('activeProject', active);
  else localStorage.removeItem('activeProject');
}
function storedExpanded(): string[] {
  const raw = localStorage.getItem('expandedProjects');
  if (!raw) return [];
  try {
    const v = JSON.parse(raw);
    return Array.isArray(v) ? v.filter((x) => typeof x === 'string') : [];
  } catch {
    return [];
  }
}
function saveExpanded() {
  localStorage.setItem('expandedProjects', JSON.stringify([...expanded]));
}
function toggleProject(i: number) {
  const r = repos[i];
  if (!r) return;
  if (expanded.has(r.path)) expanded.delete(r.path);
  else expanded.add(r.path);
  saveExpanded();
  render().catch(report);
}
async function resolveRepos() {
  repos = storedRepos().map((path) => ({ path }));
  await Promise.all(
    repos.map(async (r) => {
      try {
        r.project = await api().Project(r.path);
      } catch (e) {
        if (e instanceof StaleViewError) return;
        r.error = String(e);
      }
    })
  );
  const saved = localStorage.getItem('activeProject') || '';
  active = (repos.find((r) => r.path === saved && r.project) || repos.find((r) => r.project))?.path || '';
  session.project = repos.find((r) => r.path === active)?.project || null;
  const savedExpanded = localStorage.getItem('expandedProjects');
  expanded = new Set(storedExpanded().filter((p) => repos.some((r) => r.path === p)));
  if (savedExpanded === null && active) expanded.add(active);
  saveRepos();
  saveExpanded();
}
function renderRepos() {
  el('projectList').innerHTML = repos
    .map((r, i) => {
      const on = r.path === active,
        open = expanded.has(r.path);
      const nav = projectNav(i);
      return (
        '<div class="repo' +
        (on ? ' active' : '') +
        (open ? ' open' : '') +
        '"><div class="repoHead"><button class="caret" data-toggle="' +
        i +
        '" aria-expanded="' +
        open +
        '" aria-label="' +
        (open ? '收起' : '展开') +
        '" title="' +
        (open ? '收起' : '展开') +
        '">' +
        (open ? '▾' : '▸') +
        '</button><button class="project" data-proj="' +
        i +
        '" title="' +
        esc(r.path) +
        '">' +
        (r.project ? icon('folder') + esc(r.path.split('/').pop()) : '⚠　' + esc(r.path.split('/').pop())) +
        '</button><button class="remove" data-remove="' +
        i +
        '" title="从列表移除" aria-label="从列表移除">×</button></div>' +
        (open ? nav : '') +
        '</div>'
      );
    })
    .join('');
}
async function pick() {
  const p = await api().PickDirectory('添加项目');
  if (!p) return;
  const proj = await api().Project(p);
  const existing = repos.find((r) => r.path === proj.Path);
  if (existing) {
    existing.project = proj;
    existing.error = undefined;
  } else repos.push({ path: proj.Path, project: proj });
  active = proj.Path;
  session.project = proj;
  session.activeChat = '';
  session.newChat = false;
  session.showChats = false;
  expanded.add(proj.Path);
  saveRepos();
  saveExpanded();
  await render();
}
async function openProject(i: number) {
  session.viewEpoch++;
  el('view').innerHTML = '<p>正在读取…</p>';
  session.taskOffset = 0;
  session.archivedChats = false;
  const r = repos[i];
  if (!r) return;
  if (!r.project) {
    try {
      r.project = await api().Project(r.path);
      r.error = undefined;
    } catch (e) {
      if (e instanceof StaleViewError) return;
      r.error = String(e);
    }
  }
  if (!r.project) {
    report(r.error || '无法打开仓库');
    await render();
    return;
  }
  // 点击已展开的活动项目名 = 折叠；其他情况选中并展开。
  if (active === r.path && expanded.has(r.path)) {
    expanded.delete(r.path);
    saveExpanded();
    await render();
    return;
  }
  if (active !== r.path) {
    active = r.path;
    session.activeChat = '';
    session.newChat = false;
    session.showChats = false;
  }
  session.project = r.project;
  expanded.add(r.path);
  saveRepos();
  saveExpanded();
  await render();
}
async function openPage(i: number, p: string) {
  session.viewEpoch++;
  el('view').innerHTML = '<p>正在读取…</p>';
  session.taskOffset = 0;
  session.archivedChats = false;
  const r = repos[i];
  if (!r) return;
  if (!r.project) {
    try {
      r.project = await api().Project(r.path);
      r.error = undefined;
    } catch (e) {
      if (e instanceof StaleViewError) return;
      r.error = String(e);
    }
  }
  if (!r.project) {
    report(r.error || '无法打开仓库');
    return;
  }
  if (active !== r.path) {
    active = r.path;
    session.project = r.project;
    session.activeChat = '';
    session.newChat = false;
    session.showChats = false;
  }
  expanded.add(r.path);
  session.page = p;
  saveRepos();
  saveExpanded();
  await render();
}
async function removeProject(i: number) {
  const r = repos[i];
  if (!r) return;
  repos.splice(i, 1);
  expanded.delete(r.path);
  if (active === r.path) {
    active = '';
    session.project = null;
    session.activeChat = '';
    session.newChat = false;
    session.showChats = false;
    const next = repos.find((x) => x.project);
    if (next && next.project) {
      active = next.path;
      session.project = next.project;
      expanded.add(next.path);
    }
  }
  saveRepos();
  saveExpanded();
  await render();
}

export { removeProject, toggleProject, pick, openPage, openProject, renderRepos, repos, active, resolveRepos };
