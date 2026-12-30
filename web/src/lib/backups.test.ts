import { describe, expect, it } from 'vitest';
import { codeKey, codes, missing, plainHttp, targetOf, type Kind } from './backups';
import en from './i18n/backups.en.json';

const all = { path: ' a ', uuid: 'U', host: 'h', user: 'u', port: '2222', url: 'http://nas:8000', bucket: 'b', region: '', remote: 'r' };

describe('backups', () => {
  it('sends only the fields of the kind that is chosen', () => {
    expect(targetOf('folder', all)).toEqual({ kind: 'folder', path: 'a' });
    expect(targetOf('disk', all)).toEqual({ kind: 'disk', uuid: 'U', path: 'a' });
    expect(targetOf('sftp', all)).toEqual({ kind: 'sftp', host: 'h', user: 'u', port: 2222, path: 'a' });
    expect(targetOf('sftp', { ...all, port: 'x' })).not.toHaveProperty('port');
    expect(targetOf('rest', all)).toEqual({ kind: 'rest', url: all.url });
  });
  it('knows what is still missing', () => {
    for (const kind of ['folder', 'disk', 'sftp', 's3', 'b2', 'rest', 'rclone'] as Kind[]) {
      expect(missing(kind, {}), kind).not.toBe('');
      expect(missing(kind, all), kind).toBe('');
      expect(missing(kind, { ...all, path: ' ', url: '', bucket: '' }), kind).not.toBe('');
    }
  });
  it('warns of an address without encryption', () => {
    expect(plainHttp('rest', all)).toBe(true);
    expect(plainHttp('rest', { ...all, url: 'https://nas:8000' })).toBe(false);
    expect(plainHttp('folder', all)).toBe(false);
  });
  it('has words for every code, and for one it does not know', () => {
    for (const c of codes) expect(en).toHaveProperty([codeKey(c)]);
    expect(codeKey('never heard of')).toBe('fb.code.failed');
  });
});
