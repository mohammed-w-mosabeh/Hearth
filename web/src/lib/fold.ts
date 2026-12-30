/** Text as a search compares it: no case, no accents or Arabic vowel marks,
 *  one form for أ إ آ ٱ ا, for ة ه, for ى ئ ي and for ؤ و, and one set of digits. */
export const fold = (s: string): string =>
  s
    .toLowerCase()
    .normalize('NFKD')
    .replace(/[\u0300-\u036f\u0610-\u061a\u064b-\u065f\u0670\u0640]/g, '')
    .replace(/\u0671/g, 'ا')
    .replace(/ة/g, 'ه')
    .replace(/ى/g, 'ي')
    .replace(/[٠-٩]/g, (d) => String(d.charCodeAt(0) - 0x660));
