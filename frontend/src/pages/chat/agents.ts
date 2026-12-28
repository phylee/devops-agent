import { esc } from '../../components/ui';

type Choice = { ID: string; Name: string; Model?: string; Disabled?: boolean };
const agents = new Map<string, Choice>();
let preferred = 'builtin';

export function registerAgents(choices: Choice[], defaultID?: string) {
  agents.clear();
  agents.set('builtin', { ID: 'builtin', Name: '内置 Agent' });
  for (const choice of choices) agents.set(choice.ID, choice);
  preferred = defaultID && enabled(defaultID) ? defaultID : 'builtin';
}

export const enabled = (id: string) => !id || (agents.has(id) && !agents.get(id)?.Disabled);
export const defaultAgent = () => preferred;
export const defaultModel = (id: string) => agents.get(id)?.Model || '';
export const agentOptions = () => Array.from(agents.values()).filter(a => !a.Disabled).map(a => [a.ID, a.Name]);
export const agentName = (id: string) => esc(agents.get(id || 'builtin')?.Name || '已删除的 Agent');
export const external = (id: string) => !!id && id !== 'builtin';
