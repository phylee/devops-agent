import { el } from './ui';

const paths = {
  terminal: 'M4 6l6 6-6 6M12 18h8',
  tasks: 'M4 4h16v13H9l-5 4zM8 9h8m-8 4h5',
  build: 'M12 2l9 5v10l-9 5-9-5V7zM3 7l9 5 9-5m-9 5v10M8 4.5l9 5',
  deploy: 'M12 16V3m-5 5 5-5 5 5M4 15v5h16v-5',
  pipeline: 'M3 4h6v6H3zM15 14h6v6h-6zM6 10v4q0 3 3 3h6M9 7h9v4',
  ops: 'M2 12h5l3-9 4 18 3-9h5',
  skills: 'M10 4q0 8 8 8-8 0-8 8 0-8-8-8 8 0 8-8zM19 2v6m-3-3h6',
  servers: 'M3 3h18v7H3zM3 14h18v7H3zM7 6.5h1M7 17.5h1',
  settings:
    'M3 7h4m5 0h9M3 17h9m5 0h4M12 7a2.5 2.5 0 1 1-5 0 2.5 2.5 0 1 1 5 0M17 17a2.5 2.5 0 1 1-5 0 2.5 2.5 0 1 1 5 0',
  folder: 'M2 6q0-2 2-2h5l3 3h8q2 0 2 2v9q0 2-2 2H4q-2 0-2-2z',
  plus: 'M5 12h14M12 5v14',
  sun: 'M17 12a5 5 0 1 1-10 0 5 5 0 1 1 10 0M12 2v2m0 16v2M2 12h2m16 0h2M5 5l1.5 1.5m11 11L19 19M5 19l1.5-1.5m11-11L19 5',
  moon: 'M21 14A9.5 9.5 0 0 1 10 3 9.5 9.5 0 1 0 21 14z',
  history: 'M3 11a9 9 0 1 1 2 7M3 5v6h6m3-4v6l3 2',
  send: 'M12 20V4m-7 7 7-7 7 7',
};
export function icon(name: keyof typeof paths) {
  return `<svg aria-hidden="true" class="icon" width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linejoin="round" stroke-linecap="round"><path d="${paths[name]}"/></svg>`;
}
const pages = {
  tasks: '任务工作台',
  build: '构建',
  deploy: '部署',
  pipeline: '流水线',
  ops: '运维',
  skills: 'Skills',
  servers: 'MCP Servers',
};
export function projectNav(index: number) {
  return (
    '<nav class="subnav">' +
    (Object.keys(pages) as (keyof typeof pages)[])
      .map((key) => `<button data-proj="${index}" data-page="${key}">${icon(key)}${pages[key]}</button>`)
      .join('') +
    '</nav>'
  );
}
export function initAppearance() {
  el('brand').innerHTML = icon('terminal');
  el('addProject').innerHTML = icon('plus') + '添加项目';
  el('settingsNav').innerHTML = icon('settings') + '设置';
  const toggle = el('themeToggle');
  function apply(light: boolean) {
    el('app').dataset.theme = light ? 'light' : 'dark';
    toggle.innerHTML = icon(light ? 'moon' : 'sun');
    toggle.title = light ? '切换到深色模式' : '切换到浅色模式';
    toggle.setAttribute('aria-label', toggle.title);
  }
  apply(localStorage.getItem('theme') === 'light');
  toggle.addEventListener('click', () => {
    apply(el('app').dataset.theme !== 'light');
    localStorage.setItem('theme', el('app').dataset.theme!);
  });
}
