// Development-only entry for the Phase 9 and 10 screens and the
// prototypes of docs/specs/plus.md (web/design.html). Nothing outside src/design may import this folder (check-forbidden.sh).
import { mount } from 'svelte';
import '../styles/tokens.css';
import '../styles/base.css';
import './design.css';
import './plus.css';
import Plus from './Plus.svelte';
import Screens from './Screens.svelte';
import { applyDensity, loadDensity } from '../lib/density';
import { applyLang, loadLang } from '../lib/i18n';
import { applyTheme, loadTheme } from '../lib/theme';

applyDensity(loadDensity());
applyTheme(loadTheme());

const target = document.getElementById('app');
if (!target) throw new Error('missing #app');
const start = () => void mount(new URLSearchParams(location.search).get('screen')?.startsWith('plus-') ? Plus : Screens, { target });
applyLang(loadLang()).then(start, start);
