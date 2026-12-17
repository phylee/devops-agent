import { modal, button, done } from '../../components/dialog';
import {
  field,
  el,
  val,
  pre,
  area,
  esc,
  fmtTime,
  header,
  empty,
  picker,
  hydratePickers,
} from '../../components/ui';
import { api, dialog } from '../../api/client';
import { session, viewIdentity } from '../../state/view';
import { historyRow, historyTable } from '../../components/history';
import { deploymentTargets } from '../../utils/delivery';
import { render, inspectBuild } from '../../state/navigation';
import { smartInvestigation, showIncident } from '../observe/index';
import { observabilitySettings } from '../observe/connections';

function deployEnvForm(existing: any, revision: string) {
  const e = existing || {};
  modal(
    existing ? '编辑部署环境' : '新增部署环境',
    field('环境名', 'envName', e.Name || '') +
      '<h3>Kubernetes 连接</h3>' +
      field('kubeconfig 路径', 'envKubeconfig', e.Kubeconfig || '~/.kube/config') +
      button('选择文件', async () => {
        const f = await api().PickFile('选择 kubeconfig');
        if (f) el<HTMLInputElement>('envKubeconfig').value = f;
      }) +
      field('Kube Context（留空使用 current-context）', 'envKubeContext', e.KubeContext || '') +
      button('读取 contexts', async () => {
        const list = await api().KubeContexts(val('envKubeconfig'));
        el('envKubeTools').innerHTML = pre(list.length ? list.join('\n') : '（kubeconfig 中没有 context）');
      }) +
      button('测试连接', async () => {
        const info = await api().TestKubeConfig(val('envKubeconfig'), val('envKubeContext'));
        el('envKubeTools').innerHTML = pre(
          [
            'context  ' + info.Context,
            '集群     ' + info.Cluster,
            '版本     ' + info.Version,
            '命名空间 ' + ((info.Namespaces || []).join(' · ') || '（无读取权限）'),
          ].join('\n')
        );
      }) +
      '<div id="envKubeTools"></div>' +
      '<h3>部署清单</h3>' +
      area('YAML 清单（每行一个相对项目根目录的路径）', 'envManifests', (e.Manifests || []).join('\n'), 4) +
      '<small>清单保存后，每次部署可选择镜像；留空则使用 YAML 中的镜像。多容器清单请指定要替换镜像的容器。</small>' +
      field('镜像替换容器名（单容器清单可留空）', 'envImageContainer', e.ImageContainer || '') +
      area('可选镜像（每行一个完整镜像引用，含 @sha256:…）', 'envImages', (e.Images || []).join('\n'), 3) +
      '<div class="actions">' +
      button(
        '保存',
        async () => {
          await saveDeployEnv(existing, revision);
          await done('部署环境已保存');
        },
        'primary'
      ) +
      '</div>'
  );
}
async function saveDeployEnv(existing: any, revision: string) {
  const projectPath = session.project?.Path;
  const name = val('envName').trim();
  if (!name) throw '环境名不能为空';
  const edit = {
    Name: name,
    ImageContainer: val('envImageContainer').trim(),
    Images: val('envImages')
      .split('\n')
      .map((x) => x.trim())
      .filter(Boolean),
    Kubeconfig: val('envKubeconfig').trim(),
    KubeContext: val('envKubeContext').trim(),
    Manifests: val('envManifests')
      .split('\n')
      .map((x: string) => x.trim())
      .filter(Boolean),
  };
  await api().SaveDeployment(projectPath, revision, existing?.Name || '', edit);
}
function deployEnvCard(e: any, revision: string) {
  const lines = [
    '连接 ' + (e.Kubeconfig || '默认') + (e.KubeContext ? ' · ' + e.KubeContext : ''),
    e.Namespace && e.Workload ? '工作负载 ' + e.Namespace + '/' + e.Workload + ' · ' + e.Container : '',
    e.Manifests && e.Manifests.length ? '清单 ' + e.Manifests.join('、') : '',
    '',
  ].filter(Boolean);
  return (
    '<div class="card"><div class="row"><h3>' +
    esc(e.Name) +
    '</h3><span class="pill">' +
    esc(e.WorkloadKind || '') +
    '</span></div>' +
    pre(lines.join('\n')) +
    '<div class="actions">' +
    button('部署', () => releasePreview(e.Name), 'primary') +
    button('编辑', () => deployEnvForm(e, revision)) +
    '</div></div>'
  );
}
function releaseCard(r: any) {
  const lines = [
    '工作负载 ' + (r.Namespace || '') + '/' + (r.Workload || '') + ' · ' + (r.Container || ''),
    '方式 ' + (r.Mode || ''),
    r.Cluster || r.KubeContext ? '集群 ' + (r.Cluster || '') + (r.KubeContext ? ' · ' + r.KubeContext : '') : '',
    '目标 ' + (r.Image || r.Digest || ''),
    '当前 ' + (r.PreviousImage || r.Previous || '未知'),
    r.ManifestCommit ? '清单提交 ' + r.ManifestCommit : '',
    r.SourceRun ? '来源构建 ' + r.SourceRun : '',
    r.SourceSHA ? '来源提交 ' + r.SourceSHA : '',
    r.Started ? '开始 ' + fmtTime(r.Started) : '',
    r.Finished ? '完成 ' + fmtTime(r.Finished) : '',
    r.Problem || '',
    ...(r.Resources || []).map((x: any) => x.Resource + ' · ' + x.State + (x.Problem ? ' · ' + x.Problem : '')),
  ].filter(Boolean);
  const title = r.Environment + ' · ' + r.Kind;
  const meta = [
    r.Problem,
    r.Namespace && r.Workload ? r.Namespace + '/' + r.Workload : r.Cluster,
    r.Image || r.Digest,
  ]
    .filter(Boolean)
    .join(' · ');
  const actions =
    button('详情', () => modal(title, pre(lines.join('\n')) + releaseActions(r))) +
    button(r.State === '待授权' ? '查看审批' : '核对集群状态', async () => {
      if (r.State === '待授权') {
        releaseApproval(r);
        return;
      }
      await verifyDeployment(r.ID);
    });
  return historyRow(title, meta, r.State, r.Started, actions);
}
async function deployPage() {
  const projectPath = session.project?.Path;
  const p = await api().Platform(projectPath);
  const releases = await api().Releases(projectPath);
  const depEnvs = deploymentTargets(p.Environments);

  el('view').innerHTML =
    header(
      '部署',
      button('新增部署环境', () => deployEnvForm(null, p.Revision), 'primary'),
      '通过 Kubernetes 发布或回退工作负载。'
    ) +
    (depEnvs.length
      ? '<div class="environmentGrid">' +
        depEnvs.map((env: any) => deployEnvCard(env, p.Revision)).join('') +
        '</div>'
      : empty('尚未登记部署环境', '点击右上角“新增部署环境”，填写环境名与 Kubernetes 连接。')) +
    (depEnvs.length
      ? '<div class="card"><h2>发布</h2><label for="opEnv_btn">目标环境</label>' +
        picker(
          'opEnv',
          depEnvs.map((e: any) => [
            e.Name,
            e.Name +
              (e.Namespace ? ' · ' + e.Namespace + '/' + e.Workload : '') +
              (e.KubeContext || e.Kubeconfig ? ' @' + (e.KubeContext || 'current-context') : ''),
          ])
        ) +
        '<div class="actions">' +
        button('准备发布或回退', () => releasePreview(val('opEnv'))) +
        '</div></div>'
      : '') +
    '<div class="row"><h2>部署历史</h2>' +
    button('刷新', render) +
    '</div><div class="card historyPanel">' +
    historyTable('环境 / 操作', releases.map(releaseCard).join(''), '暂无部署记录') +
    '</div>';
  hydratePickers(el('view'));
}
async function releasePreview(env: string, source = '', kind = '发布') {
  const projectPath = session.project?.Path;
  const p = await api().Platform(projectPath),
    releases = await api().Releases(projectPath),
    target = (p.Environments || []).find((e: any) => e.Name === env);
  const images = [
    ...new Set<string>([
      ...(target?.Images || []),
      ...releases
        .filter((r: any) => r.Environment === env)
        .flatMap((r: any) => [r.Image, r.PreviousImage])
        .filter(Boolean),
    ]),
  ];
  modal(
    '部署 · ' + env,
    '<p>使用此环境保存的 Kubernetes 连接和 YAML，选择本次镜像后预览部署。</p><label for="kind_btn">操作</label>' +
      picker(
        'kind',
        [
          ['发布', '发布'],
          ['回退', '回退'],
        ],
        kind
      ) +
      field('目标镜像（新镜像含 @sha256:…；留空沿用 YAML，回退自动选择）', 'image', '') +
      '<datalist id="imageOptions">' +
      images.map((x) => '<option value="' + esc(x) + '">').join('') +
      '</datalist><details' +
      (source ? ' open' : '') +
      '><summary>来源追溯（可选）</summary>' +
      field('来源 CI 运行', 'source', source) +
      '</details><div class="actions">' +
      button(
        '预览部署',
        async () =>
          releaseApproval(
            await api().PrepareRelease(
              projectPath,
              env,
              val('kind'),
              val('kind') === '回退' ? '' : val('source'),
              val('image')
            )
          ),
        'primary'
      ) +
      '</div>'
  );
  el('image').setAttribute('list', 'imageOptions');
}

function releaseActions(r: any) {
  const env = r.Environment;
  let actions = r.SourceRun ? button('来源构建', () => inspectBuild(r.SourceRun)) : '';
  if (r.State !== '待授权') {
    actions +=
      button('运行排查', async () => {
        const o = await api().Observability(session.project.Path);
        if (!o.Environments?.some((e: any) => e.Name === env && e.Checks?.length)) {
          if (o.Connections?.length) return smartInvestigation(o, r);
          modal('运行排查', pre(env + ' 尚未配置观测连接。') + button('观测配置', () => observabilitySettings(o)));
          return;
        }
        showIncident(await api().Investigate(session.project.Path, env), r);
      }) + button('预览回退', () => releasePreview(env, '', '回退'));
  }
  return '<div class="actions">' + actions + '</div>';
}
async function verifyDeployment(id: string) {
  const result = await api().VerifyRelease(id);
  const loading = render(),
    stamp = viewIdentity(),
    epoch = session.dialogEpoch;
  await loading;
  if (viewIdentity() !== stamp || session.dialogEpoch !== epoch) return;
  modal(
    '核对结果',
    pre(
      [
        result.Environment,
        result.State,
        result.Problem,
        result.Image,
        ...(result.Resources || []).map((x: any) => [x.Resource, x.State, x.Problem].filter(Boolean).join(' · ')),
      ]
        .filter(Boolean)
        .join('\n')
    ) + releaseActions(result)
  );
}
function releaseApproval(r: any) {
  const lines = [
    '环境     ' + r.Environment,
    'Context 命名空间 ' + (r.ContextNamespace || 'default'),
    ...(r.Targets?.length
      ? r.Targets.map((t: any) => '工作负载 ' + t.Namespace + '/' + t.Name + ' · ' + t.Container)
      : ['工作负载 ' + r.Namespace + '/' + r.Workload + ' · ' + r.Container]),
    '方式     ' + r.Mode,
    r.Cluster || r.KubeContext
      ? '集群     ' + (r.Cluster || '') + (r.KubeContext ? ' · ' + r.KubeContext : '')
      : '',
    '当前     ' + (r.PreviousImage || r.Previous || '未知'),
    '目标     ' + (r.Image || r.Digest),
    r.ManifestCommit ? '清单提交 ' + r.ManifestCommit : '',
    r.SourceRun ? '来源构建 ' + r.SourceRun : '',
    r.SourceSHA ? '来源提交 ' + r.SourceSHA : '',
    '有效至   ' + fmtTime(r.Expires),
  ].filter(Boolean);
  modal(
    '审批 · ' + r.Kind,
    pre(lines.join('\n')) +
      button(
        '确认执行' + r.Kind,
        async () => {
          await api().ApproveRelease(r.ID);
          session.page = 'deploy';
          const loading = done('已执行，等待核对集群状态'),
            stamp = viewIdentity();
          await loading;
          if (viewIdentity() !== stamp || dialog().open) return;
          modal(
            '部署已提交',
            pre(r.Environment + ' · ' + r.Kind) + button('核对集群状态', () => verifyDeployment(r.ID), 'primary')
          );
        },
        'primary'
      )
  );
}

export { deployPage, releasePreview };
