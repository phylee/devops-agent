import { type BuildDraft } from '../../utils/delivery';
import { session } from '../../state/view';
import { dialog } from '../../api/client';
import { render } from '../../state/navigation';
import { el } from '../../components/ui';

const chatDrafts = new Map<string, string>();
const buildDrafts = new Map<string, BuildDraft>();
const incidentDrafts = new Map<string, string>();
async function startTask(goal: string, incidentID = '', draft?: BuildDraft) {
  const path = session.project.Path;
  if (draft) buildDrafts.set(path, draft);
  else buildDrafts.delete(path);
  session.dialogEpoch++;
  dialog().close();
  session.page = 'tasks';
  session.newChat = true;
  session.activeChat = '';
  session.showChats = false;
  incidentDrafts.set(path, incidentID);
  chatDrafts.set(path + '|new', goal);
  await render();
  el<HTMLTextAreaElement>('goal')?.focus();
}

export { buildDrafts, chatDrafts, incidentDrafts, startTask };
