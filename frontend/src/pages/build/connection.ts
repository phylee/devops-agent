import { session } from '../../state/view';
import { api } from '../../api/client';
import { field, secret, val, checked, picker, check, el } from '../../components/ui';
import { modal, probeButton, button, done, probeResult, invalidateProbe } from '../../components/dialog';

const isJenkinsCI = (ci: any) =>
  String(ci?.Provider || '').toLowerCase() === 'jenkins' || (!ci?.Provider && !!(ci?.URL || ci?.Job));
async function platformSettings(initial: any) {
  const projectPath = session.project?.Path;
  const p = initial && initial.Repository !== undefined ? initial : await api().Platform(projectPath);
  const ci = p.CI || {};
  const provider = isJenkinsCI(ci) ? 'jenkins' : 'github';
  const repoFields =
    '<h3>代码仓库</h3>' +
    field('GitHub 仓库（owner/repo）', 'repo', p.Repository || '') +
    secret('GitHub Token', 'githubKey', p.GitHubToken || '') +
    field('Job / 工作流文件名（如 build.yml）', 'ciWorkflow', ci.Workflow || '') +
    '<small>工作流需在 GitHub 启用 workflow_dispatch，脚本由 CI 平台维护。</small>';
  const draft = () => {
    const provider = val('ciProvider'),
      github = provider === 'github';
    return {
      Revision: p.Revision,
      Repository: github ? val('repo').trim() : '',
      GitHubToken: github ? val('githubKey') : '',
      CI: {
        Provider: provider,
        Ref: val('ciRef'),
        Workflow: github ? val('ciWorkflow') : '',
        ...(!github
          ? {
              URL: val('jenkinsUrl'),
              Job: val('jenkinsJob'),
              User: val('jenkinsUser'),
              Token: val('jenkinsKey'),
              Multibranch: checked('jenkinsMultibranch'),
              BranchParam: val('jenkinsBranchParam'),
            }
          : {}),
      },
    };
  };
  modal(
    'CI 平台连接',
    '<label for="ciProvider_btn">CI 平台（只用于构建与流水线检查）</label>' +
      picker(
        'ciProvider',
        [
          ['github', 'GitHub Actions'],
          ['jenkins', 'Jenkins'],
        ],
        provider
      ) +
      '<div id="repoCI">' +
      repoFields +
      '</div>' +
      '<div id="jenkinsCI"><h3>Jenkins</h3>' +
      field('Jenkins 地址（如 https://ci.example.com/jenkins）', 'jenkinsUrl', ci.URL || '') +
      field('Job 名称 / 路径（如 team/service，多分支不含分支名）', 'jenkinsJob', ci.Job || '') +
      field('Jenkins 用户名（API Token 认证需要）', 'jenkinsUser', ci.User || '') +
      secret('API Token', 'jenkinsKey', ci.Token || '') +
      check('多分支 Pipeline（触发时按输入分支选择子作业）', 'jenkinsMultibranch', !!ci.Multibranch) +
      field('普通 Job 的分支参数名（须与 Jenkins 参数一致）', 'jenkinsBranchParam', ci.BranchParam || 'BRANCH') +
      '</div>' +
      field('默认分支或 Tag', 'ciRef', ci.Ref || 'main') +
      '<div class="actions">' +
      probeButton(() => api().TestCI(draft())) +
      button(
        '保存 CI 配置',
        async () => {
          await api().SaveCI(projectPath, draft());
          await done('CI 连接已保存');
        },
        'primary'
      ) +
      '</div>' +
      probeResult
  );
  const sync = () => {
    invalidateProbe();
    const jenkins = val('ciProvider') === 'jenkins';
    el('jenkinsCI').hidden = !jenkins;
    el('repoCI').hidden = jenkins;
  };
  el<HTMLInputElement>('ciProvider').onchange = sync;
  sync();
}
export { isJenkinsCI, platformSettings };
