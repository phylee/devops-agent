import { Marked, Renderer, type Tokens } from 'marked';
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
// Replies are untrusted in the desktop WebView. Never pass through HTML or load remote images.
class ChatRenderer extends Renderer {
  html(token: Tokens.HTML | Tokens.Tag) {
    return esc(token.text);
  }
  text(token: Tokens.Text | Tokens.Escape): string {
    if ('tokens' in token && token.tokens) return this.parser.parseInline(token.tokens);
    return esc(token.text);
  }
  image(token: Tokens.Image) {
    return esc(token.text || token.href);
  }
  link({ href, tokens }: Tokens.Link) {
    const label = this.parser.parseInline(tokens);
    if (/^https?:\/\//i.test(href))
      return '<a href="' + esc(href) + '" target="_blank" rel="noopener noreferrer">' + label + '</a>';
    // Codex often links to workspace files. Keep the path selectable without opening arbitrary URLs.
    if (/^(?:\/|\.{1,2}\/|[a-z]:[\\/])/i.test(href))
      return '<span class="fileRef" title="' + esc(href) + '">' + label + '</span>';
    return label;
  }
  code({ text, lang }: Tokens.Code) {
    const language = lang?.split(/\s+/)[0] || 'code';
    return '<pre class="codeBlock"><span class="codeLang">' + esc(language) +
      '</span><code>' + esc(text) + '</code></pre>';
  }
  table(token: Tokens.Table) {
    return '<div class="tableScroll">' + super.table(token) + '</div>';
  }
}

const markdown = new Marked().setOptions({ renderer: new ChatRenderer(), gfm: true, breaks: true });
function md(src: string): string {
  try {
    return markdown.parse(src || '', { async: false });
  } catch {
    return '<p>' + esc(src) + '</p>';
  }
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
