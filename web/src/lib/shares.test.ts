import { describe, expect, it } from 'vitest';
import type { Service } from './launch';
import { nameFor, nextStep, saidOf, smbLink, tile, windowsPath, type View } from './shares';
import { keyState, servedAt, sorted, stateOf, withAddress, type Device, type Served, type View as Net } from './tailnet';

const view = (more: object, me: object = {}): View => ({ installed: true, broker: '', me: { user: 'sam', member: true, active: true, password: true, ...me }, ...more }) as View;

describe('shares', () => {
  it('knows the next step', () => {
    expect(nextStep(view({ installed: false }))).toBe('install');
    expect(nextStep(view({ broker: 'group' }, { member: false }))).toBeNull();
    expect(nextStep(view({}, { member: false, active: false, password: false }))).toBe('join');
    expect(nextStep(view({}, { active: false, password: false }))).toBe('login');
    expect(nextStep(view({}, { password: false }))).toBe('password');
    expect(nextStep(view({}))).toBeNull();
  });
  it('writes addresses for each kind of device', () => {
    expect(smbLink('192.168.1.5', 'My files')).toBe('smb://192.168.1.5/My%20files');
    expect(windowsPath('BOX', 'My files')).toBe('\\\\BOX\\My files');
    expect(tile([{ url: 'smb://h/a', urls: ['smb://h/a'] } as Service], 'smb://h/a')).toBe(true);
    expect(tile([], 'smb://h/a')).toBe(false);
  });
  it('makes a name out of a folder', () => {
    expect(nameFor('/home/sam/Müller & Fotos/')).toBe('Mu-ller-Fotos');
    expect(nameFor('/srv/.x')).toBe('x');
    expect(nameFor('/home/sam/صور')).toBe('');
    expect(nameFor('')).toBe('');
  });
  it('words refusals, and leaves unknown ones alone', () => {
    expect(saidOf('keys|/home/sam/a|b.key')).toEqual({ key: 'sh.e.keys', detail: '/home/sam/a|b.key' });
    expect(saidOf('gone')).toEqual({ key: 'sh.e.gone', detail: '' });
    expect(saidOf('409 Conflict')).toBeNull();
  });
});

const device = (more: Partial<Device>): Device => ({ name: '', ips: [], mine: false, online: false, expires: 0, expired: false, ...more }) as Device;
describe('tailscale', () => {
  it('names states, also new ones', () => {
    expect(stateOf({ installed: false, state: 'no_daemon' } as Net)).toBe('none');
    expect(stateOf({ installed: true, state: 'dreaming' } as Net)).toBe('other');
    expect(stateOf({ installed: true, state: 'login' } as Net)).toBe('login');
  });
  it('tells when a key ends', () => {
    const now = 1e12;
    expect(keyState(device({}), now)).toBe('never');
    expect(keyState(device({ expired: true }), now)).toBe('expired');
    expect(keyState(device({ expires: now - 1 }), now)).toBe('expired');
    expect(keyState(device({ expires: now + 6 * 864e5 }), now)).toBe('soon');
    expect(keyState(device({ expires: now + 8 * 864e5 }), now)).toBe('later');
  });
  it('sorts online and own devices first', () => {
    const l = [device({ name: 'z' }), device({ name: 'b', online: true }), device({ name: 'c', online: true, mine: true }), device({ name: 'a' })];
    expect(sorted(l).map((d) => d.name).join('')).toBe('cbaz');
  });
  it('writes what is published', () => {
    const s = { kind: 'web', host: 'h.ts.net', port: 443, path: '/' } as Served;
    expect(servedAt(s)).toBe('https://h.ts.net/');
    expect(servedAt({ ...s, port: 8443 })).toBe('https://h.ts.net:8443/');
    expect(servedAt({ ...s, kind: 'tcp', port: 22, path: '' })).toBe('tcp://h.ts.net:22');
  });
  it('adds an address to a host once', () => {
    const h = { id: 1, name: 'n', self: false, addresses: ['a'] };
    expect(withAddress(h, 'b')).toEqual(['a', 'b']);
    expect(withAddress(h, 'a')).toBeNull();
  });
});
