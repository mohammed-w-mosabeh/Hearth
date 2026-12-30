import { describe, expect, it } from 'vitest';
import { daysLeft, firstGroups, freeId, onlyHTTP, snippet, type Client } from './mcp';

describe('AI clients', () => {
  it('finds a free ID', () => {
    expect(freeId('cursor', [])).toBe('cursor');
    expect(freeId('cursor', [{ id: 'cursor' }, { id: 'cursor-2' }])).toBe('cursor-3');
  });
  it('leaves the logs out at first', () => expect(firstGroups(['logs', 'system'])).toEqual(['system']));
  it('counts days up', () => expect([daysLeft({ expires: 86400_001 } as Client, 0), daysLeft({ expires: 0 } as Client, 5)]).toEqual([2, 1]));
  it.each(['claude-code', 'claude-desktop', 'codex', 'gemini-cli', 'cursor', 'vscode', 'lm-studio', 'ollmcp', 'other'])('has a snippet for %s, without a token', (kind) => {
    const s = snippet(kind, '/usr/bin/hearth', 'me-2');
    expect(s?.text).toContain('/usr/bin/hearth');
    expect(s?.text).toContain('me-2');
    expect(s?.text).not.toMatch(/bearer|token/i);
    if (s?.file.endsWith('.json')) expect(() => JSON.parse(s.text) as unknown).not.toThrow();
  });
  it('has none where only the address works', () => expect([snippet('open-webui', 'x', 'y'), onlyHTTP('open-webui')]).toEqual([null, true]));
});
