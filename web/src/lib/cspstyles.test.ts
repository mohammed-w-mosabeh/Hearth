import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cspStyles } from './cspstyles';

// The tests run without a DOM: just enough of one to see where text goes.
class FakeElement {
  attributes: Record<string, string> = {};
  style = { cssText: '' };
  removed = false;
  constructor(readonly tag: string) {}
  setAttribute(name: string, value: string): void {
    this.attributes[name] = value;
  }
  remove(): void {
    this.removed = true;
  }
}
class FakeSheet {
  text = '';
  replaceSync(text: string): void {
    this.text = text;
  }
}

const fakeDoc = () => ({ adoptedStyleSheets: [] as FakeSheet[], createElement: (tag: string) => new FakeElement(tag) });
const open = (doc: ReturnType<typeof fakeDoc>) => cspStyles(doc as unknown as Document);

describe('cspStyles', () => {
  beforeEach(() => {
    vi.stubGlobal('Element', FakeElement);
    vi.stubGlobal('CSSStyleSheet', FakeSheet);
  });
  afterEach(() => vi.unstubAllGlobals());

  it("sets a span's style through CSSOM, never as an attribute", () => {
    const doc = fakeDoc();
    const undo = open(doc);
    const span = doc.createElement('span');
    span.setAttribute('style', 'color:#ff8000;');
    span.setAttribute('aria-hidden', 'true');
    expect(span.style.cssText).toBe('color:#ff8000;');
    expect(span.attributes).toEqual({ 'aria-hidden': 'true' });
    undo();
  });

  it('applies a <style> as a constructed sheet, until it is removed', () => {
    const doc = fakeDoc();
    const undo = open(doc);
    const el = doc.createElement('style') as FakeElement & { textContent: string };
    expect(el.tag).toBe('template');
    el.textContent = '.a{}';
    expect(doc.adoptedStyleSheets.map((s) => s.text)).toEqual(['.a{}']);
    el.remove();
    expect(el.removed).toBe(true);
    expect(doc.adoptedStyleSheets).toEqual([]);
    undo();
  });

  it('stays until the last terminal closes, in any order', () => {
    const doc = fakeDoc();
    const original = doc.createElement;
    const own = new FakeSheet();
    doc.adoptedStyleSheets = [own];
    const first = open(doc);
    const second = open(doc);
    doc.createElement('style');
    first();
    first(); // a second call does not count for the other terminal
    const span = doc.createElement('span');
    span.setAttribute('style', 'color:#010203;');
    expect(span.attributes).toEqual({});
    second();
    expect(doc.createElement).toBe(original);
    expect(doc.adoptedStyleSheets).toEqual([own]);
  });
});
