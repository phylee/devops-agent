import type { Pipeline } from '../../types/pipeline';
import { session, viewIdentity } from '../../state/view';
import { editPipeline, pipelineTarget } from './editor';
import { api, dialog, backend } from '../../api/client';
import {
  queues,
  trackJenkins,
  trackSubmission,
  loadBuildRuns,
  selectJob,
  selectPipeline,
} from '../../state/polling';
import {
  modal,
  button,
  probeButton,
  probeResult,
  done,
  notifyUser,
  confirmAction,
  report,
} from '../../components/dialog';
import { isJenkinsCI } from '../build/connection';
import { el, header, empty, pre, field, esc, val, picker, hydratePickers } from '../../components/ui';
import { render } from '../../state/navigation';

const selectedPipelines = new Map<string, string>();
async function pipelinePage() {
  const path = session.project.Path;
  const [items, p]: [Pipeline[], any] = await Promise.all([api().Pipelines(path), api().Platform(path)]);
  const d = items.find((v) => v.ID === selectedPipelines.get(path)) || items[0];
  selectPipeline(d);
  const edit = (item?: Pipeline) =>
    editPipeline(
      {
        modal,
        button,
        probeButton,
        probeResult,
        test: (draft) => api().CheckPipeline(path, draft),
        save: async (draft) => {
          const id = await api().SaveDefinition(path, draft);
          selectedPipelines.set(path, id);
          await done('流水线已保存');
        },
      },
      p,
      isJenkinsCI(p.CI),
      item
    );
  const add = button('新增流水线', () => edit(), d ? '' : 'primary');
  const view = el('view');
  if (!d) {
    view.innerHTML =
      header('流水线') +
      empty('尚未添加流水线', '复用项目的 Jenkins 或 GitHub Actions 连接，或使用自定义 Webhook。', add);
    return;
  }
  const webhook = d.Kind === 'http' && d.HTTP.WebhookOnly;
  const useBranch = d.Kind !== 'http' || !d.HTTP.Body || d.HTTP.Body.includes('{{branch}}');
  if (d.Kind === 'jenkins') {
    selectJob(path, { URL: d.Source, Job: d.Target, Multibranch: d.Multibranch });
  }
  const trigger = () => {
    let busy = false;
    const params = Object.entries(d.Inputs || {});
    modal(
      '触发流水线 · ' + d.Name,
      pre(pipelineTarget(d)) +
        (useBranch
          ? field(d.Kind === 'http' ? '分支名（可选）' : '分支名', 'pipelineBranch', d.Ref)
          : '<p>此请求模板未使用分支参数。</p>') +
        params.map(([key, value], i) => field(esc(key), 'param' + i, value)).join('') +
        '<div class="actions">' +
        button(
          '确认触发',
          async () => {
            if (busy) return;
            const branch = useBranch ? val('pipelineBranch').trim() : '';
            if (!branch && d.Kind !== 'http') throw '请输入分支名';
            const inputs = Object.fromEntries(params.map(([key], i) => [key, val('param' + i)]));
            const target = queues,
              origin = viewIdentity(),
              epoch = session.dialogEpoch;
            busy = true;
            try {
              const location = await backend().RunPipeline(path, d.ID, d.Revision, branch, inputs);
              const queueID = d.Kind === 'jenkins' ? trackJenkins(branch, location, target) : null;
              if (origin !== viewIdentity()) return;
              if (epoch === session.dialogEpoch && dialog().open) {
                session.dialogEpoch++;
                dialog().close();
              }
              if (!webhook && d.Kind !== 'jenkins') trackSubmission(branch);
              if (d.Kind !== 'jenkins' || queueID)
                notifyUser(d.Name + ' 已提交' + (queueID ? '到队列 #' + queueID : ''), 'success');
            } catch (e) {
              busy = false;
              if (origin === viewIdentity() && epoch === session.dialogEpoch) throw e;
            }
          },
          'primary'
        ) +
        '</div>'
    );
  };
  const remove = () =>
    confirmAction('删除流水线', '仅移除本项目的「' + d.Name + '」配置，不会删除远端作业或历史记录。', () =>
      api().DeletePipeline(path, d.ID, d.Revision)
    );
  view.innerHTML =
    header('流水线', add + button('触发流水线', trigger, 'primary')) +
    '<div class="row"><div class="pipelineSelect">' +
    picker(
      'activePipeline',
      items.map((v) => [v.ID, v.Name]),
      d.ID
    ) +
    '</div><div class="actions">' +
    button('编辑', () => edit(d)) +
    button('删除', remove, 'danger') +
    '</div></div>' +
    '<p class="pipelineTarget">' +
    esc(pipelineTarget(d)) +
    '</p>' +
    (webhook
      ? empty('仅触发模式', '此 Webhook 不查询执行结果。可在编辑中启用远程执行历史。')
      : '<div class="row"><h2>流水线历史</h2>' +
        button('刷新', loadBuildRuns) +
        '</div><div class="card historyPanel" id="pipelineRuns">正在读取…</div>');
  hydratePickers(view);
  el('activePipeline').onchange = () => {
    selectedPipelines.set(path, val('activePipeline'));
    render().catch(report);
  };
  if (!webhook) await loadBuildRuns();
}

export { pipelinePage };
