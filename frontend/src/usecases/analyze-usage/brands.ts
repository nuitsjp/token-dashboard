import antigravity from './icons/antigravity.svg';
import claude from './icons/claude.svg';
import codex from './icons/codex.svg';
import copilot from './icons/copilot.svg';
import cursor from './icons/cursor.svg';
import devin from './icons/devin.svg';
import gemini from './icons/gemini.svg';
import grok from './icons/grok.svg';
import openai from './icons/openai.svg';
import opencode from './icons/opencode.svg';
import pi from './icons/pi.svg';
import roocode from './icons/roocode.svg';
import { canSelect, UNATTRIBUTED, type Dim } from './usage';

// The icons come from Lobe Icons (MIT). See build/windows/nsis/lobe-icons-LICENSE.txt.
// Colors are calm versions of each brand color, readable as text (4.5:1) on the panel.
const tools: Record<string, { name: string; color: string; icon: string }> = {
  codex: { name: 'Codex', color: '#6d8dd5', icon: codex },
  claude: { name: 'Claude', color: '#d27a5d', icon: claude },
  cursor: { name: 'Cursor', color: '#d5d0c6', icon: cursor },
  copilot: { name: 'Copilot', color: '#c7a6f1', icon: copilot },
  antigravity: { name: 'Antigravity', color: '#6cbf97', icon: antigravity },
  'antigravity-cli': { name: 'Antigravity CLI', color: '#ace7cc', icon: antigravity },
  'antigravity-extension': { name: 'Antigravity extension', color: '#8aa35d', icon: antigravity },
  grok: { name: 'Grok', color: '#8ea5b6', icon: grok },
  opencode: { name: 'OpenCode', color: '#b5a48f', icon: opencode },
  gemini: { name: 'Gemini', color: '#accdf8', icon: gemini },
  'devin-cli': { name: 'Devin CLI', color: '#afb875', icon: devin },
  roocode: { name: 'Roo Code', color: '#cda454', icon: roocode },
  pi: { name: 'Pi', color: '#e393a9', icon: pi },
};
// Models of one vendor stay close to its hue.
const vendors: Record<string, { icon: string; colors: string[] }> = {
  gpt: { icon: openai, colors: ['#6d8dd5', '#accdf8', '#ae99e5', '#75c4e3', '#8198b0'] },
  claude: { icon: claude, colors: ['#d27a5d', '#f3c7a2', '#e393a9', '#cda454', '#b18c7d'] },
  gemini: { icon: gemini, colors: ['#6cbf97', '#ace7cc', '#8aa35d', '#66c0d2', '#749c8c'] },
  cursor: { icon: cursor, colors: ['#d5d0c6', '#a49e91', '#bdb7a9'] },
  grok: { icon: grok, colors: ['#8ea5b6', '#bacedd'] },
};
const plain = ['#56afb3', '#a98649', '#aa78a8', '#afb875', '#93c3ef'];
export const GRAY = '#56606e';

const vendorOf = (model: string) => Object.entries(vendors).find(([prefix]) => model.toLowerCase().startsWith(prefix))?.[1];
export const toolName = (id: string) => tools[id]?.name ?? id;
export const iconOf = (dim: Dim, name: string) => dim === 'tool' ? tools[name]?.icon : dim === 'model' ? vendorOf(name)?.icon : undefined;

export type Colors = Map<string, string>;
const remembered: Record<Dim, Colors> = { tool: new Map(), model: new Map(), device: new Map(), hub: new Map() };

// The largest items get a color and keep it while they stay on screen. The rest is gray.
export function assignColors(dim: Dim, largest: string[]): Colors {
  const names = largest.filter(name => canSelect(name) && name !== UNATTRIBUTED);
  const memory = remembered[dim], used: Colors = new Map();
  const free = (color: string | undefined) => !!color && ![...used.values()].includes(color);
  for (const name of names) if (free(memory.get(name))) used.set(name, memory.get(name)!);
  for (const name of names) {
    if (used.has(name)) continue;
    const own = dim === 'tool' ? tools[name] && [tools[name].color] : dim === 'model' ? vendorOf(name)?.colors : undefined;
    const color = [...own ?? [], ...plain].find(free) ?? GRAY;
    used.set(name, color);
    memory.set(name, color);
  }
  return used;
}
