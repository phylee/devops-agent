import { isJenkinsCI, platformSettings } from './connection';
import { showBuildLogs } from './logs';
import { session, viewIdentity } from '../../state/view';
import { api, dialog, backend } from '../../api/client';
import { field, val, el, esc, pre, area, empty, header } from '../../components/ui';
import { modal, button, done, confirmAction, notifyUser } from '../../components/dialog';
import { stateText } from '../../components/history';
import { StaleViewError } from '../../api/view_scope';
import { evidenceText, type BuildDraft, deploymentTargets, type BuildSource } from '../../utils/delivery';
import { chatDrafts, startTask } from '../chat/drafts';
import { releasePreview } from '../deploy/index';
import { render } from '../../state/navigation';
import { queues, trackJenkins, trackSubmission, loadBuildRuns, selectJob } from '../../state/polling';

async function inspectBuild(input: string) {
  const projectPath = session.project?.Path;
  const ci = await api().InspectCI(projectPath, input);
  modal(
    '构建结果',
    '<div class="row"><h3>' +
      esc(ci.Run.name || ci.Run.display_title || input) +
      '</h3><span class="pill">' +
      esc(stateText(ci.Run.conclusion || ci.Run.status)) +
      '</span></div>' +
      pre(
        [
          ci.Run.head_sha,
          ...(ci.Notes || []),
          ...(ci.Failures || []),
          ...(ci.Artifacts || []).map((a: any) => '制品：' + a.name),
        ].join('\n')
      ) +
      '<div class="actions">' +
      button('查看日志', () => showBuildLogs(input)) +
      button('刷新结果', () => inspectBuild(input)) +
      ((ci.Failures || []).some((f: string) => f.includes('疑似基础设施故障'))
        ? button('重试失败作业', () =>
            confirmAction('重试 CI 作业', ci.Run.head_sha, () =>
              api().RetryCI(projectPath, input, ci.Run.head_sha)
            )
          )
        : '') +
      (ci.Run.conclusion === 'success'
        ? button('选择部署环境', () => chooseDeployment(ci.Run.html_url || input), 'primary')
        : button('创建修复任务', () => prepareRepair(ci, input), 'primary')) +
      '</div>'
  );
}
async function prepareRepair(ci: any, input: string) {
  const run = ci.Run;
  const source = { URL: run.html_url || input, Branch: run.head_branch || '', SHA: run.head_sha || '' };
  let logs = [],
    warning = '';
  try {
    logs = (await api().BuildLogs(session.project.Path, source.URL)) || [];
  } catch (e) {
    if (e instanceof StaleViewError) throw e;
    warning = '未能读取日志，可仅使用失败摘要。';
  }
  reviewEvidence({ source, evidence: evidenceText(ci.Failures || [], logs) }, true, warning);
}
function reviewEvidence(draft: BuildDraft, create = false, warning = '') {
  const s = draft.source;
  const goal =
    '排查构建 ' + s.URL + '\n' + [s.Branch, s.SHA].filter(Boolean).join(' · ') + '\n定位失败原因，修复并验证。';
  modal(
    '核对构建证据',
    pre([s.URL, s.Branch, s.SHA, warning].filter(Boolean).join('\n')) +
      '<p>日志可能包含敏感信息。请检查或清空片段，发送后会写入会话并提供给模型。</p>' +
      area('失败摘要及日志节选', 'buildEvidence', draft.evidence, 10) +
      button(
        create ? '带入新对话' : '保存片段',
        async () => {
          draft.evidence = val('buildEvidence');
          if (!create) return done();
          if (chatDrafts.get(session.project.Path + '|new')?.trim()) {
            modal(
              '替换新对话草稿',
              pre('当前项目已有未发送的草稿。继续将替换草稿及关联证据。') +
                button('替换草稿', () => startTask(goal, '', draft))
            );
            return;
          }
          await startTask(goal, '', draft);
        },
        'primary'
      )
  );
}
async function chooseDeployment(source: string) {
  const p = await api().Platform(session.project.Path);
  const targets = deploymentTargets(p.Environments);
  modal(
    '选择部署环境',
    pre(source) +
      (targets.length
        ? '<div class="actions">' +
          targets.map((e) => button(e.Name, () => releasePreview(e.Name, source))).join('') +
          '</div>'
        : empty(
            '暂无部署环境',
            '先配置 Kubernetes 连接与部署目标。',
            button('前往部署', () => {
              session.page = 'deploy';
              return done();
            })
          ))
  );
}
async function rebuild(source: BuildSource) {
  const path = session.project.Path;
  session.page = 'build';
  const loading = render(),
    stamp = viewIdentity();
  await loading;
  if (viewIdentity() !== stamp || dialog().open) return;
  const p = await api().Platform(path),
    ci = p.CI || {};
  if (!(isJenkinsCI(ci) ? ci.URL && ci.Job : p.Repository && ci.Workflow)) return platformSettings(p);
  const target = isJenkinsCI(ci) ? ci.URL + ' · ' + ci.Job : p.Repository + ' · ' + ci.Workflow;
  triggerBuildDialog(
    path,
    ci,
    source.Branch,
    '当前 CI 目标 ' + target + '。请先核对 Diff，确认改动已推送到远端分支。本地修改不会自动提交。'
  );
}
function triggerBuildDialog(projectPath: string, ci: any, branch = ci.Ref || 'main', hint = '') {
  let submitting = false;
  modal(
    '触发构建',
    (hint ? pre(hint) : '') +
      field('分支名', 'buildRef', branch) +
      '<div class="actions">' +
      button(
        '触发构建',
        async () => {
          if (submitting) return;
          const ref = val('buildRef').trim();
          if (!ref) throw '请输入分支名';
          submitting = true;
          try {
            const original = session.dialogEpoch,
              origin = viewIdentity(),
              target = queues;
            const location = await backend().TriggerBuild(projectPath, ref, {});
            const queueID = isJenkinsCI(ci) ? trackJenkins(ref, location, target) : null;
            if (origin !== viewIdentity()) return;
            if (!isJenkinsCI(ci)) trackSubmission(ref);
            if (original === session.dialogEpoch && dialog().open) {
              session.dialogEpoch++;
              dialog().close();
            }
            if (!isJenkinsCI(ci) || queueID)
              notifyUser('分支 ' + ref + ' 已提交' + (queueID ? '到队列 #' + queueID : ''), 'success');
          } catch (e) {
            submitting = false;
            if (session.project?.Path === projectPath && session.page === 'build') throw e;
          }
        },
        'primary'
      ) +
      '</div>'
  );
}
async function buildPage() {
  const projectPath = session.project?.Path;
  const p = await api().Platform(projectPath),
    ci = p.CI || {},
    jenkins = isJenkinsCI(ci);
  if (jenkins) {
    selectJob(projectPath, ci);
  }
  const configured = jenkins ? ci.URL && ci.Job : p.Repository && ci.Workflow;
  el('view').innerHTML =
    header(
      '构建',
      button('CI 连接', () => platformSettings(p)) +
        button(
          '触发构建',
          () => (configured ? triggerBuildDialog(projectPath, ci) : platformSettings(p)),
          'primary'
        ),
      configured
        ? jenkins
          ? 'Jenkins · ' + ci.Job
          : 'GitHub Actions · ' + p.Repository + ' / ' + ci.Workflow
        : '配置 CI 连接和 Job 后，输入分支即可触发构建。'
    ) +
    '<div class="row"><h2>构建历史</h2>' +
    button('刷新', loadBuildRuns) +
    '</div><div id="buildRuns" class="card historyPanel"><p>正在读取…</p></div>';
  if (configured) await loadBuildRuns();
  else el('buildRuns').innerHTML = '<p>先配置 CI 连接。</p>';
}

export { buildPage, rebuild, reviewEvidence, inspectBuild, showBuildLogs, platformSettings, triggerBuildDialog };
