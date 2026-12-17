import { session, viewIdentity } from '../../state/view';
import { openInvestigation } from './investigation';
import { api, dialog } from '../../api/client';
import { button, modal } from '../../components/dialog';
import { render } from '../../state/navigation';
import { observabilitySettings } from './connections';
import { observationRules } from './rules';
import { el, header, picker, val, esc, empty, hydratePickers, pre } from '../../components/ui';
import { historyRow, stateText, historyTable } from '../../components/history';
import { startTask } from '../chat/drafts';

function smartInvestigation(o: any, release?: any) {
  const path = session.project.Path;
  openInvestigation({
    api,
    button,
    modal,
    path,
    config: o,
    environment: release?.Environment,
    show: async (v) => {
      if (session.page === 'ops') {
        const loading = render(),
          stamp = viewIdentity(),
          epoch = session.dialogEpoch;
        await loading;
        if (viewIdentity() !== stamp || epoch !== session.dialogEpoch || !dialog().open) return;
      }
      showIncident(v, release);
    },
  });
}
async function opsPage() {
  const projectPath = session.project?.Path;
  const history = await api().Incidents(projectPath);
  const o = await api().Observability(projectPath);
  const envs = (o.Environments || []).filter((e: any) => (e.Checks || []).length > 0);
  const tools =
    button('观测配置', () => observabilitySettings(o)) +
    button('排查规则', () => observationRules(o)) +
    (o.Connections?.length ? button('智能排查', () => smartInvestigation(o), 'primary') : '');
  el('view').innerHTML =
    header('运维', tools, '只读排查 Grafana、Elasticsearch、Prometheus 和 Loki 中的运行数据。') +
    (envs.length
      ? '<div class="card"><h2>环境运行排查</h2><label for="opEnv_btn">目标环境</label>' +
        picker(
          'opEnv',
          envs.map((e: any) => [e.Name, e.Name + ' · ' + e.Service + ' · ' + (e.Checks || []).length + ' 项检查'])
        ) +
        '<div class="actions">' +
        button(
          '开始排查',
          async () => {
            const v = await api().Investigate(projectPath, val('opEnv'));
            await render();
            showIncident(v);
          },
          'primary'
        ) +
        '</div><small>' +
        envs.map((e: any) => esc(e.Name) + (e.Deploy ? '（含发布目标）' : '（仅观测）')).join('　') +
        '</small></div>'
      : empty(
          '暂无固定排查规则',
          o.Connections?.length
            ? '已保存 ' + o.Connections.length + ' 个连接。可直接智能排查，或配置固定规则。'
            : '先添加观测连接，即可使用智能排查。'
        ));
  const rows = history
    .map((v: any) =>
      historyRow(
        v.Environment,
        v.Summary,
        stateText(v.Verdict),
        v.Started,
        button('查看证据', () => showIncident(v))
      )
    )
    .join('');
  el('view').insertAdjacentHTML(
    'beforeend',
    '<div class="row"><h2>排查历史</h2>' +
      button('刷新', render) +
      '</div><div class="card historyPanel">' +
      historyTable('环境 / 结论', rows, '暂无排查记录') +
      '</div>'
  );
  hydratePickers(el('view'));
}
function showIncident(v: any, release?: any) {
  const label: any = { healthy: '健康', degraded: '异常', unknown: '证据不足', recovered: '已恢复' };
  const findings = (v.Findings || [])
    .map(
      (f: any) =>
        '<div class="card"><div class="row"><h3>' +
        esc(f.Title) +
        '</h3><span class="pill">' +
        esc(f.Severity) +
        ' · ' +
        esc(f.Status) +
        '</span></div><p>' +
        esc(f.Reason || '') +
        '</p><small>当前 ' +
        esc(f.Value || '-') +
        (f.Baseline ? ' · 基线 ' + esc(f.Baseline) : '') +
        '</small></div>'
    )
    .join('');
  const evidence = (v.Evidence || [])
    .map((e: any) => {
      const sig = (e.Signatures || [])
        .map((s: any) => s.Count + '× ' + s.Pattern + '\n  例 ' + s.Sample)
        .join('\n');
      const text = [
        '状态 ' + e.Status + '　样本 ' + e.Samples + '　值 ' + e.Value,
        e.Baseline ? '相邻窗口基线 ' + e.Baseline : '',
        e.From + ' → ' + e.To,
        '查询 ' + e.Query,
        e.Preview ? '样例:\n' + e.Preview : '',
        sig ? '日志签名:\n' + sig : '',
        (e.Issues || []).join('\n'),
      ]
        .filter(Boolean)
        .join('\n');
      return (
        '<details><summary>' +
        esc(e.Kind) +
        ' · ' +
        esc(e.Title) +
        ' · ' +
        esc(e.Status) +
        '</summary>' +
        pre(text) +
        '</details>'
      );
    })
    .join('');
  const timeline = (v.Timeline || []).map((c: any) => c.At + '　' + c.Kind + '　' + c.Title).join('\n');
  const prompt =
    (release
      ? '关联部署 ' + release.ID + ' · ' + (release.Image || '') + ' ' + (release.SourceRun || '') + '。'
      : '') +
    (v.Question ? v.Question + '。' : '') +
    '排查 ' +
    v.Environment +
    ' 的运行异常（结论 ' +
    v.Verdict +
    '）。发现：' +
    ((v.Findings || []).map((f: any) => f.Title).join('；') || '无') +
    '。证据记录 ' +
    v.ID +
    '。请先复核证据，再定位代码或给出处置建议。';
  modal(
    '排查 · ' + v.Environment,
    '<div class="row"><h2>' +
      esc(label[v.Verdict] || v.Verdict) +
      '</h2><span class="pill">' +
      esc(v.WindowMinutes) +
      ' 分钟窗口</span></div><p>' +
      esc(v.Summary) +
      '</p>' +
      (v.Question ? pre(v.Question) : '') +
      (v.Analysis ? '<h3>模型分析</h3>' + pre(v.Analysis) : '') +
      '<h3>发现</h3>' +
      (findings || '<p>无</p>') +
      '<h3>证据</h3>' +
      (evidence || '<p>无</p>') +
      '<h3>变更时间线</h3>' +
      pre(timeline || '无') +
      '<h3>下一步</h3>' +
      pre((v.NextChecks || []).join('\n') || '无') +
      '<small>点击分析会将问题、查询结果、日志节选和本地发布摘要发送给默认模型，请先检查敏感内容。</small>' +
      '<div class="actions">' +
      button(v.Analysis ? '重新分析' : '分析证据', async () => {
        const analyzed = await api().AnalyzeIncident(session.project.Path, v.ID);
        Object.assign(v, analyzed);
        showIncident(v, release);
      }) +
      button('转为修复任务', async () => {
        await startTask(prompt, v.ID);
      }) +
      '</div>'
  );
}

export { opsPage, smartInvestigation, showIncident };
