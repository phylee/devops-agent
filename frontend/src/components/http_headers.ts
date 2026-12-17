import { el, esc } from './ui';

type HeaderMap = Record<string, string>;
type LegacyAuth = { Token?: string; Headers?: HeaderMap | string; Kind?: string; Elastic?: { Auth?: string } };

export function initialHeaders(source?: LegacyAuth): HeaderMap {
  const raw = source?.Headers;
  const headers: HeaderMap = typeof raw === 'string' ? JSON.parse(raw || '{}') : { ...raw };
  const token = source?.Token;
  if (!token) return headers;
  const auth = source.Kind === 'elasticsearch' ? (source.Elastic?.Auth || 'apikey').toLowerCase() : 'bearer';
  if (auth === 'none') return headers;
  if (Object.keys(headers).some((key) => key.toLowerCase() === 'authorization')) throw '认证配置重复';
  if (auth === 'basic')
    headers.Authorization = 'Basic ' + btoa(String.fromCharCode(...new TextEncoder().encode(token)));
  else headers.Authorization = (auth === 'bearer' ? 'Bearer ' : 'ApiKey ') + token;
  return headers;
}

const names = [
  'Authorization',
  'X-API-Key',
  'PRIVATE-TOKEN',
  'X-Token',
  'Access-Token',
  'X-Tenant-ID',
  'X-Scope-OrgID',
  'X-Grafana-Org-Id',
];
let sequence = 0;
export function collectHeaders(rows: [string, string][]): HeaderMap {
  const seen = new Set<string>();
  const result: [string, string][] = [];
  for (const [name, value] of rows) {
    const key = name.trim();
    if (!key && !value) continue;
    if (!/^[a-z0-9!#$%&'*+.^_`|~-]+$/i.test(key)) throw '请填写有效的请求头名称';
    if (seen.has(key.toLowerCase())) throw '请求头名称重复，请检查大小写';
    if (!value.trim()) throw '请填写请求头的值，或移除该行';
    seen.add(key.toLowerCase());
    result.push([key, value.trim()]);
  }
  return Object.fromEntries(result);
}

// Keep unfinished rows intact when the observation dialog rebuilds its connection cards.
export function headerEditor(initial: HeaderMap, hint = '例如 Authorization，值填 Bearer 加空格和令牌') {
  const root = document.createElement('div');
  root.className = 'headerEditor';
  const listID = 'headerNames' + ++sequence;
  root.innerHTML =
    '<div class="row"><b>请求头（可选）</b><button class="addHeader" type="button">添加请求头</button></div>' +
    '<datalist id="' +
    listID +
    '">' +
    names.map((n) => '<option value="' + n + '"></option>').join('') +
    '</datalist>' +
    '<div class="headerRows"></div><small>' +
    esc(hint) +
    '</small>';
  const rows = root.querySelector<HTMLElement>('.headerRows')!;
  function add(name = '', value = '') {
    const row = document.createElement('div'),
      id = 'headerValue' + ++sequence;
    row.className = 'headerRow';
    row.innerHTML =
      '<input aria-label="请求头名称" list="' +
      listID +
      '" placeholder="Header 名称" autocapitalize="off" autocorrect="off" spellcheck="false">' +
      '<input type="password" id="' +
      id +
      '" aria-label="请求头值" placeholder="Header 值" autocomplete="off" autocapitalize="off" autocorrect="off" spellcheck="false">' +
      '<button type="button" data-reveal="' +
      id +
      '">显示</button><button type="button" class="danger">移除</button>';
    const [key, input] = row.querySelectorAll('input');
    key.value = name;
    input.value = value;
    row.querySelector<HTMLButtonElement>('.danger')!.onclick = () => {
      row.remove();
      root.dispatchEvent(new Event('input', { bubbles: true }));
    };
    rows.append(row);
    return key;
  }
  for (const [k, v] of Object.entries(initial)) add(k, v);
  root.querySelector<HTMLButtonElement>('.addHeader')!.onclick = () => add().focus();
  return {
    mount(id: string) {
      el(id).replaceChildren(root);
    },
    read() {
      return collectHeaders(
        Array.from(rows.children, (row) => {
          const [k, v] = row.querySelectorAll('input');
          return [k.value, v.value];
        })
      );
    },
  };
}
