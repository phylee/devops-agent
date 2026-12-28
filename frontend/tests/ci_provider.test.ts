import { test, expect } from 'bun:test';
import vm from 'node:vm';
import { bundleApp } from './test_bundle';
const tick = () => new Promise((r) => setTimeout(r, 0));

// 选中 Jenkins 后表单只保留 Jenkins 字段，保存时提交的平台是 jenkins。
test('CI connection switches to Jenkins and saves the Jenkins fields', async () => {
  const nodes = new Map<string, any>();
  const node = (id: string) => {
    if (!nodes.has(id))
      nodes.set(id, {
        innerHTML: '',
        value: '',
        style: {},
        hidden: false,
        open: false,
        scrollHeight: 100,
        scrollTop: 0,
        clientHeight: 100,
        dataset: {},
        classList: { add() {}, remove() {}, toggle() {} },
        addEventListener() {},
        setAttribute() {},
        querySelectorAll: () => [],
        focus() {},
        dispatchEvent() {},
        showModal() {
          this.open = true;
        },
        close() {
          this.open = false;
        },
      });
    return nodes.get(id);
  };
  const document = {
    getElementById: (id: string) => node(id),
    querySelectorAll: () => [],
    querySelector: () => null,
    addEventListener() {},
  };
  let saved: any = null;
  const triggered: any[] = [];
  const platform: any = { Repository: '', GitHubToken: '', CI: {}, Environments: [] };
  const api = {
    Models: async () => [{ ID: 'm1', Name: 'one', Model: 'one' }],
    ACPAgents: async () => ({ Agents: [] }),
    Settings: async () => ({ ModelID: 'm1' }),
    Project: async (path: string) => ({ Path: path }),
    Platform: async () => platform,
    BuildRuns: async () => [],
    Releases: async () => [],
    TaskSummaries: async () => ({ Items: [], HasMore: false }),
    TriggerBuild: async (...args: any[]) => {
      triggered.push(args);
      return '';
    },
    SaveCI: async (_path: string, p: any) => {
      saved = p;
    },
  };
  const storage = new Map([
    ['projects', '["A"]'],
    ['activeProject', 'A'],
  ]);
  const timers = new Map<number, Function>();
  const context: any = {
    document,
    window: { go: { main: { App: api } }, runtime: { EventsOn() {} } },
    localStorage: {
      getItem: (k: string) => storage.get(k) || null,
      setItem: (k: string, v: string) => storage.set(k, v),
      removeItem: (k: string) => storage.delete(k),
    },
    setTimeout: (fn: Function, ms: number) => {
      if (ms === 4000) return -1;
      if (ms < 2000) return setTimeout(fn as any, ms);
      timers.set(ms, fn);
      return ms;
    },
    clearTimeout: (id: any) => {
      if (!timers.delete(id)) clearTimeout(id);
    },
    requestAnimationFrame: (fn: () => void) => fn(),
    Event: class {},
    console,
  };
  const source = await bundleApp();
  vm.runInNewContext(source, context);
  await tick();
  await tick();
  const h = context.harness;
  node('ciProvider').value = 'github'; // 渲染出的隐藏 input 带有初始平台
  await h.platformSettings(platform);
  expect(node('ciProvider').value).toBe('github');
  expect(node('jenkinsCI').hidden).toBe(true);
  expect(node('repoCI').hidden).toBe(false);
  node('ciProvider').value = 'jenkins';
  node('ciProvider').onchange();
  expect(node('jenkinsCI').hidden).toBe(false);
  expect(node('repoCI').hidden).toBe(true);
  node('jenkinsUrl').value = 'https://ci.example.com/jenkins';
  node('jenkinsJob').value = 'team/app';
  node('jenkinsMultibranch').checked = false;
  let checkedDraft: any;
  (api as any).TestCI = async (draft: any) => {
    checkedDraft = draft;
    return 'Job 可读';
  };
  await h.actions.get([...h.actions.keys()].at(-2)!)();
  expect(checkedDraft.CI.Job).toBe('team/app');
  expect(node('probeResult').textContent).toBe('Job 可读');
  expect(saved).toBeNull();
  expect(triggered).toHaveLength(0);
  await h.actions.get([...h.actions.keys()].pop()!)();
  expect(saved.Repository).toBe('');
  expect(saved.GitHubToken).toBe('');
  expect(saved.CI.Provider).toBe('jenkins');
  expect(saved.CI.Workflow).toBe('');
  expect(saved.CI.URL).toBe('https://ci.example.com/jenkins');
  expect(saved.CI.Job).toBe('team/app');
  expect(saved.CI.Multibranch).toBe(false);
  platform.Repository = 'team/app';
  platform.CI = { Provider: 'github', Workflow: 'build.yml' };
  await h.openPage(0, 'build');
  expect(node('view').innerHTML).toContain('构建历史');
  expect(node('view').innerHTML).not.toContain('查询已有构建');
  expect(node('view').innerHTML).not.toContain('最近构建');
  expect(node('view').innerHTML).not.toContain('buildRef');
  h.triggerBuildDialog('A', platform.CI);
  node('buildRef').value = 'feature/login';
  const submit = h.actions.get([...h.actions.keys()].pop()!);
  await Promise.all([submit(), submit()]);
  expect(triggered).toEqual([['A', 'feature/login', {}]]);
  // 触发后只提示成功并关闭弹窗，不再给出“打开 CI 平台”入口；构建历史在关闭后刷新。
  expect(node('notice').textContent).toContain('feature/login 已提交');
  expect(node('dialogBody').innerHTML).not.toContain('打开 CI 平台');
  expect(node('dialog').open).toBe(false);
  expect(timers.has(2200)).toBe(true);
  await timers.get(2200)!();
  expect(node('buildRuns').innerHTML).toContain('暂无构建记录');
  const run = { id: 1, head_branch: 'feature/login', status: 'queued', conclusion: '' };
  (api as any).BuildRuns = async () => [{ ...run }];
  await timers.get(5000)!();
  expect(node('buildRuns').innerHTML).toContain('排队中');
  run.status = 'in_progress';
  await timers.get(5000)!();
  Object.assign(run, { created_at: '2026-12-09T16:38:27.299Z', updated_at: '2026-12-09T16:38:27.447Z' });
  run.conclusion = 'success';
  await timers.get(10000)!();
  expect(node('buildRuns').innerHTML).toContain('148 毫秒');
  expect(timers.size).toBe(0);
  expect(node('notice').textContent).toContain('成功');
  run.conclusion = '';
  await h.openPage(0, 'build');
  expect(timers.has(10000)).toBe(true);
  await h.openPage(0, 'deploy');
  expect(timers.size).toBe(0);

  platform.CI = { Provider: 'jenkins', Job: 'app', URL: 'https://ci.example' };
  let history: any[] = [];
  (api as any).BuildRuns = async () => history.map((r) => ({ ...r }));
  const checked: number[] = [];
  (api as any).JenkinsQueue = async (_path: string, id: number) => {
    checked.push(id);
    return { State: id === 78 ? 'cancelled' : id === 79 ? 'missing' : 'queued' };
  };
  (api as any).TriggerBuild = async () => platform.CI.URL + '/queue/item/77/';
  await h.openPage(0, 'build');
  h.triggerBuildDialog('A', platform.CI);
  node('buildRef').value = 'main';
  await h.actions.get([...h.actions.keys()].pop()!)();
  expect(node('buildRuns').innerHTML).toContain('队列 #77');
  h.trackJenkins('main', 'https://ci.example/queue/item/78/');
  history = [{ id: 201, queue_id: 76, head_branch: 'main', status: 'completed', conclusion: 'success' }];
  await timers.get(2200)!();
  expect(checked).toEqual([77, 78]);
  expect(node('notice').textContent).toContain('队列 #78 已取消');
  expect(node('buildRuns').innerHTML).toContain('排队中');
  await h.openPage(0, 'deploy');
  expect(timers.size).toBe(0);

  history.unshift({ id: 202, queue_id: 77, head_branch: 'main', status: 'completed', conclusion: 'success' });
  await h.openPage(0, 'build');
  expect(node('notice').textContent).toContain('队列 #77 → 构建 #202');
  expect(checked).toEqual([77, 78]);
  expect(timers.size).toBe(0);
  h.trackJenkins('main', 'https://ci.example/queue/item/79/');
  await timers.get(2200)!();
  expect(node('buildRuns').innerHTML).toContain('队列记录已过期');
  history.unshift({ id: 203, queue_id: 79, head_branch: 'main', status: 'completed', conclusion: 'failure' });
  await timers.get(5000)!();
  expect(node('notice').textContent).toContain('队列 #79 → 构建 #203 · 失败');
  expect(timers.size).toBe(0);
  h.trackJenkins('main', 'https://ci.example/queue/item/80/');
  (api as any).BuildRuns = async () => {
    throw Error('history offline');
  };
  (api as any).JenkinsQueue = async () => ({
    State: 'in_progress',
    Number: 204,
    Run: { id: 204, queue_id: 80, status: 'in_progress' },
  });
  await timers.get(2200)!();
  expect(node('buildRuns').innerHTML).toContain('#204');
  expect(timers.has(10000)).toBe(true);
  (api as any).JenkinsQueue = async (_path: string, id: number, _branch: string, num: number) => {
    expect(id).toBe(80);
    expect(num).toBe(204);
    return {
      State: 'completed',
      Number: 204,
      Run: { id: 204, queue_id: 80, status: 'completed', conclusion: 'success' },
    };
  };
  await timers.get(10000)!();
  expect(node('notice').textContent).toContain('队列 #80 → 构建 #204 · 成功');
  expect(timers.size).toBe(0);
  (api as any).Pipelines = async () => [
    {
      ID: 'p1',
      Revision: 'v1',
      Name: '发布',
      Kind: 'http',
      HTTP: { TriggerURL: 'https://example.org/start', HistoryURL: 'https://example.org/list' },
    },
    {
      ID: 'p2',
      Revision: 'v2',
      Name: '通知',
      Kind: 'http',
      HTTP: { WebhookOnly: true, TriggerURL: 'https://example.org/hook' },
    },
  ];
  (api as any).PipelineRuns = async (...args: string[]) => {
    expect(args).toEqual(['A', 'p1', 'v1']);
    return [{ id: 12, status: 'running', name: 'demo' }];
  };
  await h.openPage(0, 'pipeline');
  expect(node('pipelineRuns').innerHTML).toContain('demo');
  expect(timers.has(10000)).toBe(true);
  node('activePipeline').value = 'p2';
  node('activePipeline').onchange();
  await new Promise((resolve) => setTimeout(resolve, 0));
  expect(node('view').innerHTML).toContain('仅触发模式');
  expect(timers.size).toBe(0);
  await h.openPage(0, 'deploy');
  expect(timers.size).toBe(0);

  // Walk the actual button handlers. No build or deployment may start on preview.
  const buildURL = 'https://ci.example.com/jenkins/job/team/job/app/7/';
  const calls: any[] = [];
  let success = false;
  platform.CI = saved.CI;
  platform.Environments = [{ Name: 'prod', Namespace: 'default' }];
  Object.assign(api, {
    InspectCI: async () => ({
      Run: { html_url: buildURL, head_branch: 'feature/login', conclusion: success ? 'success' : 'failure' },
    }),
    BuildLogs: async () => [{ Name: 'console', Text: 'failure details' }],
    Create: async (r: any) => {
      calls.push(r);
      return 'task';
    },
    TaskView: async () => ({
      ID: 'task',
      Project: 'A',
      BuildSource: calls[0].BuildSource,
      Status: '就绪',
      Messages: [],
    }),
    PrepareRelease: async (...args: any[]) => {
      calls.push(args);
      return { ID: 'r', Kind: '发布', Environment: 'prod', SourceRun: buildURL };
    },
    ApproveRelease: async (id: string) => calls.push(id),
  });
  const click = async (label: string, container = 'dialogBody') => {
    const html = node(container).innerHTML;
    const match = [...html.matchAll(/data-act="(\d+)"[^>]*>([^<]+)<\/button>/g)].find((m) => m[2] === label);
    expect(match).toBeDefined();
    await h.actions.get(match![1])();
  };
  await h.inspectBuild(buildURL);
  await click('创建修复任务');
  expect(node('dialogBody').innerHTML).toContain('failure details');
  node('buildEvidence').value = 'edited';
  await click('带入新对话');
  expect(calls).toHaveLength(0);
  await h.sendTask();
  expect(calls[0].BuildEvidence).toBe('edited');
  expect(calls[0].BuildSource.URL).toBe(buildURL);
  const count = triggered.length;
  await click('重新构建', 'view');
  expect(node('dialogBody').innerHTML).toContain('value="feature/login"');
  expect(triggered).toHaveLength(count);
  success = true;
  await h.inspectBuild(buildURL);
  await click('选择部署环境');
  await click('prod');
  expect(node('dialogBody').innerHTML).toContain('value="' + buildURL + '"');
  node('kind').value = '发布';
  node('source').value = buildURL;
  await click('预览部署');
  expect(calls.slice(1)).toEqual([['A', 'prod', '发布', buildURL, '']]);
  await click('确认执行发布');
  expect(calls[2]).toBe('r');
  expect(node('dialogBody').innerHTML).toContain('核对集群状态');
});
