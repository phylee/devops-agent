import { external, agentName, agentOptions, defaultAgent, defaultModel, enabled } from './agents';
import { bindShortcuts } from './shortcuts';
import { api } from '../../api/client';
import { newChat } from './history';
import { report, button } from '../../components/dialog';

import { backend } from '../../api/client';
import { el, picker, esc, hydratePickers } from '../../components/ui';
import { session } from '../../state/view';

import { render } from '../../state/navigation';
import { reviewEvidence } from '../build/index';
import { editModel } from '../settings/index';
import { buildDrafts, chatDrafts, incidentDrafts } from './drafts';

export const modelDrafts = new Map<string, string>();
export let imeComposing = false;
export function createComposer(sendTask: () => Promise<void>) {
  let lastCompositionAt = 0;
  const markComposing = () => {
    imeComposing = true;
    lastCompositionAt = Date.now();
  };
  document.addEventListener('compositionstart', markComposing, true);
  document.addEventListener('compositionupdate', markComposing, true);
  document.addEventListener(
    'compositionend',
    () => {
      imeComposing = false;
      lastCompositionAt = Date.now();
    },
    true
  );
  document.addEventListener('keydown', (ev) => {
    const t = ev.target as HTMLElement;
    if (t?.id !== 'goal' || ev.key !== 'Enter' || ev.shiftKey || ev.isComposing || ev.keyCode === 229) return;
    if (imeComposing && Date.now() - lastCompositionAt < 1500) return;
    ev.preventDefault();
    sendTask().catch(report);
  });
  const agents = new Map<string, string>();
  const sources = new Map<string,string>();
  let lastRevision = '';
  const modes = new Map<string,string>();
  let mode = "develop";
  let agent = 'builtin';
  const selectedAgent = () => agent;
  let chatModels: any[] = [],
    chatModelID = '';
  function selectedModel() {
    if (external(agent)) {
      const input = el<HTMLInputElement>('agentModel');
      if (!input) throw '正在检测 Agent，请稍后发送';
      if (input.disabled) throw '请先解决 Agent 连接问题';
      return input.value;
    }
    const id = el<HTMLInputElement>('chatModel')?.value || chatModelID;
    if (!id) throw '请先选择可用模型';
    return id;
  }
  function modelOptions() {
    const counts = new Map<string, number>();
    return chatModels.map((m) => {
      if (!chatModels.some((other) => other.ID !== m.ID && other.Model === m.Model)) return [m.ID, m.Model];
      const label = m.Model + ' · ' + (m.ProviderName || m.Endpoint),
        n = (counts.get(label) || 0) + 1;
      counts.set(label, n);
      return [m.ID, label + (n > 1 ? ' (' + n + ')' : '')];
    });
  }
  function agentPicker(fresh = false, readOnly = false) {
    const options = agentOptions().map(([id, name]) => [
      id, !fresh && !readOnly && id !== agent ? name + ' · 新对话' : name,
    ]);
    if (incidentDrafts.get(session.project.Path))
      return '<span class="pill">' + agentName(agent) + (fresh ? ' · 排查证据仅支持内置 Agent' : '') + '</span>';
    if (readOnly) options.unshift(['', '选择 Agent 新建对话']);
    return picker('chatAgent', options, readOnly ? '' : agent);
  }
  function composer(running = false, fresh = false) {
    const runtime = agentPicker(fresh);
    const model = external(agent)
      ? '<div id="agentOptions"><small>正在检测 Agent…</small></div>'
      : chatModels.length
      ? picker('chatModel', modelOptions(), chatModelID)
      : button('添加提供商', () => editModel(null));
    const path = session.project.Path,
      draft = fresh ? buildDrafts.get(path) : undefined;
    const attachment = draft
      ? '<div class="actions">' +
        button('核对构建证据', () => reviewEvidence(draft)) +
        button('移除关联', () => {
          buildDrafts.delete(path);
          return render();
        }) +
        '<small>证据随消息发送给模型</small></div>'
      : '';
    return (
      '<div class="composer"><div class="composerBox">' +
      '<div id="chatSuggestions" hidden></div>' + attachment +
      (fresh && sources.has(path) ? '<div class="actions">' + button('带入上个会话摘要',async()=>{
        const summary=await api().Handoff(path,sources.get(path));
        const box=el<HTMLTextAreaElement>('goal');
        box.value=[box.value,summary].filter(Boolean).join('\n\n');
        box.dispatchEvent(new Event('input',{bubbles:true}));
        sources.delete(path);
        await render();
      },'quiet')+'<small>可编辑，发送前请核对内容</small></div>':'') +
      (external(agent) ? '<div id="agentStatus" class="agentStatus"></div>' : '') +
      '<textarea id="goal" aria-label="对话输入" rows="2" autocomplete="off" autocorrect="off" autocapitalize="off" spellcheck="false" placeholder="' +
      (running ? '等待本轮完成…' : fresh ? '描述任务，@ 引用文件，/ 查看命令…' : '继续对话…') +
      '"></textarea><div class="composerBar">' +
      runtime + model + (external(agent) ? '' : picker('chatMode', [['develop','开发'],['read','只读'],['plan','计划']],mode)) +
      '<span class="keyHint">Shift + Enter 换行</span>' +
      button('发送', sendTask, 'primary send', 'sendBtn', 'send') +
      '</div></div></div>'
    );
  }
  function bindComposer() {
    const g = el<HTMLTextAreaElement>('goal');
    if (!g) return;
    const draftKey = session.project.Path + '|' + (session.activeChat || 'new');
    g.value = chatDrafts.get(draftKey) || '';
    bindShortcuts(g,!external(agent));
    let composing = false;
    const fit = () => {
      g.style.height = 'auto';
      g.style.height = Math.min(g.scrollHeight, 180) + 'px';
    };
    g.addEventListener('compositionstart', () => {
      composing = true;
    });
    g.addEventListener('compositionend', () => {
      composing = false;
      fit();
    });
    g.addEventListener('input', (ev) => {
      chatDrafts.set(draftKey, g.value);
      if (!(ev as InputEvent).isComposing) imeComposing = false;
      if (!composing) fit();
    });
    fit();
    if (session.newChat) requestAnimationFrame(() => g.focus());
  }

  let refreshModels: (models: string[]) => void = () => {};
  function prepareComposer(path: string, models: any[], current: any, defaults: any, revision = '') {
    if (revision !== lastRevision) {
      agents.clear();
      for (const k of modelDrafts.keys()) if (k.includes('|new|')) modelDrafts.delete(k);
      lastRevision = revision;
    }
    agent = current ? current.AgentID || 'builtin' : incidentDrafts.get(path) ? 'builtin' : agents.get(path) || defaultAgent();
    if (!current && !enabled(agent)) agent = defaultAgent();
    chatModels = models || [];
    const draftKey = path + '|' + (session.activeChat || 'new');
    mode = modes.get(draftKey) || current?.Mode || "develop";
    const requested = modelDrafts.get(draftKey) || current?.Config?.ModelID || defaults.ModelID;
    chatModelID = chatModels.some((m) => m.ID === requested) ? requested : '';
    return () => {
      const modeInput = el<HTMLInputElement>('chatMode');
      if (modeInput) modeInput.onchange = () => modes.set(draftKey, modeInput.value);
      const agentInput = el<HTMLInputElement>('chatAgent');
      if (agentInput) agentInput.onchange = () => {
        if (!agentInput.value || (agentInput.value === agent && !current?.ArchivedAt)) return;
        if(current) sources.set(path,current.ID);
        agents.set(path, agentInput.value);
        agentInput.disabled = true;
        return (current ? newChat() : render()).catch(report);
      };
      refreshModels = () => {};
      const slot = el('agentOptions');
      if (external(agent) && enabled(agent) && slot) {
        const modelKey = draftKey + '|' + agent;
        const status = el('agentStatus');
        let models: string[] = current?.AgentModels || [];
        let connected = false;
        const update = (names: string[], disabled = false) => {
          if (el('agentOptions') !== slot) return;
          const saved = modelDrafts.get(modelKey) ?? (current ? current.Config?.ModelID || '' : defaultModel(agent));
          const available = [...new Set(names)];
          if (saved && !available.includes(saved)) available.unshift(saved);
          const options = available.map(n => [n, n]);
          if (!saved || !(current?.Config?.ModelID || defaultModel(agent))) options.unshift(['', '默认模型']);
          slot.innerHTML = picker('agentModel', options, saved);
          hydratePickers(slot);
          const input = el<HTMLInputElement>('agentModel');
          input.disabled = disabled;
          input.onchange = () => modelDrafts.set(modelKey, input.value);
        };
        if (agent !== 'codex') refreshModels = (next) => {
          models = next;
          if (connected) update(next);
        };
        const show = (info: any) => {
          if (el('agentOptions') !== slot) return;
          connected = !info.Unavailable;
          update(info.Models || models, !connected);
          status.innerHTML = esc([info.Version, info.Account, info.Problem || '按 Agent 自身权限运行 · 不支持自动撤销'].filter(Boolean).join(' · ')) +
            (info.Problem ? button('重新检测', () => render(), 'quiet') : '');
          status.title = info.Path || '';
        };
        const detection = agent === 'codex' ? backend().CodexInfo() : backend().ACPInfo(agent);
        detection.then(show).catch((err: unknown) => show({Problem:String(err), Unavailable:true}));
      }
      const modelInput = el<HTMLInputElement>('chatModel');
      if (modelInput && !session.showChats) {
        if (requested && !chatModelID && chatModels.length)
          el('chatModel_btn').textContent = '原模型已移除，请重新选择';
        modelInput.onchange = () => {
          chatModelID = modelInput.value;
          modelDrafts.set(draftKey, chatModelID);
        };
      }
      bindComposer();
    };
  }
  return { prepareComposer, composer, agentPicker, selectedModel, selectedAgent, clearAgentDraft: (path: string) => {agents.delete(path); sources.delete(path); modes.delete(path+"|new")}, updateModels: (next: string[]) => refreshModels(next) };
}
