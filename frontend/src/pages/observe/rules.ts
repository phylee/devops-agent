import { session } from '../../state/view';
import { esc, picker } from '../../components/ui';
import { button, done, modal, pruneActions } from '../../components/dialog';
import { api, dialog } from '../../api/client';

let obsDraft: any = null,
  obsProjectPath = '';
const obsKinds: any = {
  grafana: 'Grafana',
  elasticsearch: 'Elasticsearch',
  prometheus: 'Prometheus',
  loki: 'Loki',
};
const obsCheckKinds: any = { metric: '指标', log: '日志', change: '变更', version: '版本' };

function observationRules(o: any) {
  const projectPath = session.project.Path;
  obsProjectPath = projectPath;
  obsDraft = JSON.parse(
    JSON.stringify({
      Revision: o.Revision,
      Connections: o.Connections || [],
      Environments: (o.Environments || []).map((e: any) => ({
        ...e,
        Labels: e.Labels || {},
        Checks: e.Checks || [],
        Recovery: e.Recovery || [],
      })),
    })
  );
  obsRender();
}
function obsRead(id: string) {
  const n = document.getElementById(id) as HTMLInputElement | null;
  return n ? n.value : '';
}
function obsChecked(id: string) {
  const n = document.getElementById(id) as HTMLInputElement | null;
  return !!n?.checked;
}
function obsNum(id: string) {
  const raw = obsRead(id).trim();
  if (!raw) return undefined;
  const n = Number(raw);
  return Number.isFinite(n) ? n : undefined;
}
function obsInput(label: string, id: string, value: any, type = 'text') {
  return (
    '<div><label for="' +
    id +
    '">' +
    esc(label) +
    '</label><input id="' +
    id +
    '" type="' +
    type +
    '" value="' +
    esc(value ?? '') +
    '" autocapitalize="off" autocorrect="off"></div>'
  );
}
function obsArea(label: string, id: string, value: any, rows = 3) {
  return (
    '<div><label for="' +
    id +
    '">' +
    esc(label) +
    '</label><textarea id="' +
    id +
    '" rows="' +
    rows +
    '" autocapitalize="off" autocorrect="off">' +
    esc(value ?? '') +
    '</textarea></div>'
  );
}
function obsSelect(label: string, id: string, value: any, opts: any[], attrs = '') {
  return '<div><label for="' + id + '_btn">' + esc(label) + '</label>' + picker(id, opts, value, attrs) + '</div>';
}
function obsLabelsText(labels: any) {
  return Object.entries(labels || {})
    .map(([k, v]) => k + '=' + v)
    .join('\n');
}
function obsParseLabels(raw: string) {
  const out: any = {};
  for (const line of raw.split('\n')) {
    const i = line.indexOf('=');
    if (i > 0) {
      const k = line.slice(0, i).trim(),
        v = line.slice(i + 1).trim();
      if (k && v) out[k] = v;
    }
  }
  return out;
}
function obsPickConn(kind: string) {
  const allowed = kind === 'log' ? ['grafana', 'elasticsearch', 'loki'] : ['grafana', 'prometheus'];
  return (obsDraft.Connections || []).find((c: any) => allowed.includes(c.Kind))?.ID || '';
}
function obsPickDS(conn: any, kind: string) {
  const want = kind === 'log' ? 'loki' : 'prometheus';
  const ds = conn?.Grafana?.Datasources || [];
  return ds.find((d: any) => d.Type === want)?.UID || want;
}
function obsUniqueCheckID(env: any) {
  let n = 1;
  while ((env.Checks || []).some((c: any) => c.ID === 'check-' + n)) n++;
  return 'check-' + n;
}
function obsCheckCard(c: any, ei: number, ci: number) {
  const p = 'eck' + ei + '_' + ci;
  const conns = obsDraft.Connections || [];
  const conn = conns.find((x: any) => x.ID === c.Connection);
  const allowedKinds = c.Kind === 'log' ? ['grafana', 'elasticsearch', 'loki'] : ['grafana', 'prometheus'];
  const connOpts: any[] = [['', '（未选择）']].concat(
    conns
      .filter((x: any) => allowedKinds.includes(x.Kind))
      .map((x: any) => [x.ID, x.ID + ' · ' + (obsKinds[x.Kind] || x.Kind)])
  );
  const sev: any[] = [
    ['critical', 'critical'],
    ['warn', 'warn'],
    ['info', 'info'],
  ];
  const cmp: any[] = [
    ['baseline', '对比基线'],
    ['none', '不比较'],
  ];
  let body = '';
  if (c.Kind !== 'change') {
    body +=
      '<div class="obsGrid">' +
      obsSelect('连接', p + '_Connection', c.Connection, connOpts, 'data-obs-conn="1"') +
      obsSelect('严重级别', p + '_Severity', c.Severity || 'warn', sev) +
      obsSelect('比较', p + '_Compare', c.Compare || 'baseline', cmp) +
      '</div>';
    if (conn?.Kind === 'grafana')
      body += obsInput('Grafana 数据源 UID', p + '_Datasource', c.Datasource || obsPickDS(conn, c.Kind));
    body += obsArea('查询（PromQL / LogQL / ES DSL）', p + '_Query', c.Query || '', 4);
  }
  if (c.Kind === 'metric') {
    body +=
      '<div class="obsGrid">' +
      obsInput('最小值', p + '_Min', c.Min ?? '', 'number') +
      obsInput('最大值', p + '_Max', c.Max ?? '', 'number') +
      obsInput('单位', p + '_Unit', c.Unit || '') +
      obsSelect('聚合', p + '_Reduce', c.Reduce || '', [
        ['', '单样本'],
        ['sum', 'sum'],
        ['avg', 'avg'],
        ['max', 'max'],
        ['min', 'min'],
        ['last', 'last'],
      ]) +
      '</div>';
  }
  return (
    '<div class="obsCheck"><div class="row"><h4>' +
    esc(c.Title || obsCheckKinds[c.Kind] || c.Kind) +
    ' <span class="obsBadge">' +
    esc(obsCheckKinds[c.Kind] || c.Kind) +
    '</span></h4><div class="actions">' +
    button('删除', () => {
      obsSync();
      obsDraft.Environments[ei].Checks.splice(ci, 1);
      obsRender();
    }) +
    '</div></div>' +
    '<div class="obsGrid">' +
    obsInput('检查 ID', p + '_ID', c.ID) +
    obsInput('标题', p + '_Title', c.Title || '') +
    '</div>' +
    body +
    '</div>'
  );
}
function obsEnvCard(e: any, i: number) {
  const checks = (e.Checks || []).map((c: any, j: number) => obsCheckCard(c, i, j)).join('');
  return (
    '<article class="card"><div class="row"><h3>' +
    esc(e.Name || '新环境') +
    '</h3><div class="actions">' +
    button('＋ 指标', () => obsAddCheck(i, 'metric')) +
    button('＋ 日志', () => obsAddCheck(i, 'log')) +
    button('＋ 变更', () => obsAddCheck(i, 'change')) +
    button('＋ 版本', () => obsAddCheck(i, 'version')) +
    button('删除环境', () => {
      obsSync();
      obsDraft.Environments.splice(i, 1);
      obsRender();
    }) +
    '</div></div>' +
    '<div class="obsGrid">' +
    obsInput('环境名称', 'oe' + i + '_Name', e.Name) +
    obsInput('服务名', 'oe' + i + '_Service', e.Service) +
    obsInput('窗口（分钟）', 'oe' + i + '_WindowMinutes', e.WindowMinutes || 10, 'number') +
    '</div>' +
    obsArea('标签（每行 key=value）', 'oe' + i + '_Labels', obsLabelsText(e.Labels), 2) +
    '<div class="row"><label class="tick"><input id="oe' +
    i +
    '_AllowAgent" type="checkbox" ' +
    (e.AllowAgent ? 'checked' : '') +
    '>允许 Agent 查询</label><label class="tick"><input id="oe' +
    i +
    '_AllowAdhoc" type="checkbox" ' +
    (e.AllowAdhoc ? 'checked' : '') +
    '>允许自由查询</label></div>' +
    '<label>检查项</label>' +
    (checks || '<p>尚未添加检查项。</p>') +
    '</article>'
  );
}
function obsAddEnv() {
  obsSync();
  let n = (obsDraft.Environments || []).length + 1,
    name = 'env-' + n;
  while ((obsDraft.Environments || []).some((e: any) => e.Name === name)) name = 'env-' + ++n;
  obsDraft.Environments.push({
    Name: name,
    Service: '',
    WindowMinutes: 10,
    Labels: {},
    Checks: [],
    Recovery: [],
    AllowAgent: false,
    AllowAdhoc: false,
  });
  obsRender();
}
function obsAddCheck(ei: number, kind: string) {
  obsSync();
  const env = obsDraft.Environments[ei];
  const c: any = {
    ID: obsUniqueCheckID(env),
    Title: obsCheckKinds[kind],
    Kind: kind,
    Severity: kind === 'version' ? 'critical' : kind === 'log' || kind === 'change' ? 'info' : 'warn',
    Compare: kind === 'change' ? 'none' : 'baseline',
  };
  if (kind !== 'change') {
    c.Connection = obsPickConn(kind);
    const conn = (obsDraft.Connections || []).find((x: any) => x.ID === c.Connection);
    if (conn?.Kind === 'grafana') c.Datasource = obsPickDS(conn, kind);
    if (kind === 'metric') {
      c.Unit = '';
      c.Reduce = '';
    }
  }
  env.Checks.push(c);
  obsRender();
}
function obsSync() {
  if (!obsDraft) return;
  (obsDraft.Environments || []).forEach((e: any, i: number) => {
    e.Name = obsRead('oe' + i + '_Name');
    e.Service = obsRead('oe' + i + '_Service');
    e.WindowMinutes = Number(obsRead('oe' + i + '_WindowMinutes')) || 0;
    e.Labels = obsParseLabels(obsRead('oe' + i + '_Labels'));
    e.AllowAgent = obsChecked('oe' + i + '_AllowAgent');
    e.AllowAdhoc = obsChecked('oe' + i + '_AllowAdhoc');
    (e.Checks || []).forEach((c: any, j: number) => {
      const p = 'eck' + i + '_' + j;
      c.ID = obsRead(p + '_ID');
      c.Title = obsRead(p + '_Title');
      if (c.Kind !== 'change') {
        c.Connection = obsRead(p + '_Connection');
        c.Severity = obsRead(p + '_Severity');
        c.Compare = obsRead(p + '_Compare');
        c.Query = obsRead(p + '_Query');
        if (document.getElementById(p + '_Datasource')) c.Datasource = obsRead(p + '_Datasource');
      }
      if (c.Kind === 'metric') {
        c.Min = obsNum(p + '_Min');
        c.Max = obsNum(p + '_Max');
        c.Unit = obsRead(p + '_Unit');
        c.Reduce = obsRead(p + '_Reduce');
      } else {
        delete c.Min;
        delete c.Max;
        delete c.Unit;
        delete c.Reduce;
      }
    });
    e.Recovery = (e.Recovery || []).filter((id: string) => (e.Checks || []).some((c: any) => c.ID === id));
  });
}
async function obsSave() {
  obsSync();
  const { Revision, Connections, Environments } = structuredClone(obsDraft);
  for (const env of Environments)
    for (const check of env.Checks) {
      const conn = Connections.find((c: any) => c.ID === check.Connection);
      if (conn?.Kind !== 'grafana' || check.Kind === 'change') continue;
      const uid = check.Datasource?.trim();
      if (!uid) continue;
      const sources = (conn.Grafana.Datasources ??= []);
      if (!sources.some((d: any) => d.UID === uid))
        sources.push({ UID: uid, Name: uid, Type: check.Kind === 'log' ? 'loki' : 'prometheus' });
    }
  await api().SaveObservability(obsProjectPath, { Revision, Connections, Environments });
  await done('排查规则已保存');
}
function obsRender() {
  const envs = obsDraft.Environments.map((e: any, i: number) => obsEnvCard(e, i)).join('');
  modal(
    '排查规则',
    '<div class="actions">' +
      button('＋ 环境', obsAddEnv) +
      '</div>' +
      (envs || '<p>还没有环境。</p>') +
      '<div class="actions">' +
      button('保存排查规则', obsSave, 'primary') +
      '</div>'
  );
  dialog().classList.add('wide');
  pruneActions();
  document.querySelectorAll<HTMLInputElement>('input[data-obs-conn]').forEach((sel) => {
    sel.onchange = () => {
      obsSync();
      obsRender();
    };
  });
}

export { observationRules, obsKinds, obsInput };
