import { test, expect } from 'bun:test';
import { scopedClient, StaleViewError } from '../src/api/view_scope';
function deferred<T>() {
  let resolve!: (v: T) => void, reject!: (e: unknown) => void;
  const promise = new Promise<T>((a, b) => {
    resolve = a;
    reject = b;
  });
  return { promise, resolve, reject };
}
test('old project response cannot overwrite new project, even after switching back', async () => {
  let identity = '1:A',
    display = '';
  const a = deferred<string>(),
    b = deferred<string>();
  const api = scopedClient(
    { load: (project: string) => (project === 'A' ? a.promise : b.promise) },
    () => identity
  );
  const old = api.load('A').then((v) => {
    display = v;
  });
  await Promise.resolve();
  identity = '2:B';
  const current = api.load('B').then((v) => {
    display = v;
  });
  await Promise.resolve();
  b.resolve('B content');
  await current;
  expect(display).toBe('B content');
  identity = '3:A';
  a.resolve('old A');
  await expect(old).rejects.toBeInstanceOf(StaleViewError);
  expect(display).toBe('B content');
});
test('stale errors and replaced-dialog results are discarded', async () => {
  let identity = 'page:dialog1';
  const pending = deferred<string>();
  const api = scopedClient({ load: () => pending.promise }, () => identity);
  const result = api.load();
  await Promise.resolve();
  identity = 'page:dialog2';
  pending.reject(new Error('old server error'));
  await expect(result).rejects.toBeInstanceOf(StaleViewError);
});
test('queued stale mutation is not submitted; already submitted mutation keeps captured target', async () => {
  let identity = 'A';
  const calls: string[] = [];
  const pending = deferred<string>();
  const api = scopedClient(
    {
      save: (path: string) => {
        calls.push(path);
        return pending.promise;
      },
    },
    () => identity
  );
  const stale = api.save('A');
  identity = 'B';
  await expect(stale).rejects.toBeInstanceOf(StaleViewError);
  expect(calls).toEqual([]);
  const submitted = api.save('B');
  await Promise.resolve();
  identity = 'C';
  pending.resolve('saved');
  await expect(submitted).rejects.toBeInstanceOf(StaleViewError);
  expect(calls).toEqual(['B']);
});
