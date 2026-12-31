import { area, check, checked, el, esc, field, hydratePickers, picker, pre, val } from '../../components/ui';
import { StaleViewError } from '../../api/view_scope';

type Source = {
  Kind: string;
  UID: string;
  Name: string;
  Index: string;
  Labels: string[] | null;
  Metrics: string[] | null;
  Values: Record<string, string[]> | null;
  Fields: string[] | null;
  Dates: string[] | null;
  Service: string;
  Environment: string;
  Timestamp: string;
  Message: string;
  Warning: string;
};
type Discovery = { Sources: Source[]; Warnings: string[] | null };
type Connection = { ID: string; Name: string; Kind: string };
type Options = {
  api: () => any;
  button: (text: string, fn: () => unknown, cls?: string) => string;
  modal: (title: string, html: string) => void;
  path: string;
  config: { Revision: string; Connections: Connection[]; Environments: any[] };
  environment?: string;
  show: (v: any) => Promise<void>;
};

function describe(s: Source) {
  const lines = [
    s.UID ? 'UID ' + s.UID : '',
    s.Timestamp ? '时间 ' + s.Timestamp : '',
    s.Message ? '消息 ' + s.Message : '',
    s.Metrics?.length ? '指标 ' + s.Metrics.join('、') : '',
    s.Fields?.length ? '字段 ' + s.Fields.join('、') : '',
    s.Labels?.length ? '标签 ' + s.Labels.join('、') : '',
  ];
  for (const [name, values] of Object.entries(s.Values || {})) lines.push(name + ' · ' + values.join('、'));
  return lines.filter(Boolean).join('\n');
}

export function discoverySummary(id: string, d: Discovery) {
  return [
    id + ' · 已读取元数据，实际查询权限以排查结果为准',
    ...(d.Warnings || []),
    ...d.Sources.slice(0, 5).map((s) =>
      [s.Name, s.Kind, s.UID, s.Service, s.Environment, s.Warning].filter(Boolean).join(' · ')
    ),
    d.Sources.length > 5 ? '共 ' + d.Sources.length + ' 项，请在智能排查中查看。' : '',
  ]
    .filter(Boolean)
    .join('\n');
}

function sourceRow(s: Source, i: number, connection: string, select: boolean) {
  const label = connection + ' · ' + s.Name + ' · ' + s.Kind;
  const names = s.Index
    ? s.Fields || []
    : (s.Labels || []).filter((k) => /^[a-zA-Z_][a-zA-Z0-9_]*$/.test(k) && !k.startsWith('__'));
  const available = names.length > 0 && (!s.Index || !!s.Dates?.length);
  const selectKey = (prefix: string, title: string, value: string, values = names, optional = false) => {
    const opts = values.map((k) => [k, k]);
    if (optional) opts.unshift(['', '仅按服务过滤']);
    return (
      '<div><label for="' + prefix + i + '_btn">' + title + '</label>' + picker(prefix + i, opts, value) + '</div>'
    );
  };
  const controls =
    '<div class="obsGrid">' +
    selectKey('svc', s.Index ? '服务字段' : '服务标签', s.Service) +
    selectKey('env', s.Index ? '环境字段' : '环境标签', s.Environment, names, true) +
    (s.Index
      ? selectKey('date', '时间字段', s.Timestamp, s.Dates || []) + selectKey('msg', '消息字段', s.Message)
      : '') +
    '</div>';
  return (
    '<article class="card">' +
    (available
      ? check(esc(label), 'src' + i, select && !!s.Environment && !!s.Service) + controls
      : '<b>' + esc(label) + '</b>') +
    (!available ? '<p>缺少可识别的字段或服务标签，无法自动查询。</p>' : '') +
    (s.Warning ? '<p>' + esc(s.Warning) + '</p>' : '') +
    (available && !s.Environment
      ? '<p class="danger">未发现环境标签，选择后会查询所有环境中该服务的数据。</p>'
      : '') +
    '<details><summary>查看元数据</summary>' +
    pre(describe(s)) +
    '</details></article>'
  );
}

export function openInvestigation({ api, button, modal, path, config, environment, show }: Options) {
  const rows: { s: Source; connection: string; tenant: string }[] = [];
  const tenants = config.Connections.map((c, i) =>
    c.Kind === 'loki' ? field(esc(c.Name || c.ID) + ' 租户 ID', 'tenant' + i) : ''
  ).join('');
  const env =
    config.Environments?.find((e) => e.Name === environment) ||
    (!environment && config.Environments?.length === 1 ? config.Environments[0] : undefined);
  const diagnose = async () => {
    const Question = val('obsQuestion').trim();
    if (!Question) throw '请描述要排查的问题';
    const incident = await api().QuickInvestigate(path, {
      Auto: true,
      Revision: config.Revision,
      Question,
      Scope: { Environment: environment || '', Service: environment ? env?.Service || '' : '' },
    });
    await show(incident);
  };
  const discover = async () => {
    const box = el('obsSources');
    rows.length = 0;
    box.textContent = '正在读取数据源、标签和字段…';
    const html: string[] = [];
    for (const [index, c] of config.Connections.entries()) {
      try {
        const tenant = c.Kind === 'loki' ? val('tenant' + index).trim() : '';
        const catalog: Discovery = await api().DiscoverObservation({ ...c, Tenant: tenant });
        for (const warning of catalog.Warnings || []) html.push('<p>' + esc(warning) + '</p>');
        for (const s of catalog.Sources) {
          html.push(sourceRow(s, rows.length, c.Name || c.ID, rows.length < 6 && catalog.Sources.length === 1));
          rows.push({ s, connection: c.ID, tenant });
        }
      } catch (error) {
        if (error instanceof StaleViewError) throw error;
        html.push('<p class="danger">' + esc(c.ID + ' · ' + String(error)) + '</p>');
      }
    }
    box.innerHTML = html.join('');
    hydratePickers(box);
  };
  const run = async () => {
    const Sources = rows.flatMap(({ s, connection, tenant }, i) => {
      if (!el('src' + i) || !checked('src' + i)) return [];
      if (
        tenant !==
        (el<HTMLInputElement>('tenant' + config.Connections.findIndex((c) => c.ID === connection))?.value.trim() ||
          '')
      )
        throw '租户已变化，请重新发现';
      return [
        {
          Connection: connection,
          Tenant: tenant,
          UID: s.UID,
          Index: s.Index,
          Service: val('svc' + i),
          Environment: val('env' + i),
          Timestamp: s.Index ? val('date' + i) : '',
          Message: s.Index ? val('msg' + i) : '',
        },
      ];
    });
    if (!Sources.length || Sources.length > 6) throw '请选择 1–6 个可查询的数据源';
    const Scope = {
      Service: val('obsService').trim(),
      Environment: val('obsEnv').trim(),
      Minutes: Number(val('obsMinutes')),
    };
    if (
      !Scope.Service ||
      !Scope.Environment ||
      !Number.isInteger(Scope.Minutes) ||
      Scope.Minutes < 1 ||
      Scope.Minutes > 1440
    )
      throw '请填写服务、环境及 1–1440 分钟的时间范围';
    const incident = await api().QuickInvestigate(path, {
      Revision: config.Revision,
      Question: val('obsQuestion'),
      Scope,
      Sources,
    });
    await show(incident);
  };
  modal(
    '智能排查',
    area('描述问题', 'obsQuestion', '', 3) +
      (environment ? '<p>发布环境 · ' + esc(environment) + ' ' + esc(env?.Service || '') + '</p>' : '') +
      '<small>自动诊断会只读查询已配置的数据源，并将问题、数据源名称、指标名、采样结果、日志节选和发布摘要发送给默认模型。脱敏可能不完整。</small>' +
      '<div class="actions">' +
      button('开始诊断', diagnose, 'primary') +
      '</div><details><summary>手动排查（不调用模型）</summary>' +
      '<div class="obsGrid"><div>' +
      field('服务名', 'obsService', env?.Service) +
      '</div><div>' +
      field('环境', 'obsEnv', environment || env?.Name) +
      '</div></div>' +
      field('最近多少分钟', 'obsMinutes', '30', 'number') +
      '<p>发现仅读取已保存连接的元数据。查询会对比相邻窗口，记录证据并关联最近的本地部署。</p>' +
      (tenants ? '<details><summary>Loki 多租户（可选，仅本次查询）</summary>' + tenants + '</details>' : '') +
      '<div class="actions">' +
      button('发现数据源', discover) +
      '</div><div id="obsSources"></div>' +
      '<div class="actions">' +
      button('执行只读排查', run) +
      '</div></details>'
  );
  el<HTMLTextAreaElement>('obsQuestion').placeholder =
    '例如，生产环境 order-service 最近 30 分钟为什么出现 500 错误？';
}
