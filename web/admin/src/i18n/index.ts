import { createElement, Fragment, useSyncExternalStore, type ReactNode } from 'react';

import type { Dict, Entry } from './types';

// The panel in English, Russian and Uzbek (Latin), spec 13.3. The code
// writes English, and that English is the key: t('Every teacher') looks the
// phrase up in the current language's dictionary (src/i18n/dict) and falls
// back to the English. The language is the browser's until the switcher in
// the sidebar's foot chooses one, kept in this browser. The dictionaries are
// a chunk of their own, fetched only for Russian or Uzbek: main.tsx waits for
// ready() before drawing, and setLang() fetches it before it switches.
// Switching remounts
// the pages (main.tsx), so t() is a plain function that helpers outside
// components may call too; only never at import time: a constant built when
// its file loads marks its English with msg() and is translated where it is
// shown, t(STATUS[s].label).
//
// `npm run lint` runs scripts/i18n-check.mjs: every literal given to t, tn,
// tx and msg needs its Russian and Uzbek, and text written straight into the
// page is refused. See README.md here for the glossary.

export type Lang = 'en' | 'ru' | 'uz';
type Mode = Lang | 'pseudo';

export const LANGS: { id: Lang; short: string; name: string }[] = [
  { id: 'en', short: 'EN', name: 'English' },
  { id: 'ru', short: 'RU', name: 'Русский' },
  { id: 'uz', short: 'UZ', name: 'Oʻzbekcha' },
];

const KEY = 'mb.admin.lang';
const isLang = (v: unknown): v is Lang => v === 'en' || v === 'ru' || v === 'uz';

function pick(): Mode {
  // A development build shows ⟦every translated phrase⟧ with ?lang=pseudo,
  // so text that skips t() stands out.
  if (import.meta.env.DEV && new URLSearchParams(window.location.search).get('lang') === 'pseudo') return 'pseudo';
  try {
    const kept = localStorage.getItem(KEY);
    if (isLang(kept)) return kept;
  } catch {
    // No storage: the browser's language.
  }
  for (const l of navigator.languages?.length ? navigator.languages : [navigator.language]) {
    const two = (l ?? '').toLowerCase().slice(0, 2);
    if (isLang(two)) return two;
  }
  return 'en';
}

let current: Mode = pick();
let wanted: Mode = current;
const listeners = new Set<() => void>();
const htmlLang = (m: Mode) => (document.documentElement.lang = m === 'pseudo' ? 'en' : m);
htmlLang(current);

let DICT: Record<'ru' | 'uz', Dict> | undefined;
let loading: Promise<void> | undefined;
const needsDict = (m: Mode) => m === 'ru' || m === 'uz';

/** Fetches the Russian and Uzbek dictionaries once. Should it fail, the panel stays in English. */
function loadDict(): Promise<void> {
  loading ??= import('./dict').then(
    (m) => {
      DICT = m.DICT;
    },
    () => {
      loading = undefined; // Tried again on the next switch.
    },
  );
  return loading;
}

/** Resolves once the current language can be drawn: at once for English. */
export function ready(): Promise<void> {
  return needsDict(current) ? loadDict() : Promise.resolve();
}

/** The current language. */
export function lang(): Lang {
  return current === 'pseudo' ? 'en' : current;
}

/** Chooses the language, keeps it in this browser and redraws the panel. */
export function setLang(next: Lang) {
  try {
    localStorage.setItem(KEY, next);
  } catch {
    // Not kept: the browser's language next time.
  }
  wanted = next;
  void (needsDict(next) ? loadDict() : Promise.resolve()).then(() => {
    // Another choice came after this one, or the dictionaries didn't come.
    if (wanted !== next || next === current || (needsDict(next) && !DICT)) return;
    current = next;
    htmlLang(next);
    listeners.forEach((l) => l());
  });
}

/** The current language, redrawing the component when it changes. */
export function useLang(): Lang {
  useSyncExternalStore(
    (l) => {
      listeners.add(l);
      return () => listeners.delete(l);
    },
    () => current,
  );
  return lang();
}

type Vars = Record<string, string | number>;

/** A phrase's context, after a bar ("Open|state"), tells apart two meanings of the same English; it is never shown. */
const english = (key: string) => key.replace(/\|[a-z][a-z -]*$/, '');

const fill = (s: string, vars?: Vars) =>
  vars ? s.replace(/\{(\w+)\}/g, (m, k: string) => (k in vars ? String(vars[k]) : m)) : s;

function entry(key: string): Entry | undefined {
  return current === 'en' || current === 'pseudo' ? undefined : DICT?.[current][key];
}

const pseudo = (s: string) => `⟦${s}⟧`;

/**
 * Marks a phrase for translation without translating it: for constants built
 * when a file loads. Show it with t().
 */
export const msg = <T extends string>(phrase: T): T => phrase;

/** The phrase in the current language, with {placeholders} filled. */
export function t(key: string, vars?: Vars): string {
  if (current === 'pseudo') return pseudo(fill(english(key), vars));
  const e = entry(key);
  return fill(typeof e === 'string' ? e : english(key), vars);
}

const rules: Partial<Record<Lang, Intl.PluralRules>> = {};
function form(n: number, e: Exclude<Entry, string>): string {
  const l = lang();
  let cat: string;
  try {
    cat = (rules[l] ??= new Intl.PluralRules(l)).select(n);
  } catch {
    cat = n === 1 ? 'one' : 'other';
  }
  return (e as Record<string, string | undefined>)[cat] ?? e.other ?? e.many ?? e.one;
}

/**
 * A counted phrase: tn(3, '{n} certificate', '{n} certificates'). The
 * dictionary keeps it under the first English form, with Russian's one, few
 * and many. {n} is the number as the language writes it, unless vars give one.
 */
export function tn(n: number, one: string, other: string, vars?: Vars): string {
  const v: Vars = { n: num(n), ...vars };
  if (current === 'pseudo') return pseudo(fill(english(n === 1 ? one : other), v));
  const e = entry(one);
  if (e === undefined) return fill(english(n === 1 ? one : other), v);
  return fill(typeof e === 'string' ? e : form(n, e), v);
}

/**
 * A phrase with page elements in it: tx('Quote {id} to the developer', { id:
 * <code>{id}</code> }). Returns the pieces for React to draw.
 */
export function tx(key: string, vars: Record<string, ReactNode>): ReactNode {
  const e = entry(key);
  const s = typeof e === 'string' ? e : english(key);
  const parts: ReactNode[] = s.split(/\{(\w+)\}/).map((p, i) => (i % 2 ? createElement(Fragment, { key: i }, p in vars ? vars[p] : `{${p}}`) : p));
  if (current === 'pseudo') return ['⟦', ...parts, '⟧'];
  return parts;
}

/** "A, B and C" in the current language. */
export function andList(items: string[]): string {
  if (items.length <= 1) return items.join('');
  return t('{list} and {last}', { list: items.slice(0, -1).join(', '), last: items[items.length - 1]! });
}

/** What a language writes numbers by: 1,234.5 in English; 1 234,5 in Russian and Uzbek. */
export function numberLocale(): string {
  return lang() === 'en' ? 'en-GB' : 'ru-RU';
}

/** A number as the current language writes it. */
export function num(n: number, options?: Intl.NumberFormatOptions): string {
  return n.toLocaleString(numberLocale(), options);
}
