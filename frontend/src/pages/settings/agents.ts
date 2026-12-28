import { api } from '../../api/client';
import { button, confirmAction, done, modal, notifyUser } from '../../components/dialog';
import { area, el, esc, field, header, val } from '../../components/ui';
import { render } from '../../state/navigation';

type Definition = {
  ID: string;
  Name: string;
  Command: string;
  Args: string[] | null;
  Model: string;
  Disabled: boolean;
};
type Registry = {
  Config: { Default: string; Revision: string; Agents: Definition[] };
  Problem: string;
  Paths: Record<string, string>;
};
type Diagnostic = {
  Path: string;
  Version: string;
  Account: string;
  Notice: string;
  Models: string[] | null;
};

function editAgent(revision: string, item?: Definition, path = '') {
  const custom = !item || item.ID.startsWith('acp:');
  const draft = (): Definition => {
    const args = custom ? val('agentArgs').split(/\r?\n/).filter(line => line.length > 0) : [];
    return {
      ID: item?.ID || '',
      Name: custom ? val('agentName').trim() : item.Name,
      Command: val('agentPath').trim(),
      Model: val('agentDefaultModel').trim(),
      Args: args,
      Disabled: item?.Disabled || false,
    };
  };
  const browse = button('选择文件', async () => {
    const file = await api().PickFile('选择可信的 Agent 可执行文件');
    if (file) {
      el<HTMLInputElement>('agentPath').value = file;
      el('agentPath').dispatchEvent(new Event('input'));
    }
  });
  let seq = 0;
  const probe = button('测试连接并获取模型', async () => {
    const ticket = ++seq;
    const result = el('agentProbe');
    result.textContent = '正在连接…';
    result.className = 'agentProbe';
    try {
      const info: Diagnostic = await api().TestAgent(draft());
      if (ticket !== seq || result !== el('agentProbe')) return;
      const models = [...new Set(info.Models || [])];
      result.textContent = [info.Version, info.Account, info.Path, info.Notice,
        models.length ? models.length + ' 个模型，点击填入默认模型' : '未返回模型列表，将使用 Agent 自身配置。'
      ].filter(Boolean).join(' · ');
      el('agentModels').innerHTML = models.map(model =>
        button(model, () => { el<HTMLInputElement>('agentDefaultModel').value = model; }, 'quiet')
      ).join('');
    } catch (err) {
      if (ticket !== seq || result !== el('agentProbe')) return;
      result.className = 'agentProbe danger';
      result.textContent = String(err);
    }
  });
  modal(
    item ? '配置 ' + item.Name : '添加 ACP Agent',
    (custom ? field('名称', 'agentName', item?.Name) : '') +
    '<label for="agentPath">可执行文件' + (custom ? '（绝对路径）' : '（留空自动检测）') + '</label>' +
    '<div class="fieldRow"><input id="agentPath" autocomplete="off" placeholder="' + esc(path || '/path/to/agent') +
    '" value="' + esc(item?.Command) + '">' + browse + '</div>' +
    (custom ? area('启动参数（每行一个，不要填写密钥）', 'agentArgs', item?.Args?.join('\n') || '', 3)
      : '<small>' + (item.ID === 'codex' ? 'codex app-server' : item.ID === 'deepseek' ? 'dsh --profile acp' : '请选择 claude-agent-acp 适配器') + '</small>') +
    field('默认模型 ID（留空跟随 Agent）', 'agentDefaultModel', item?.Model) +
    '<p class="agentNote">只使用可信程序。测试会启动程序，ACP 测试会在临时目录创建空会话，不发送提示词。</p>' +
    '<div class="actions">' + probe + '</div><div class="agentProbe" role="status" id="agentProbe"></div>' +
    '<div id="agentModels" class="actions agentModels"></div><div class="actions">' +
    button('保存', async () => {
      await api().SaveAgent(revision, draft());
      await done('Agent 已保存');
    }, 'primary') + '</div>'
  );
  for (const id of ['agentPath', 'agentArgs']) {
    const input = el(id);
    if (input) input.oninput = () => {
      seq++;
      el('agentProbe').textContent = '';
      el('agentModels').innerHTML = '';
    };
  }
}

export async function codingAgents(openModels: () => Promise<void>) {
  const [registry, settings]: [Registry, any] = await Promise.all([api().AgentSettings(), api().Settings()]);
  const { Config: cfg, Paths: paths, Problem: problem } = registry;
  const row = (a: Definition) => {
    const builtin = a.ID === 'builtin', custom = a.ID.startsWith('acp:'), active = cfg.Default === a.ID;
    const path = paths[a.ID];
    const controls: string[] = [];
    if (!active && !a.Disabled && !problem)
      controls.push(button('设为默认', async () => {
        await api().SetDefaultAgent(cfg.Revision, a.ID);
        notifyUser('新对话将使用 ' + a.Name, 'success');
        await render();
      }));
    if (builtin) controls.push(button('管理模型', openModels));
    else if (!problem) {
      controls.push(button('配置', () => editAgent(cfg.Revision, a, path)));
      controls.push(button(a.Disabled ? '启用' : '停用', async () => {
        const toggle = () => api().SaveAgent(cfg.Revision, { ...a, Disabled: !a.Disabled });
        if (active) return confirmAction('停用默认 Agent', '默认 Agent 将恢复为内置 Agent。正在执行的任务会继续运行。', toggle);
        await toggle();
        await render();
      }, 'quiet'));
      if (custom) controls.push(button('删除', () => confirmAction('删除 ' + a.Name,
        '仅删除注册信息，不删除程序和聊天记录。原会话将变为只读。' + (active ? '默认将恢复为内置 Agent。' : ''),
        () => api().DeleteAgent(cfg.Revision, a.ID)), 'quiet danger'));
    }
    const state = a.Disabled ? '已停用' : builtin ? (settings.Model ? '已配置' : '待配置模型') : path ? '已安装' : '未检测到';
    return '<article class="card codingRow"><div class="codingMeta"><div class="codingName"><b>' +
      esc(a.Name) + '</b>' + (active ? '<span class="pill">默认</span>' : '') +
      '<small>' + state + '</small></div><small>' + esc(builtin ? settings.Model || '尚未选择模型' : a.Model || '跟随 Agent 默认模型') +
      '</small>' + (builtin ? '' : '<code title="' + esc(path || a.Command) + '">' +
      esc(path || a.Command || (a.ID === 'claude' ? 'claude-agent-acp' : a.ID === 'deepseek' ? 'dsh' : 'codex')) +
      '</code>') + '</div><div class="actions">' + controls.join('') + '</div></article>';
  };
  el('view').innerHTML =
    header('设置', button('重新检测', render) + (problem ? '' : button('添加 ACP Agent', () => editAgent(cfg.Revision), 'primary')),
      '管理本机 Coding Agent。默认设置仅用于新对话。') +
    (problem ? '<p class="danger">' + esc(problem) + '</p>' : '') +
    '<h2>Coding Agents</h2>' +
    row({ ID:'builtin', Name:'内置 Agent', Disabled:false, Command:'', Args:[], Model:'' }) +
    cfg.Agents.map(row).join('') +
    '<p class="agentNote">安装检测仅检查程序路径。进入「配置」可测试连接和获取模型。外部 Agent 使用各自的认证和权限。</p>';
}
