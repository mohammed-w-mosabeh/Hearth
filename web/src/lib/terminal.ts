// xterm.js, loaded on demand (import('./terminal')) so it stays out of
// the main bundle (CLAUDE.md budget).

import { FitAddon } from '@xterm/addon-fit';
import { Terminal } from '@xterm/xterm';
import '@xterm/xterm/css/xterm.css';

export { cspStyles } from './cspstyles';
export { FitAddon, Terminal };
