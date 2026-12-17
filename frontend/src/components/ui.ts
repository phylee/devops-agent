const el = <T extends HTMLElement = HTMLElement>(id: string) => document.getElementById(id) as T;
const esc = (v: unknown) =>
  String(v ?? '').replace(
    /[&<>"']/g,
    (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]!)
  );
const val = (id: string) => el<HTMLInputElement>(id).value;
const checked = (id: string) => el<HTMLInputElement>(id).checked;
const field = (label: string, id: string, value = '', type = 'text') =>
  `<label for="${id}">${label}</label><input id="${id}" type="${type}" value="${esc(
    value
  )}" autocapitalize="off" autocorrect="off">`;
const area = (label: string, id: string, value = '', rows = 4) =>
  `<label for="${id}">${label}</label><textarea id="${id}" rows="${rows}" autocapitalize="off" autocorrect="off">${esc(
    value
  )}</textarea>`;
const check = (label: string, id: string, on = false) =>
  `<label class="tick"><input id="${id}" type="checkbox" ${on ? 'checked' : ''}>${label}</label>`;
// secret 是凭据输入框：默认掩码显示，右侧按钮切换明文。值保存在本地 config/tokens.json。
const secret = (label: string, id: string, value = '') =>
  `<label for="${id}">${label}</label><div class="fieldRow"><input id="${id}" type="password" value="${esc(
    value
  )}" autocomplete="off" autocapitalize="off" autocorrect="off" spellcheck="false"><button type="button" class="reveal" data-reveal="${id}">显示</button></div>`;
// picker 用隐藏 input 保存值，按钮展开页内选项列表。原生 <select> 依赖系统弹层，
// 在 WKWebView 里可能点开就消失，所以下拉统一改成页内列表。
const picker = (id: string, opts: any[], value: any = '', attrs = '') =>
  `<div class="picker"><input type="hidden" id="${id}" value="${esc(
    value
  )}" ${attrs}><button type="button" class="pickerButton" id="${id}_btn" aria-haspopup="listbox" aria-expanded="false"></button><div class="pickerList" role="listbox" hidden>${opts
    .map(
      (o) =>
        `<button type="button" role="option" class="pickerOption" data-value="${esc(o[0])}">${esc(o[1])}</button>`
    )
    .join('')}</div></div>`;
function syncPicker(box: HTMLElement) {
  const input = box.querySelector<HTMLInputElement>('input')!,
    button = box.querySelector<HTMLButtonElement>('.pickerButton')!;
  let label = '';
  box.querySelectorAll<HTMLButtonElement>('.pickerOption').forEach((o) => {
    const on = o.dataset.value === input.value;
    o.setAttribute('aria-selected', String(on));
    if (on) label = o.textContent || '';
  });
  button.textContent = label || '（未选择）';
}
// closePickers 收起所有展开的列表；点击落在某个 picker 内部时跳过它。
function closePickers(inside?: Element | null) {
  document.querySelectorAll<HTMLElement>('.pickerList:not([hidden])').forEach((list) => {
    if (inside && list.parentElement?.contains(inside)) return;
    list.hidden = true;
    list.parentElement?.querySelector('.pickerButton')?.setAttribute('aria-expanded', 'false');
  });
}
// hydratePickers 给新插入的 picker 接上点击和键盘行为。
function hydratePickers(root: ParentNode) {
  root.querySelectorAll<HTMLElement>('.picker').forEach((box) => {
    if (box.dataset.ready) return;
    box.dataset.ready = '1';
    const input = box.querySelector<HTMLInputElement>('input')!,
      button = box.querySelector<HTMLButtonElement>('.pickerButton')!,
      list = box.querySelector<HTMLElement>('.pickerList')!;
    const open = (on: boolean) => {
      list.hidden = !on;
      button.setAttribute('aria-expanded', String(on));
    };
    button.onclick = () => {
      const show = list.hidden;
      closePickers();
      open(show);
    };
    button.onkeydown = (ev) => {
      if (ev.key === 'ArrowDown' || ev.key === 'ArrowUp') {
        ev.preventDefault();
        closePickers();
        open(true);
        (
          list.querySelector<HTMLElement>('[aria-selected=true]') ||
          list.querySelector<HTMLElement>('.pickerOption')
        )?.focus();
      }
    };
    list.onkeydown = (ev) => {
      if (ev.key === 'Escape') {
        ev.preventDefault();
        open(false);
        button.focus();
      } else if (ev.key === 'ArrowDown' || ev.key === 'ArrowUp') {
        ev.preventDefault();
        const items = [...list.querySelectorAll<HTMLElement>('.pickerOption')];
        const i = items.indexOf(document.activeElement as HTMLElement);
        items[Math.max(0, Math.min(items.length - 1, i + (ev.key === 'ArrowDown' ? 1 : -1)))]?.focus();
      }
    };
    list.onclick = (ev) => {
      const o = (ev.target as Element).closest<HTMLButtonElement>('.pickerOption');
      if (!o) return;
      input.value = o.dataset.value || '';
      syncPicker(box);
      open(false);
      button.focus();
      input.dispatchEvent(new Event('change', { bubbles: true }));
    };
    syncPicker(box);
  });
}
const pre = (v: string) => `<pre>${esc(v)}</pre>`;
const fmtTime = (v: string) => {
  if (!v) return '';
  const d = new Date(String(v).replace(/\.(\d{3})\d+/, '.$1'));
  if (isNaN(d.getTime())) return String(v);
  const pad = (n: number) => String(n).padStart(2, '0');
  return (
    d.getFullYear() +
    '-' +
    pad(d.getMonth() + 1) +
    '-' +
    pad(d.getDate()) +
    ' ' +
    pad(d.getHours()) +
    ':' +
    pad(d.getMinutes()) +
    ':' +
    pad(d.getSeconds())
  );
};
function header(title: string, tools = '', subtitle = '') {
  return `<div class="top"><div class="heading"><h1>${esc(title)}</h1>${
    subtitle ? '<p class="subtitle">' + esc(subtitle) + '</p>' : ''
  }</div><div class="actions">${tools}</div></div>`;
}
function empty(title: string, text: string, btn = '') {
  return `<div class="empty"><h2>${title}</h2><p>${text}</p>${btn}</div>`;
}

export {
  el,
  esc,
  val,
  checked,
  field,
  area,
  check,
  secret,
  picker,
  syncPicker,
  closePickers,
  hydratePickers,
  pre,
  fmtTime,
  header,
  empty,
};
