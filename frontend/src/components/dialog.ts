import { icon } from './appearance';
import { viewIdentity, session } from '../state/view';
import { esc, el, hydratePickers } from './ui';
import { StaleViewError } from '../api/view_scope';
import { dialog } from '../api/client';
import { render } from '../state/navigation';

let actions = new Map<string, () => unknown>(),
  serial = 0;
function button(label: string, fn: () => unknown, cls = '', id = '', symbol?: Parameters<typeof icon>[0]) {
  const k = String(++serial);
  const stamp = viewIdentity();
  actions.set(k, () => {
    if (viewIdentity() !== stamp) return;
    return fn();
  });
  return `<button class="${cls}" data-act="${k}"${id ? ' id="' + id + '"' : ''}>${symbol ? icon(symbol) : ''}${esc(
    label
  )}</button>`;
}
type NoticeTone = 'success' | 'error' | 'info' | 'warn';
let noticeTimer: ReturnType<typeof setTimeout>;
function dismissNotice() {
  clearTimeout(noticeTimer);
  el('notice').hidden = true;
}
function notifyUser(message: string, tone: NoticeTone = 'info') {
  const node = el('notice');
  clearTimeout(noticeTimer);
  node.dataset.tone = tone;
  node.textContent = message;
  node.hidden = false;
  if (tone === 'success' || tone === 'info') noticeTimer = setTimeout(dismissNotice, 4000);
}
function report(e: unknown) {
  if (e instanceof StaleViewError) return;
  if (!dialog().open) {
    notifyUser(String(e), 'error');
    return;
  }
  const box = el('dialogError');
  box.textContent = String(e);
  box.hidden = false;
  box.scrollIntoView({ block: 'nearest' });
}
let draftVersion = 0;
function invalidateProbe() {
  draftVersion++;
  const result = el('probeResult');
  if (result) result.hidden = true;
}
function probeButton(test: () => Promise<string>, label = '测试连接') {
  return button(label, async () => {
    const version = ++draftVersion,
      result = el('probeResult');
    result.hidden = false;
    result.dataset.tone = 'info';
    result.textContent = '正在只读检查…';
    try {
      const message = await test();
      if (version !== draftVersion) return;
      result.dataset.tone = 'success';
      result.textContent = message;
    } catch (e) {
      if (e instanceof StaleViewError || version !== draftVersion) return;
      result.dataset.tone = 'error';
      result.textContent = String(e);
    }
  });
}
const probeResult = '<p id="probeResult" role="status" hidden></p>';
function modal(title: string, html: string) {
  draftVersion++;
  session.dialogEpoch++;
  const d = dialog();
  d.classList.remove('wide');
  el('dialogBody').innerHTML = '<h2>' + esc(title) + '</h2><p id="dialogError" role="alert" hidden></p>' + html;
  hydratePickers(el('dialogBody'));
  if (!d.open) d.showModal();
}
document.addEventListener('input', (ev) => {
  if ((ev.target as Element).closest('#dialogBody')) invalidateProbe();
});
async function done(message = '') {
  session.dialogEpoch++;
  dialog().close();
  if (message) notifyUser(message, 'success');
  await render();
}
function pruneActions() {
  const live = new Set(
    Array.from(document.querySelectorAll<HTMLButtonElement>('button[data-act]'), (b) => b.dataset.act)
  );
  for (const key of actions.keys()) if (!live.has(key)) actions.delete(key);
}
function confirmAction(title: string, text: string, fn: () => Promise<unknown>) {
  modal(
    title,
    '<p>' +
      esc(text) +
      '</p>' +
      button(
        '确认',
        async () => {
          await fn();
          await done();
        },
        'danger'
      )
  );
}

export {
  report,
  dismissNotice,
  actions,
  button,
  modal,
  confirmAction,
  notifyUser,
  done,
  pruneActions,
  probeButton,
  probeResult,
  invalidateProbe,
};
