// Loaded only by VM tests. Use the production modules and their real event handlers.
import '../src/app';
import {expandCommand,mentions} from '../src/pages/chat/shortcuts';
import { actions } from '../src/components/dialog';
import { openPage, toggleProject } from '../src/state/projects';
import { session } from '../src/state/view';
import { trackJenkins } from '../src/state/polling';
import { platformSettings, triggerBuildDialog, inspectBuild } from '../src/pages/build';
import { releasePreview } from '../src/pages/deploy';
import { sendTask } from '../src/pages/chat';

Object.assign(globalThis, {
  harness: {
    actions,expandCommand,mentions,
    openPage,
    toggleProject,
    trackJenkins,
    platformSettings,
    triggerBuildDialog,
    inspectBuild,
    releasePreview,
    sendTask,
    state: () => ({ path: session.project?.Path, activeChat: session.activeChat }),
  },
});
