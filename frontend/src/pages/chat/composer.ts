import { report, button } from '../../components/dialog';

import { el, picker } from '../../components/ui';
import { session } from '../../state/view';

import { render } from '../../state/navigation';
import { reviewEvidence } from '../build/index';
import { editModel } from '../settings/index';
import { buildDrafts, chatDrafts } from './drafts';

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
  let chatModels: any[] = [],
    chatModelID = '';
  function selectedModel() {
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
  function composer(running = false, fresh = false) {
    const model = chatModels.length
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
      attachment +
      '<textarea id="goal" aria-label="对话输入" rows="2" autocomplete="off" autocorrect="off" autocapitalize="off" spellcheck="false" placeholder="' +
      (running ? '等待本轮完成…' : fresh ? '描述任务或输入问题…' : '继续对话…') +
      '"></textarea><div class="composerBar">' +
      model +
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

  function prepareComposer(path: string, models: any[], current: any, defaults: any) {
    chatModels = models || [];
    const draftKey = path + '|' + (session.activeChat || 'new');
    const requested = modelDrafts.get(draftKey) || current?.Config?.ModelID || defaults.ModelID;
    chatModelID = chatModels.some((m) => m.ID === requested) ? requested : '';
    return () => {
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
  return { prepareComposer, composer, selectedModel };
}
