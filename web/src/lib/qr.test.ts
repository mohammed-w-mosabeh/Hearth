import { describe, expect, it } from 'vitest';
import { qr, qrPath } from './qr';

// The rows of codes that another encoder made (qrcode 1.5.4), as hex numbers.
const SHORT = [
  '1fd097f',
  '1058c41',
  '175595d',
  '174bc5d',
  '175ec5d',
  '104bd41',
  '1fd557f',
  '9b00',
  '13fdd97',
  'd9d314',
  'af070d',
  '1dac185',
  '12532c0',
  '162c6b4',
  '1c5bb4b',
  '13ae6c6',
  '13e99ff',
  '1b918',
  '1fd2151',
  '1053913',
  '17507f8',
  '175a16b',
  '1742317',
  '1040267',
  '1fd93b1',
];
const LONG = [
  '1fc7621fc197f',
  '1041714194741',
  '175921d53635d',
  '17571ca06f25d',
  '175bfffec985d',
  '1056054794c41',
  '1fd555555557f',
  '12af453e500',
  '17c6877c6b17c',
  '69d12cac18ce',
  'fc288af94e9b',
  '1f98b9253c7b1',
  '1efcf270691a4',
  '12a2cc9ac384c',
  '14c5920f95e9b',
  '10a0cca43e732',
  '4dd33326b165',
  '1027bad8c18c6',
  'c62ac8e94e93',
  '103f45213a311',
  '13eb5b786fb4c',
  '1ea60ad2c92fe',
  '17f18cff94ffb',
  '1911b9c53e511',
  '55b27d46b354',
  '17150646c1b1e',
  'bf7247f94dfb',
  '1839c1493e5b1',
  'b72b8b469234',
  '14900b92c0a6e',
  '14daad7b96dcb',
  'a9e275e3e592',
  'a43ef656b274',
  '161b9633c1aea',
  '1f5028d994d4f',
  '15a5010d3a999',
  '5f663a46b634',
  '132f96b2c926e',
  '8f4305b9cdcb',
  'e34ad4d3e491',
  '1c5c6ffc6b3f4',
  '117ac6c191e',
  '1fc99cd794f5b',
  '1056d5c53c711',
  '17594a7c691f4',
  '175c206ef191d',
  '1757fef7b4c48',
  '10426c9e3e6d1',
  '1fd27f026b397',
];
const hex = (m: boolean[][] | null): string[] => (m ?? []).map((r) => BigInt('0b' + r.map(Number).join('')).toString(16));

describe('qr', () => {
  it('makes the same code as another encoder, small and with a version field', () => {
    expect(hex(qr('smb://192.168.1.20/Photos'))).toEqual(SHORT);
    expect(hex(qr('smb://192.168.1.20/' + 'x'.repeat(120)))).toEqual(LONG);
  });
  it('says when a text is too long', () => {
    expect(qr('x'.repeat(213))?.length).toBe(57);
    expect(qr('x'.repeat(214))).toBeNull();
    expect(qr('ض'.repeat(107))).toBeNull(); // counted in bytes
  });
  it('draws the dark cells with a quiet zone', () => {
    expect(qrPath([[true, false], [false, true]])).toBe('M4 4h1v1h-1zM5 5h1v1h-1z');
  });
});
