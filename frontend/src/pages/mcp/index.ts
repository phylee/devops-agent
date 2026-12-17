import { session } from '../../state/view';
import { api } from '../../api/client';
import { el, header, esc, pre, empty, field, picker, area, val } from '../../components/ui';
import { button, confirmAction, modal, done } from '../../components/dialog';
import { render } from '../../state/navigation';
import { headerEditor, initialHeaders } from '../../components/http_headers';

let servers: any[] = [],
  grants: any[] = [];

async function serverPage() {
  const projectPath = session.project?.Path;
  servers = await api().Servers();
  grants = session.project ? await api().Grants(projectPath) : [];
  el('view').innerHTML =
    header(
      'MCP Servers',
      button('添加服务', () => editServer(null), 'primary'),
      '配置服务连接和项目工具权限。'
    ) +
    (servers.length
      ? servers
          .map(
            (s) =>
              `<article class="card"><div class="row"><h2>${esc(s.Name)}</h2><span class="pill">${
                s.Connected ? '已连接' : '未连接'
              }</span></div><p class="mono">${esc(s.ID)} · ${esc(
                s.Transport === 'stdio' ? [s.Command, ...(s.Args || [])].join(' ') : s.URL
              )}</p><div class="actions">${button(s.Connected ? '重新连接' : '测试并连接', async () => {
                await api().Connect(s.ID);
                await render();
              })}${
                s.Connected
                  ? button('断开', async () => {
                      await api().Disconnect(s.ID);
                      await render();
                    })
                  : ''
              }${button('编辑', () => editServer(s))}${button('移除', () =>
                confirmAction('移除服务', s.Name, () => api().RemoveServer(s.ID))
              )}</div>${
                s.LastSuccess
                  ? '<small>最近连接　' + esc(new Date(s.LastSuccess).toLocaleString()) + '</small>'
                  : ''
              }${(s.Tools || [])
                .map((t: any) => {
                  const allowed = grants.some(
                    (g) => g.Server === s.ID && g.Tool === t.Name && g.Hash === t.Hash && g.Version === s.Version
                  );
                  return (
                    '<details><summary>' +
                    esc(t.Name) +
                    (allowed ? ' · 已授权' : '') +
                    '</summary><p>' +
                    esc(t.Description) +
                    '</p>' +
                    pre(JSON.stringify(t.Schema, null, 2)) +
                    (session.project
                      ? button(allowed ? '撤销项目授权' : '授权给当前项目', async () => {
                          await api().Allow(projectPath, s.ID, t.Name, !allowed);
                          await render();
                        })
                      : '') +
                    '</details>'
                  );
                })
                .join('')}</article>`
          )
          .join('')
      : empty('尚未配置 MCP Server', '连接本地程序或远程服务，然后按项目选择允许调用的工具。'));
}
function editServer(s: any) {
  const headers = headerEditor(initialHeaders(s));
  modal(
    'MCP Server 配置',
    field('名称', 'sname', s?.Name) +
      '<label for="transport_btn">传输</label>' +
      picker(
        'transport',
        [
          ['stdio', '本地 stdio'],
          ['http', 'Streamable HTTP'],
        ],
        s?.Transport || 'stdio'
      ) +
      '<div id="local">' +
      field('可执行文件绝对路径', 'cmd', s?.Command) +
      area('参数（每行一个）', 'argv', (s?.Args || []).join('\n'), 2) +
      field('工作目录', 'cwd', s?.Dir) +
      area('环境变量（JSON 对象）', 'env', JSON.stringify(s?.Env || {}), 2) +
      area('敏感环境变量（JSON 对象，值按 Token 保存）', 'secretEnv', JSON.stringify(s?.Secrets || {}), 2) +
      '</div>' +
      '<div id="http">' +
      field('服务地址', 'url', s?.URL) +
      '<div id="mcpHeaders"></div></div>' +
      button(
        '保存配置',
        async () => {
          await api().SaveServer({
            ID: s?.ID || '',
            Name: val('sname'),
            Transport: val('transport'),
            Command: val('cmd'),
            Args: val('argv').split('\n').filter(Boolean),
            Dir: val('cwd'),
            Env: JSON.parse(val('env')),
            Secrets: JSON.parse(val('secretEnv')),
            URL: val('url'),
            Token: '',
            Headers: val('transport') === 'http' ? headers.read() : {},
          });
          await done();
        },
        'primary'
      )
  );
  headers.mount('mcpHeaders');
  const switchTransport = () => {
    el('http').hidden = val('transport') !== 'http';
    el('local').hidden = val('transport') !== 'stdio';
  };
  el<HTMLInputElement>('transport').onchange = switchTransport;
  switchTransport();
}

export { serverPage };
