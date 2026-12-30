import type { Component } from 'svelte';
import { loadStrings } from './i18n';

// Pages and parts that load when they are first opened, with their strings,
// so the first load does not carry them (docs/plus/DECISIONS.md P-005).

// Each part's own props are checked where it is written, not here.
// eslint-disable-next-line @typescript-eslint/no-explicit-any
type Part = Component<any>;

const part = (code: Promise<{ default: Part }>, strings: Promise<void>): Promise<Part> => Promise.all([code, strings]).then(([m]) => m.default);

export const parts = {
  backups: () => part(import('../routes/Backups.svelte'), loadStrings('backups')),
  confhist: () => part(import('../routes/ConfigHistory.svelte'), loadStrings('confhist')),
  configUndo: () => part(import('../components/confhist/UndoDialog.svelte'), loadStrings('confhist')),
  flatperm: () => part(import('../routes/FlatpakRights.svelte'), loadStrings('flatperm')),
  ai: () => part(import('../routes/AiClients.svelte'), loadStrings('ai')),
  shares: () => part(import('../routes/Shares.svelte'), loadStrings('shares')),
  tailnet: () => part(import('../routes/Tailscale.svelte'), loadStrings('tailnet')),
  recovery: () => part(import('../components/recovery/Headline.svelte'), loadStrings('recovery')),
  restore: () => part(import('../routes/Restore.svelte'), loadStrings('restore')),
  updates: () => part(import('../routes/Updates.svelte'), loadStrings('updates')),
  hissaTether: () => part(import('../components/HissaTether.svelte'), loadStrings('hissaask')),
  hissaHistory: () => part(import('../components/HissaHistory.svelte'), loadStrings('hissahist')),
  launcher: () => part(import('../routes/Launcher.svelte'), loadStrings('launcher')),
  homeServices: () => part(import('../components/launcher/HomeServices.svelte'), loadStrings('launcher')),
  launcherArrange: () => part(import('../components/launcher/Arrange.svelte'), loadStrings('launcher')),
  launcherLook: () => part(import('../components/launcher/LookDialog.svelte'), loadStrings('launcher')),
  launcherCards: () => part(import('../components/launcher/ExtraCards.svelte'), loadStrings('launcher')),
  launcherNumbers: () => part(import('../components/launcher/CardNumbers.svelte'), loadStrings('launchcards')),
  launcherCard: () => part(import('../components/launcher/CardEditor.svelte'), loadStrings('launchcards')),
  launcherFind: () => part(import('../components/launcher/FindDialog.svelte'), loadStrings('launchcards')),
  launcherSettings: () => part(import('../components/launcher/LauncherSettings.svelte'), loadStrings('launcher')),
};
