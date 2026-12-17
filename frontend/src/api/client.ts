import { scopedClient } from './view_scope';
import { viewIdentity, session } from '../state/view';
import { el } from '../components/ui';

const backend = () => window.go.main.App;

declare global {
  interface Window {
    go: any;
    runtime: any;
  }
}

const api = () => scopedClient(backend(), () => viewIdentity() + '|' + session.dialogEpoch + '|' + dialog().open);
const dialog = () => el<HTMLDialogElement>('dialog');

export { dialog, api, backend };
