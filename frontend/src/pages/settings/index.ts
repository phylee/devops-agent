import { codingAgents } from './agents';
import { el, esc } from '../../components/ui';
import { modelSettings } from './editor';
import { api } from '../../api/client';
import { button, modal, confirmAction, report, notifyUser, done } from '../../components/dialog';
import { render } from '../../state/navigation';

const { settings: models, editModel } = modelSettings({
  api,
  button,
  modal,
  confirmAction,
  report,
  notifyUser,
  render,
  done,
});

let section: 'models' | 'agents' = 'models';
function show(next: typeof section) {
  section = next;
  return render();
}
async function settings() {
  const version = await api().ClientVersion();
  if (section === 'models') await models();
  else await codingAgents(() => show('models'));
  const view = el('view');
  view.querySelector('.top')?.insertAdjacentHTML('afterend',
    '<div class="actions settingsTabs">' +
    button('模型', () => show('models'), section === 'models' ? 'active' : 'quiet') +
    button('Coding Agents', () => show('agents'), section === 'agents' ? 'active' : 'quiet') +
    '</div>');
  view.insertAdjacentHTML('beforeend', '<small class="settingsVersion">客户端版本 ' + esc(version) + '</small>');
}

export { settings, editModel };
