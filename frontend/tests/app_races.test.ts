import { test, expect } from 'bun:test';
import vm from 'node:vm';
import { bundleApp } from './test_bundle';
function deferred<T>() {
  let resolve!: (v: T) => void;
  const promise = new Promise<T>((r) => (resolve = r));
  return { promise, resolve };
}
const tick = () => new Promise((r) => setTimeout(r, 0));

test('actual page loaders, send and deployment preview discard old project work', async () => {
  let onTask: any, closed: any;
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
        addEventListener(event: string, fn: any) {
          if (event === 'close') closed = fn;
        },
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
    getElementById: (id: string) =>
      id === 'goal' && !node('view').innerHTML.includes('id="goal"') ? null : node(id),
    querySelectorAll: () => [],
    querySelector: () => null,
    addEventListener() {},
  };
  let slowTasks: ReturnType<typeof deferred<any>> | null = null,
    slowPlatform: ReturnType<typeof deferred<any>> | null = null;
  const created = deferred<string>(),
    createRequests: any[] = [];
  const api = {
    Models: async () => [
      { ID: 'm1', Name: 'one', Model: 'one' },
      { ID: 'm2', Model: 'two' },
    ],
    ACPAgents: async () => ({ Agents: [{ID:'codex',Name:'Codex'}, { ID:'claude', Name:'Claude Code' },{ ID:'deepseek', Name:'DeepSeek Harness' }] }),
    ACPInfo: async (id: string) => ({ Version: id + ' ACP' }),
    CodexInfo: async () => ({ Models: ['test-codex'], Account: 'chatgpt', Version: 'test' }),
    Settings: async () => ({ ModelID: 'm1' }),
    Project: async (path: string) => ({ Path: path }),
    TaskSummaries: (path: string) =>
      path === 'A' && slowTasks ? slowTasks.promise : Promise.resolve({ Items: [], HasMore: false }),
    Platform: (path: string) =>
      path === 'A' && slowPlatform
        ? slowPlatform.promise
        : Promise.resolve({ Repository: path, Environments: [] }),
    Releases: async () => [],
    Create: (r: any) => {
      createRequests.push(r);
      return created.promise;
    },
  };
  const storage = new Map([
    ['projects', '["A","B"]'],
    ['activeProject', 'A'],
  ]);
  const context: any = {
    document,
    window: {
      go: { main: { App: api } },
      runtime: {
        EventsOn(_: string, fn: any) {
          onTask = fn;
        },
      },
    },
    localStorage: {
      getItem: (k: string) => storage.get(k) || null,
      setItem: (k: string, v: string) => storage.set(k, v),
      removeItem: (k: string) => storage.delete(k),
    },
    setTimeout,
    clearTimeout,
    requestAnimationFrame: (fn: () => void) => fn(),
    Event: class {},
    console,
  };
  const source = await bundleApp();
  vm.runInNewContext(source, context);
  await tick();
  await tick();
  const h = context.harness;
  slowTasks = deferred();
  const stale = h.openPage(0, 'tasks').catch((e: any) => e);
  await tick();
  await h.openPage(1, 'deploy');
  expect(node('view').innerHTML).toContain('部署');
  slowTasks.resolve({ Items: [{ ID: 'old-task' }], HasMore: false });
  const error = await stale;
  expect(error.constructor.name).toBe('StaleViewError');
  expect(h.state().path).toBe('B');
  expect(node('view').innerHTML).toContain('部署');
  slowTasks = null;
  await h.openPage(0, 'tasks');
  node('goal').value = 'fix A';
  node('chatModel').value = 'm2';
  node('chatModel').onchange();
  h.toggleProject(0);
  await tick();
  expect(node('view').innerHTML).toContain('id="chatModel" value="m2"');
  node('goal').value = 'fix A';
  const sending = h.sendTask();
  await tick();
  await h.openPage(1, 'tasks');
  created.resolve('created-for-A');
  await sending;
  expect(createRequests[0].ModelID).toBe('m2');
  expect(createRequests[0].Project).toBe('A');
  expect(createRequests[0].AgentID).toBe('builtin');
  expect(node('view').innerHTML).toContain('DeepSeek Harness');
  node('chatAgent').value = 'claude';
  node('chatAgent').onchange();
  await tick();
  expect(node('agentStatus').innerHTML).toContain('claude ACP');
  expect(node('agentOptions').innerHTML).toContain('默认模型');
  node('chatAgent').value = 'codex';
  node('chatAgent').onchange();
  await tick();
  expect(node('agentOptions').innerHTML).toContain('test-codex');
  node('chatAgent').disabled = false;
  node('agentModel').value = 'test-codex';
  node('goal').value = 'fix B';
  const pending = deferred<string>();
  api.Create = (r: any) => { createRequests.push(r); return pending.promise; };
  const codexSend = h.sendTask();
  await tick();
  expect(createRequests[1].AgentID).toBe('codex');
  expect(createRequests[1].ModelID).toBe('test-codex');
  await h.openPage(0, 'deploy');
  pending.resolve('created-for-B');
  await codexSend;
  await h.openPage(1, 'tasks');
  expect(h.state()).toEqual({ path: 'B', activeChat: '' });
  await h.openPage(0, 'deploy');
  slowPlatform = deferred();
  const preview = h.releasePreview('prod').catch((e: any) => e);
  await tick();
  await h.openPage(1, 'tasks');
  slowPlatform.resolve({ Environments: [] });
  expect((await preview).constructor.name).toBe('StaleViewError');
  expect(node('dialog').open).toBe(false);
  let running = true,
    reads = 0;
  (api as any).TaskSummaries = async () => ({ Items: [{ ID: 'task1' }] });
  const replies: string[] = [];
  node('liveTail').insertAdjacentHTML = (position: string, html: string) => {
    expect(position).toBe('beforebegin');
    replies.push(html);
  };
  (api as any).TaskView = async () => {
    reads++;
    return {
      ID: 'task1',
      Project: 'B',
      Config: { ModelID: 'm1' },
      AgentID: 'codex',
      Status: running ? '运行中' : '就绪',
      LiveText: running ? '## 运行结果' : '',
      LiveSteps: running ? [{ Kind: '命令', Target: 'go test' }] : [],
      Messages: running ? [] : [{ Role: 'assistant', Text: '## 运行结果', StepsCount: 1 }],
    };
  };
  await h.openPage(1, 'tasks');
  expect(node('sendBtn').disabled).toBe(true);
  expect(node('view').innerHTML).toContain('<b>Codex</b>');
  expect(node('view').innerHTML).toContain('<h2>运行结果</h2>');
  // Keep the first read pending through another 120 ms refresh interval.
  const slowRead = deferred<void>();
  const nextRead = deferred<void>();
  const taskView = (api as any).TaskView;
  (api as any).TaskView = async () => {
    const snapshot = await taskView();
    const first = reads === 2;
    await (first ? slowRead : nextRead).promise;
    return { ...snapshot, LiveText: first ? 'partial' : 'latest' };
  };
  onTask('task1');
  await new Promise((r) => setTimeout(r, 160));
  onTask('task1');
  onTask('task1');
  await new Promise((r) => setTimeout(r, 160));
  expect(reads).toBe(2);
  slowRead.resolve();
  await tick();
  expect(node('liveTail').innerHTML).toContain('partial');
  await new Promise((r) => setTimeout(r, 160));
  expect(reads).toBe(3);
  nextRead.resolve();
  await tick();
  expect(node('liveTail').innerHTML).toContain('latest');
  (api as any).TaskView = taskView;
  node('dialog').open = true;
  running = false;
  onTask('task1');
  node('dialog').open = false;
  closed();
  await new Promise((r) => setTimeout(r, 180));
  expect(reads).toBe(4);
  expect(node('sendBtn').disabled).toBe(false);
  expect(replies).toHaveLength(1);
  expect(replies[0]).toContain('<h2>运行结果</h2>');
  expect(replies[0]).toContain('复制回复');
  expect(node('liveTail').innerHTML).toBe('');
  onTask('unrelated');
  await new Promise((r) => setTimeout(r, 160));
  expect(reads).toBe(4);
});
