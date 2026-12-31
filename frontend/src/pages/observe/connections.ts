import { session } from '../../state/view';
import { headerEditor, initialHeaders } from '../../components/http_headers';
import { val, el, esc, field } from '../../components/ui';
import { api } from '../../api/client';
import { done, probeButton, button, modal, probeResult, pruneActions } from '../../components/dialog';
import { discoverySummary } from './investigation';

const obsKinds: any = {
  grafana: 'Grafana',
  elasticsearch: 'Elasticsearch',
  prometheus: 'Prometheus',
  loki: 'Loki',
};

function observabilitySettings(o: any) {
  const path = session.project.Path;
  const entry = (conn: any, original: string) => ({
    original,
    conn: { ...conn },
    headers: headerEditor(
      initialHeaders(conn),
      conn.Kind === 'elasticsearch'
        ? '例如 Authorization，值填 ApiKey 加空格和编码后的 API Key'
        : conn.Kind === 'loki'
        ? '可填写 Authorization 和多租户请求头 X-Scope-OrgID'
        : undefined
    ),
  });
  const entries = (o.Connections || []).map((conn: any) => entry(conn, conn.ID));
  const read = (i: number, validate = true) => {
    const prefix = 'oc' + i + '_';
    return {
      ...entries[i].conn,
      ID: val(prefix + 'ID').trim(),
      Name: val(prefix + 'Name').trim(),
      URL: val(prefix + 'URL').trim(),
      Token: '',
      Headers: validate ? entries[i].headers.read() : {},
    };
  };
  function sync(validate = false) {
    entries.forEach((item: any, i: number) => {
      item.conn = read(i, validate);
    });
  }
  function add(kind: string) {
    sync();
    let id = kind,
      n = 2;
    while (entries.some((item: any) => item.conn.ID === id)) id = kind + '-' + n++;
    const conn: any = { ID: id, Name: obsKinds[kind], Kind: kind, URL: '', Token: '' };
    if (kind === 'grafana') conn.Grafana = { OrgID: 0, Datasources: [] };
    if (kind === 'elasticsearch')
      conn.Elastic = {
        Index: 'logs-*',
        TimeField: '@timestamp',
        MessageFields: ['message'],
        LevelField: 'level',
        ServiceField: 'service',
        EnvironmentField: 'environment',
        Auth: 'apikey',
      };
    entries.push(entry(conn, ''));
    draw();
    el('oc' + (entries.length - 1) + '_URL').focus();
  }
  function remove(i: number) {
    const original = entries[i].original;
    if (original && o.Environments?.some((e: any) => e.Checks?.some((c: any) => c.Connection === original)))
      throw '已有环境检查依赖此数据源，请先在项目平台配置中解除引用。';
    sync();
    entries.splice(i, 1);
    draw();
  }
  async function save() {
    sync(true);
    const renamed = new Map<string, string>();
    const connections = entries.map(({ original, conn }: any) => {
      if (!conn.ID) throw '请填写连接 ID';
      if (original && original !== conn.ID) renamed.set(original, conn.ID);
      return conn;
    });
    const environments = (o.Environments || [])
      .filter((e: any) => e.Checks?.some((c: any) => renamed.has(c.Connection)))
      .map((e: any) => ({
        ...e,
        Checks: e.Checks.map((c: any) => ({ ...c, Connection: renamed.get(c.Connection) ?? c.Connection })),
      }));
    await api().SaveObservability(path, {
      Revision: o.Revision,
      Connections: connections,
      Environments: environments,
    });
    await done('数据源已保存');
  }
  function card({ conn }: any, i: number) {
    const prefix = 'oc' + i + '_';
    const test = probeButton(async () => {
      const c = read(i);
      const catalog = await api().DiscoverObservation(c);
      return discoverySummary(c.ID, catalog);
    }, '测试并发现');
    return (
      '<article class="card"><div class="row"><h3>' +
      esc(obsKinds[conn.Kind] || conn.Kind) +
      '</h3><div class="actions">' +
      test +
      button('删除', () => remove(i)) +
      '</div></div>' +
      '<div class="obsGrid"><div>' +
      field('连接 ID', prefix + 'ID', conn.ID) +
      '</div><div>' +
      field('名称', prefix + 'Name', conn.Name) +
      '</div></div>' +
      field('URL 地址', prefix + 'URL', conn.URL, 'url') +
      '<div id="' +
      prefix +
      'Headers"></div></article>'
    );
  }
  function draw() {
    modal(
      '数据源管理',
      '<div class="actions">' +
        Object.keys(obsKinds)
          .map((k) => button('＋ ' + obsKinds[k], () => add(k)))
          .join('') +
        '</div>' +
        (entries.map(card).join('') || '<p>选择上方平台添加连接。</p>') +
        probeResult +
        '<div class="actions">' +
        button('保存数据源', save, 'primary') +
        '</div>'
    );
    entries.forEach((item: any, i: number) => item.headers.mount('oc' + i + '_Headers'));
    pruneActions();
  }
  draw();
}

export { observabilitySettings };
