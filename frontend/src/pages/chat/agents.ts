import { esc } from '../../components/ui';

const names = new Map<string, string>([['builtin', '内置 Agent'], ['codex', 'Codex']]);

export function registerAgents(agents: {ID: string; Name: string}[]) {
  for (const { ID, Name } of agents) names.set(ID, Name);
}

export const agentOptions = () => Array.from(names.entries());
export const agentName = (id: string) => esc(names.get(id || 'builtin') || id);
export const external = (id: string) => !!id && id !== 'builtin';
