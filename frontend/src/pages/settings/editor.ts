import { el, esc, val, field, header, empty } from '../../components/ui';

const defaultMaxSteps = 50;

type SettingsUI = {
  api: () => any;
  button: (label: string, fn: () => unknown, cls?: string) => string;
  modal: (title: string, html: string) => void;
  confirmAction: (title: string, text: string, fn: () => Promise<unknown>) => void;
  report: (error: unknown) => void;
  notifyUser: (message: string, tone: 'success') => void;
  render: () => Promise<void>;
  done: (message?: string) => Promise<void>;
};

export function modelSettings({
  api,
  button,
  modal,
  confirmAction,
  report,
  notifyUser,
  render,
  done,
}: SettingsUI) {
  async function settings() {
    const providers = await api().ModelProviders(),
      s = await api().Settings();
    const list =
      providers
        .map((p: any) => {
          const active = p.Models.find((m: any) => m.ID === s.ModelID);
          const names = p.Models.map((m: any) => m.Model).join('、');
          return (
            '<article class="card providerRow"><b title="' +
            esc(p.Endpoint) +
            '">' +
            esc(p.Name || p.Endpoint) +
            '</b><span title="' +
            esc(names) +
            '">' +
            p.Models.length +
            ' 个模型 · ' +
            esc(names) +
            '</span><div class="actions">' +
            button('编辑', () => editModel(p, active?.Model)) +
            button('删除', () =>
              confirmAction(
                '删除提供商',
                '将移除 ' + p.Endpoint + ' 的 ' + p.Models.length + ' 个模型及其密钥。',
                () => api().RemoveProvider(p.ID)
              )
            ) +
            '</div></article>'
          );
        })
        .join('') || empty('尚未添加提供商', '选择协议格式并填写 Endpoint URL 即可添加模型。');
    const budget =
      '<article class="card"><h2>执行预算</h2><p>每个用户回合最多允许的工具调用次数。达到上限后可以回复“继续”，再获得一轮预算。</p><label for="maxSteps">每轮工具调用上限</label><div class="fieldRow"><input id="maxSteps" type="number" min="4" max="200" step="1" value="' +
      (s.MaxSteps || defaultMaxSteps) +
      '">' +
      button(
        '保存',
        async () => {
          const n = Number(val('maxSteps'));
          if (!Number.isInteger(n) || n < 4 || n > 200) {
            report('请输入 4 到 200 之间的整数');
            return;
          }
          await api().SaveBudget(n);
          notifyUser('执行预算已保存', 'success');
          await render();
        },
        'primary'
      ) +
      button('恢复默认', async () => {
        await api().SaveBudget(defaultMaxSteps);
        await render();
      }) +
      '</div><small>默认 ' + defaultMaxSteps + '，可设 4–200。数值越大，单轮能连续执行的工具越多，也越耗模型额度。</small></article>';
    el('view').innerHTML =
      header(
        '设置',
        button('添加提供商', () => editModel(null), 'primary'),
        '管理模型提供商、默认模型和执行预算。'
      ) +
      '<h2>模型提供商</h2>' +
      list +
      budget;
  }
  function editModel(m: any, defaultName = '') {
    const hasKey = !!m?.HasAPIKey;
    const network = m?.Network ?? { Proxy: '', TimeoutSeconds: 0 };
    const initial: string[] = (m?.Models || []).map((v: any) => v.Model);
    const selected = () =>
      Array.from(
        document.querySelectorAll<HTMLInputElement>('#modelList input[type=checkbox]:checked'),
        (n) => n.value
      );
    const draw = (names: string[], checked: string[]) => {
      const enabled = new Set(checked);
      el('modelList').innerHTML = [...new Set(names)]
        .map(
          (id) =>
            '<div class="modelChoice"><label class="tick"><input type="checkbox" value="' +
            esc(id) +
            '" ' +
            (enabled.has(id) ? 'checked' : '') +
            '>' +
            esc(id) +
            '</label><label class="tick"><input type="radio" name="defaultModel" value="' +
            esc(id) +
            '" ' +
            (id === defaultName ? 'checked' : '') +
            '>默认</label></div>'
        )
        .join('');
    };
    modal(
      m ? '编辑提供商' : '添加提供商',
      field('提供商名称（必填）', 'providerName', m?.Name || '') +
        '<label for="protocol">协议格式</label><select id="protocol">' +
        '<option value="openai">OpenAI · Chat Completions</option>' +
        '<option value="openai-responses">OpenAI · Responses</option>' +
        '<option value="anthropic">Anthropic · Messages</option></select>' +
        field('Endpoint URL', 'endpoint', m?.Endpoint || 'http://localhost:11434', 'url') +
        '<small>只填基础地址，无需添加 /v1 或接口路径。</small>' +
        '<label for="mkey">API Key</label><div class="fieldRow"><input id="mkey" type="password" autocomplete="new-password" autocapitalize="off" autocorrect="off" spellcheck="false" placeholder="' +
        (hasKey ? '*'.repeat(48) : 'API Key（可选）') +
        '">' +
        (hasKey ? '<button id="toggleKey">显示</button><button id="copyKey">复制</button>' : '') +
        '</div>' +
        (hasKey ? '<small>已保存，留空保留原 Key</small>' : '') +
        '<label for="manualModels">模型（可多选）</label><div class="fieldRow"><input id="manualModels" placeholder="手动输入模型名，多个用逗号分隔"><button id="fetchModels">获取列表</button></div><div id="modelList" class="modelList"></div><div class="actions">' +
        button(
          '保存提供商',
          async () => {
            const providerName = val('providerName').trim();
            if (!providerName) {
              el('providerName').focus();
              throw '请输入提供商名称';
            }
            const names = [
              ...new Set([
                ...selected(),
                ...val('manualModels')
                  .split(/[,，]/)
                  .map((x) => x.trim())
                  .filter(Boolean),
              ]),
            ];
            if (!names.length) throw '请勾选或输入至少一个模型';
            await api().SaveProvider(
              m?.ID || '',
              val('endpoint'),
              val('mkey'),
              names,
              defaultName,
              providerName,
              val('protocol'),
              network
            );
            await done('提供商已保存');
          },
          'primary'
        ) +
        '</div>'
    );
    draw(initial, initial);
    const protocol = el<HTMLSelectElement>('protocol');
    protocol.value = m?.Protocol || 'openai';
    protocol.onchange = () => {
      const endpoint = el('endpoint') as HTMLInputElement;
      if (!m && !val('mkey') && ['http://localhost:11434', 'https://api.anthropic.com'].includes(endpoint.value)) {
        endpoint.value = val('protocol') === 'anthropic' ? 'https://api.anthropic.com' : 'http://localhost:11434';
      }
    };
    el('modelList').onchange = (ev) => {
      const input = ev.target as HTMLInputElement;
      const row = input.closest('.modelChoice')!;
      if (input.type === 'radio') {
        defaultName = input.value;
        row.querySelector<HTMLInputElement>('input[type=checkbox]')!.checked = true;
      } else if (!input.checked && input.value === defaultName) {
        defaultName = '';
        row.querySelector<HTMLInputElement>('input[type=radio]')!.checked = false;
      }
    };
    if (hasKey) {
      const input = el<HTMLInputElement>('mkey'),
        toggle = el<HTMLButtonElement>('toggleKey'),
        copy = el<HTMLButtonElement>('copyKey');
      let shown = false;
      toggle.onclick = async () => {
        try {
          if (!shown) {
            const secret = await api().ModelKey(m.ID);
            input.type = 'text';
            input.value = secret;
            shown = true;
            toggle.textContent = '隐藏';
          } else {
            input.type = 'password';
            input.value = '';
            shown = false;
            toggle.textContent = '显示';
          }
        } catch (e) {
          report(e);
        }
      };
      copy.onclick = async () => {
        try {
          const secret = input.value || (await api().ModelKey(m.ID));
          await copyText(secret);
          copy.textContent = '已复制';
          setTimeout(() => {
            copy.textContent = '复制';
          }, 1500);
        } catch (e) {
          report(e);
        }
      };
    }
    el<HTMLButtonElement>('fetchModels').onclick = async () => {
      const btn = el<HTMLButtonElement>('fetchModels');
      el('dialogError').hidden = true;
      if (typeof api().ModelList !== 'function') {
        report('当前客户端没有“获取模型列表”接口，请重启调试客户端或重新安装');
        return;
      }

      btn.disabled = true;
      btn.textContent = '获取中…';
      try {
        const list = await api().ModelList(val('endpoint'), m?.ID || '', val('mkey'), val('protocol'), network);
        if (!list.length) {
          report('端点没有返回模型');
          return;
        }
        const current = selected();
        draw([...initial, ...current, ...list], current);
        el('modelList').scrollIntoView({ block: 'nearest' });
      } catch (e) {
        report(e);
      } finally {
        btn.disabled = false;
        btn.textContent = '获取列表';
      }
    };
  }
  async function copyText(text: string) {
    try {
      await navigator.clipboard.writeText(text);
      return;
    } catch {}
    const ta = document.createElement('textarea');
    ta.value = text;
    ta.style.position = 'fixed';
    ta.style.opacity = '0';
    document.body.appendChild(ta);
    ta.select();
    document.execCommand('copy');
    ta.remove();
  }
  return { settings, editModel };
}
