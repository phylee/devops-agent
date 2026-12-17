import { modelSettings } from './editor';
import { api } from '../../api/client';
import { button, modal, confirmAction, report, notifyUser, done } from '../../components/dialog';
import { render } from '../../state/navigation';

const { settings, editModel } = modelSettings({
  api,
  button,
  modal,
  confirmAction,
  report,
  notifyUser,
  render,
  done,
});

export { settings, editModel };
