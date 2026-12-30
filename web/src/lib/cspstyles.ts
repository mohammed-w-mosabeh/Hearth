// xterm.js under the CSP (SECURITY S4: style-src 'self', no 'unsafe-inline').

interface Patch {
  users: number;
  restore: () => void;
}

const patches = new WeakMap<Document, Patch>();

// The CSP refuses a style attribute, but not the same text set through CSSOM.
function setAttribute(this: HTMLElement, name: string, value: string): void {
  if (name === 'style') this.style.cssText = value;
  else Element.prototype.setAttribute.call(this, name, value);
}

function patch(doc: Document): Patch {
  const sheets = new Set<CSSStyleSheet>();
  const create = doc.createElement;
  const drop = (gone: (s: CSSStyleSheet) => boolean): void => {
    doc.adoptedStyleSheets = doc.adoptedStyleSheets.filter((s) => !gone(s));
  };
  const adopt = (el: HTMLElement): void => {
    const sheet = new CSSStyleSheet();
    sheets.add(sheet);
    doc.adoptedStyleSheets = [...doc.adoptedStyleSheets, sheet];
    let text = '';
    Object.defineProperty(el, 'textContent', {
      configurable: true,
      get: () => text,
      set: (v: string | null) => {
        text = v ?? '';
        try {
          sheet.replaceSync(text);
        } catch {
          // not CSS; ignore like the browser would
        }
      },
    });
    el.remove = () => {
      sheets.delete(sheet);
      drop((s) => s === sheet);
      Element.prototype.remove.call(el);
    };
  };
  doc.createElement = function (this: Document, tag: string, options?: ElementCreationOptions): HTMLElement {
    const name = tag.toLowerCase();
    if (name === 'style') {
      const el = create.call(this, 'template');
      adopt(el);
      return el;
    }
    const el = create.call(this, tag, options);
    if (name === 'span') el.setAttribute = setAttribute;
    return el;
  } as typeof doc.createElement;
  return {
    users: 0,
    restore: () => {
      doc.createElement = create;
      drop((s) => sheets.has(s));
    },
  };
}

/**
 * xterm.js writes its theme and cell sizes into <style> elements, and 24-bit
 * colours into the style attribute of the <span>s it draws text with. The CSP
 * blocks both. While a terminal is open, a <style> asked of doc is an inert
 * <template> whose text is applied as a constructed stylesheet, and a <span>
 * sets its style attribute through CSSOM; the CSP allows both. Terminals share
 * one patch, which goes with the last of them. Returns the undo.
 */
export function cspStyles(doc: Document): () => void {
  const p = patches.get(doc) ?? patch(doc);
  patches.set(doc, p);
  p.users++;
  let done = false;
  return () => {
    if (done) return;
    done = true;
    if (--p.users > 0) return;
    patches.delete(doc);
    p.restore();
  };
}
