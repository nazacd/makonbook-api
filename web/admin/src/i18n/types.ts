// A dictionary maps the English phrase, as the code writes it, to its
// translation. A phrase counted with tn() has its plural forms: Russian needs
// one, few and many; Uzbek takes one form after a number.

export type Plural = { one: string; few?: string; many?: string; other?: string };
export type Entry = string | Plural;
export type Dict = Record<string, Entry>;
