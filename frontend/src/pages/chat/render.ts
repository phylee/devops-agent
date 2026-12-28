import { esc } from '../../components/ui';
function firstLine(text: string, n = 80) {
  const line = String(text || '')
    .split('\n')[0]
    .trim();
  return line.length > n ? line.slice(0, n) + '…' : line;
}
function firstUser(t: any) {
  if (t?.Title) return t.Title;
  const m = (t?.Messages || []).find((x: any) => x.Role === 'user');
  return m?.Text || t?.Goal || '';
}
function when(iso: string) {
  if (!iso) return '';
  const t = new Date(iso).getTime();
  if (!Number.isFinite(t)) return '';
  const d = Date.now() - t;
  if (d < 60000) return '刚刚';
  if (d < 3600000) return Math.floor(d / 60000) + ' 分钟前';
  if (d < 86400000) return Math.floor(d / 3600000) + ' 小时前';
  const date = new Date(t);
  return date.getMonth() + 1 + '月' + date.getDate() + '日';
}
function clock(iso: string) {
  return iso ? new Date(iso).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' }) : '';
}
function statusLabel(s: string) {
  if (s === '就绪') return '已完成';
  if (s === '运行中') return '正在处理';
  if (s === '待恢复') return '待继续';
  return s;
}
function statusClass(s: string) {
  if (s === '运行中') return 'run';
  if (s === '失败') return 'err';
  if (s === '待恢复') return 'warn';
  if (s === '已取消') return 'muted';
  return 'ok';
}
function inlineMd(s: string): string {
  const codes: string[] = [];
  s = s.replace(/`([^`\n]+)`/g, (_all: any, code: any) => {
    codes.push('<code>' + code + '</code>');
    return '\u0001C' + (codes.length - 1) + '\u0001';
  });
  s = s
    .replace(/\*\*([^*\n]+)\*\*/g, '<strong>$1</strong>')
    .replace(/\[([^\]]+)\]\((https?:\/\/[^)\s]+)\)/g, '<a href="$2" target="_blank" rel="noreferrer">$1</a>');
  return s.replace(/\u0001C(\d+)\u0001/g, (_all: any, i: any) => codes[Number(i)]);
}
function md(src: string): string {
  const blocks: string[] = [];
  let text = String(src || '').replace(/```([^\n`]*)\n([\s\S]*?)```/g, (_all: any, lang: any, code: any) => {
    const label = String(lang || '').trim();
    blocks.push(
      '<pre class="codeBlock">' +
        (label ? '<span class="codeLang">' + esc(label) + '</span>' : '') +
        '<code>' +
        esc(String(code).replace(/\n$/, '')) +
        '</code></pre>'
    );
    return '\u0000B' + (blocks.length - 1) + '\u0000';
  });
  text = esc(text);
  const lines = text.split('\n'),
    out: string[] = [];
  let list: 'ul' | 'ol' | '' = '';
  const close = () => {
    if (list) {
      out.push('</' + list + '>');
      list = '';
    }
  };
  for (const line of lines) {
    const bm = line.match(/^\u0000B(\d+)\u0000$/);
    if (bm) {
      close();
      out.push(blocks[Number(bm[1])]);
      continue;
    }
    const t = line.trim();
    if (!t) {
      close();
      continue;
    }
    if (/^###\s+/.test(t)) {
      close();
      out.push('<h3>' + inlineMd(t.replace(/^###\s+/, '')) + '</h3>');
      continue;
    }
    if (/^##\s+/.test(t)) {
      close();
      out.push('<h2>' + inlineMd(t.replace(/^##\s+/, '')) + '</h2>');
      continue;
    }
    if (/^#\s+/.test(t)) {
      close();
      out.push('<h1>' + inlineMd(t.replace(/^#\s+/, '')) + '</h1>');
      continue;
    }
    if (/^[-*]\s+/.test(t)) {
      if (list !== 'ul') {
        close();
        out.push('<ul>');
        list = 'ul';
      }
      out.push('<li>' + inlineMd(t.replace(/^[-*]\s+/, '')) + '</li>');
      continue;
    }
    if (/^\d+\.\s+/.test(t)) {
      if (list !== 'ol') {
        close();
        out.push('<ol>');
        list = 'ol';
      }
      out.push('<li>' + inlineMd(t.replace(/^\d+\.\s+/, '')) + '</li>');
      continue;
    }
    if (/^&gt;\s?/.test(t)) {
      close();
      out.push('<blockquote>' + inlineMd(t.replace(/^&gt;\s?/, '')) + '</blockquote>');
      continue;
    }
    close();
    out.push('<p>' + inlineMd(t) + '</p>');
  }
  close();
  return out.join('');
}
function stepName(k: string) {
  const m: any = {
    read: 'Read',
    write: 'Write',
    edit: 'Edit',
    tree: 'Tree',
    list: 'List',
    search: 'Search',
    delete: 'Delete',
    skill: 'Skill',
    tool: 'MCP', run_command: '终端', blocked: '拦截', git_diff: '变更', git_log: '提交', git_status: '状态',
  };
  return m[k] || k || 'Step';
}
function stepBase(s: any): string {
  return (
    '<span class="stepMark">⏺</span><span class="stepLine"><b>' +
    esc(stepName(s.Kind)) +
    '</b>(<code>' +
    esc(s.Target || '') +
    '</code>)</span>'
  );
}
function stepHtml(s: any, expand = false): string {
  const base = stepBase(s) + (s.Detail ? '<span class="stepDetail">' + esc(s.Detail) + '</span>' : '');
  const body =
    (s.Input ? '<div class="toolField"><span>参数</span><pre>' + esc(s.Input) + '</pre></div>' : '') +
    (s.Output ? '<div class="toolField"><span>输出</span><pre>' + esc(s.Output) + '</pre></div>' : '') +
    (s.Error
      ? '<div class="toolField"><span>错误</span><pre class="danger">' + esc(s.Error) + '</pre></div>'
      : '');
  if (!body) return '<div class="step">' + base + '</div>';
  const hint = s.Error
    ? '<span class="stepHint err">失败</span>'
    : (s.Kind === 'tool' || s.Kind === 'run_command') && !s.Output && !s.Detail
    ? '<span class="stepHint">调用中</span>'
    : '<span class="stepHint">结果</span>';
  return (
    '<details class="toolStep"' +
    (expand ? ' open' : '') +
    '><summary>' +
    base +
    hint +
    '</summary><div class="toolBody">' +
    body +
    '</div></details>'
  );
}
function stepsHtml(steps: any[], open: boolean, force = false, live = false): string {
  if (!steps || !steps.length) return '';
  const tools = steps.filter((s: any) => s.Kind === 'tool').length;
  const label = '执行过程 · ' + steps.length + ' 步' + (tools ? '（' + tools + ' 个工具调用）' : '');
  return (
    '<details class="steps"' +
    (force || (open && steps.length <= 5) ? ' open' : '') +
    '><summary>' +
    label +
    '</summary><div class="stepList">' +
    steps.map((s: any, i: number) => stepHtml(s, live && i === steps.length - 1)).join('') +
    '</div></details>'
  );
}

export { firstLine, firstUser, when, clock, statusLabel, statusClass, md, stepsHtml, stepHtml };
