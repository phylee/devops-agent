import { session } from '../../state/view';
import { api } from '../../api/client';
import { el, header, esc, empty, area, val, pre } from '../../components/ui';
import { button, modal, done, confirmAction } from '../../components/dialog';
import { render } from '../../state/navigation';

let skills: any[] = [],
  bindings: any[] = [];

async function skillPage() {
  const projectPath = session.project?.Path;
  skills = await api().Skills();
  bindings = session.project ? await api().Bindings(projectPath) : [];
  const names = [...new Set(skills.map((s) => s.Name))];
  el('view').innerHTML =
    header(
      'Skills',
      button('导入目录', async () => {
        const p = await api().PickDirectory('选择 Skill 目录');
        if (p) editSkill(await api().PreviewSkill(p));
      }) + button('新建 Skill', () => editSkill(null), 'primary'),
      '管理 Skill 版本及当前项目的启用状态。'
    ) +
    (names.length
      ? names
          .map((name) => {
            const versions = skills.filter((s) => s.Name === name);
            const b = bindings.find((b) => b.Name === name);
            const s = versions.find((s) => s.Version === b?.Version) || versions[0];
            return `<article class="card"><div class="row"><h2>${esc(name)}</h2><span class="pill">${
              b?.Enabled ? '项目已启用' : '未启用'
            }</span></div><p>${esc(s.Description)}</p><div class="actions">${button('编辑', () => editSkill(s))}${
              session.project
                ? button('项目版本', () =>
                    modal(
                      '选择项目版本',
                      versions
                        .map(
                          (v) =>
                            '<p>' +
                            esc(v.Version.slice(0, 12)) +
                            '　' +
                            button('启用此版本', async () => {
                              await api().BindSkill(projectPath, name, v.Version, true);
                              await done();
                            }) +
                            '</p>'
                        )
                        .join('')
                    )
                  )
                : ''
            }${
              b?.Enabled
                ? button('禁用', async () => {
                    await api().BindSkill(projectPath, name, b.Version, false);
                    await render();
                  })
                : ''
            }${button('卸载', () =>
              confirmAction('卸载 ' + name, '此操作会移除所有项目对此 Skill 的绑定。', () =>
                api().UninstallSkill(name)
              )
            )}</div></article>`;
          })
          .join('')
      : empty('尚未安装 Skill', '导入含 SKILL.md 的目录，或直接创建项目工作说明。'));
}
function editSkill(s: any) {
  const text = s?.Document || '---\nname: my-skill\ndescription: 描述适用场景\n---\n\n';
  modal(
    '编辑 Skill',
    area('SKILL.md', 'doc', text, 13) +
      (s?.Assets ? '<p>附件　' + esc(Object.keys(s.Assets).join('、') || '无') + '</p>' : '') +
      button(
        '预览版本',
        () => {
          const doc = val('doc');
          const old = skills.find((v) => v.Name === s?.Name);
          modal(
            '确认 Skill 版本',
            (old ? '<details><summary>已安装版本</summary>' + pre(old.Document) + '</details>' : '') +
              '<h3>待保存内容</h3>' +
              pre(doc) +
              button(
                '保存版本',
                async () => {
                  await api().SaveSkill({ Document: doc, Assets: s?.Assets || {} });
                  await done();
                },
                'primary'
              )
          );
        },
        'primary'
      )
  );
}

export { skillPage };
