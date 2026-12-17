import type { Pipeline } from '../../types/pipeline';
import { headerEditor, initialHeaders } from '../../components/http_headers';
import { area, check, checked, el, esc, field, picker, secret, val } from '../../components/ui';

export function pipelineTarget(d: Pipeline) {
  if (d.Kind === 'http') {
    let host = '';
    try {
      host = new URL(d.HTTP.TriggerURL).host;
    } catch {}
    return (d.HTTP.WebhookOnly ? 'Webhook' : '自定义 HTTP') + ' · ' + host;
  }
  return (d.Kind === 'jenkins' ? 'Jenkins' : 'GitHub Actions') + ' · ' + d.Source + ' / ' + d.Target;
}

type EditorUI = {
  modal: (title: string, body: string) => void;
  button: (title: string, fn: () => unknown, cls?: string) => string;
  probeButton: (fn: () => Promise<string>) => string;
  probeResult: string;
  test: (draft: Pipeline) => Promise<string>;
  save: (draft: Pipeline) => Promise<void>;
};

export function editPipeline(ui: EditorUI, platform: any, jenkins: boolean, d?: Pipeline) {
  const ci = platform.CI || {},
    kind = jenkins ? 'jenkins' : 'github';
  const source = jenkins ? ci.URL : platform.Repository;
  const options = [['http', '自定义 HTTP / Webhook']];
  if (source) options.unshift([kind, jenkins ? 'Jenkins · 复用项目连接' : 'GitHub Actions · 复用项目连接']);
  const h = d?.HTTP,
    existing = d && d.Kind === kind;
  const headers = headerEditor(initialHeaders(h));
  const historyHeaders = headerEditor(initialHeaders({ Headers: h?.HistoryHeaders }));
  const mode = d?.Kind === 'http' || !source ? 'http' : kind;
  const changed = d && d.Kind !== 'http' && (!existing || d.Source !== source);
  ui.modal(
    d ? '编辑流水线' : '新增流水线',
    field('流水线名称', 'pipeName', d?.Name) +
      '<label for="pipeKind_btn">接入方式</label>' +
      picker('pipeKind', options, mode) +
      (changed
        ? '<p class="danger">原连接已变更。保存前请核对新目标。原目标为 ' + esc(pipelineTarget(d!)) + '</p>'
        : '') +
      (!source ? '<small>在构建页配置 Jenkins 或 GitHub Actions 后，可在这里复用认证。</small>' : '') +
      '<div id="pipeCI"><small>复用 ' +
      esc(source) +
      ' 的认证，不会修改构建页配置。</small>' +
      field(
        jenkins ? 'Job 名称或路径' : '工作流文件名',
        'pipeTarget',
        existing ? d.Target : jenkins ? ci.Job : ci.Workflow
      ) +
      (jenkins
        ? check('多分支 Pipeline', 'pipeMulti', existing ? d.Multibranch : !!ci.Multibranch) +
          '<div id="pipeBranchField">' +
          field('分支参数名', 'pipeBranchKey', existing ? d.BranchParam : ci.BranchParam || 'BRANCH') +
          '</div>'
        : '') +
      '</div>' +
      '<div id="pipeHTTP">' +
      secret('触发地址（POST JSON）', 'pipelineTrigger', h?.TriggerURL) +
      '<div id="pipeHeaders"></div>' +
      check('查询远程执行历史', 'pipeHistory', !!h?.HistoryURL) +
      '<div id="pipeHistoryFields">' +
      secret('历史地址（GET）', 'pipelineHistoryURL', h?.HistoryURL) +
      check('历史接口单独配置请求头', 'pipeSeparate', !!h?.HistoryHeaders) +
      '<small id="pipeSharedHint">历史接口会收到全部触发请求头，请确认地址可信。</small>' +
      '<div id="pipeHistoryHeaders"><small>完全替换触发请求头。留空时不发送自定义请求头。</small><div id="historyHeaderEditor"></div></div>' +
      '<details><summary>历史解析</summary>' +
      field('列表路径，例如 data.rows', 'pipeList', h?.ListPath) +
      field('状态字段，例如 build.phase', 'pipeStatus', h?.StatusPath) +
      area('状态映射，例如 {"1":"running","2":"success"}', 'pipeMap', h?.StatusMap, 2) +
      '</details></div>' +
      '<details><summary>请求与返回值</summary>' +
      area('请求体模板，例如 {"ref":"{{branch}}","env":"{{ENV}}"}', 'pipeBody', h?.Body, 3) +
      '<small>留空时发送分支和参数组成的 JSON 对象。使用模板时，只发送模板指定的内容。</small>' +
      field('成功字段，例如 data.ok', 'pipeSuccess', h?.SuccessPath) +
      field('成功值，例如 true', 'pipeValue', h?.SuccessValue) +
      '</details></div>' +
      field('默认分支（触发时可改）', 'pipeRef', d?.Ref ?? (source ? ci.Ref || 'main' : '')) +
      '<details' +
      (Object.keys(d?.Inputs || {}).length ? ' open' : '') +
      '><summary>运行参数（可选）</summary>' +
      '<p>触发时可修改默认值。参数按字符串发送，请勿在此填写密钥。</p><div id="pipeParams"></div>' +
      '<button type="button" id="addParam">添加参数</button></details>' +
      '<div class="actions">' +
      ui.probeButton(() => ui.test(draft())) +
      ui.button('保存流水线', () => ui.save(draft()), 'primary') +
      '</div>' +
      ui.probeResult
  );
  headers.mount('pipeHeaders');
  historyHeaders.mount('historyHeaderEditor');
  const update = () => {
    const http = val('pipeKind') === 'http';
    el('pipeCI').hidden = http;
    el('pipeHTTP').hidden = !http;
    el('pipeHistoryFields').hidden = !checked('pipeHistory');
    el('pipeSharedHint').hidden = checked('pipeSeparate');
    el('pipeHistoryHeaders').hidden = !checked('pipeSeparate');
    if (jenkins) el('pipeBranchField').hidden = checked('pipeMulti');
  };
  for (const key of ['pipeKind', 'pipeHistory', 'pipeSeparate', 'pipeMulti'])
    if (el(key)) el(key).onchange = update;
  update();
  const params = el('pipeParams');
  function add(name = '', value = '') {
    const row = document.createElement('div');
    row.className = 'fieldRow';
    row.innerHTML =
      '<input aria-label="参数名" placeholder="参数名，如 ENV"><input aria-label="默认值" placeholder="默认值"><button type="button">移除</button>';
    const [key, input] = row.querySelectorAll('input');
    key.value = name;
    input.value = value;
    row.querySelector('button')!.onclick = () => {
      row.remove();
      params.dispatchEvent(new Event('input', { bubbles: true }));
    };
    params.append(row);
  }
  for (const [k, v] of Object.entries(d?.Inputs || {})) add(k, v);
  el('addParam').onclick = () => {
    add();
    params.lastElementChild?.querySelector('input')?.focus();
  };
  function draft(): Pipeline {
    const entries = Array.from(params.children, (row) => {
      const [k, v] = row.querySelectorAll('input');
      return [k.value.trim(), v.value] as const;
    });
    if (entries.some(([k]) => !k) || new Set(entries.map(([k]) => k)).size !== entries.length)
      throw '请填写不重复的参数名';
    const http = val('pipeKind') === 'http';
    return {
      ID: d?.ID || '',
      Revision: d?.Revision || '',
      Name: val('pipeName'),
      Kind: http ? 'http' : kind,
      Source: http ? '' : source,
      Target: http ? '' : val('pipeTarget'),
      Ref: val('pipeRef'),
      Inputs: Object.fromEntries(entries),
      BranchParam: jenkins && !http ? val('pipeBranchKey') : '',
      Multibranch: jenkins && !http && checked('pipeMulti'),
      HTTP: {
        WebhookOnly: !checked('pipeHistory'),
        TriggerURL: val('pipelineTrigger'),
        HistoryURL: val('pipelineHistoryURL'),
        Token: '',
        Headers: http ? JSON.stringify(headers.read()) : '',
        HistoryHeaders:
          http && checked('pipeHistory') && checked('pipeSeparate') ? JSON.stringify(historyHeaders.read()) : '',
        Body: val('pipeBody'),
        SuccessPath: val('pipeSuccess').trim(),
        SuccessValue: val('pipeValue').trim(),
        ListPath: val('pipeList').trim(),
        StatusPath: val('pipeStatus').trim(),
        StatusMap: val('pipeMap'),
      },
    };
  }
}
